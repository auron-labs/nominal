package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// pitchforkScript prints the pitchfork config the folder it runs in belongs
// to, nearest first as pitchfork looks for it, then that project's daemons
// and the commands they run. It prints nothing without pitchfork or a config.
const pitchforkScript = `command -v pitchfork >/dev/null 2>&1 || exit 0
d=$PWD
while :; do
for f in pitchfork.local.toml pitchfork.toml .config/pitchfork.local.toml .config/pitchfork.toml; do
if [ -f "$d/$f" ]; then
echo "config $d/$f"
pitchfork list --json --project
echo
echo "@@daemons"
pitchfork daemons --json
exit 0
fi
done
[ "$d" = / ] && exit 0
d=$(dirname "$d")
done`

// pitchforkActionTimeout bounds a start, stop or restart, as starting waits
// until the daemon is ready.
const pitchforkActionTimeout = 2 * time.Minute

// pitchforkDaemon is a daemon of the project's pitchfork config.
type pitchforkDaemon struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Namespace string  `json:"namespace"`
	PID       *int    `json:"pid"`
	Status    string  `json:"status"`
	Disabled  bool    `json:"disabled"`
	Error     *string `json:"error"`
	Ports     []int   `json:"port"`
	// run is the command it runs, and uptime how long it has, when known.
	run    string
	uptime time.Duration
}

// pitchforkProject is the pitchfork config of a folder and its daemons.
type pitchforkProject struct {
	config  string
	daemons []pitchforkDaemon
}

func (p pitchforkProject) namespace() string {
	if len(p.daemons) > 0 {
		return p.daemons[0].Namespace
	}
	return path.Base(p.dir())
}

// dir is the folder the config is for, where pitchfork runs.
func (p pitchforkProject) dir() string {
	dir := path.Dir(p.config)
	if path.Base(dir) == ".config" {
		dir = path.Dir(dir)
	}
	return dir
}

// running counts the daemons that run, and failed reports whether one ended
// with an error.
func (p pitchforkProject) running() (n int, failed bool) {
	for _, d := range p.daemons {
		switch d.state() {
		case daemonRunning:
			n++
		case daemonErrored:
			failed = true
		case daemonStarting, daemonStopped:
		}
	}
	return n, failed
}

type daemonState int

const (
	daemonStopped daemonState = iota
	daemonRunning
	daemonStarting
	daemonErrored
)

func (d pitchforkDaemon) state() daemonState {
	switch d.Status {
	case "running":
		return daemonRunning
	case "waiting", "restarting", "stopping":
		return daemonStarting
	case "errored", "failed":
		return daemonErrored
	}
	return daemonStopped
}

// parsePitchfork reads the output of pitchforkScript, and false when it found
// no config.
func parsePitchfork(out string) (pitchforkProject, bool, error) {
	first, rest, _ := strings.Cut(out, "\n")
	config, ok := strings.CutPrefix(strings.TrimSpace(first), "config ")
	if !ok {
		return pitchforkProject{}, false, nil
	}
	list, daemons, _ := strings.Cut(rest, "\n@@daemons\n")
	p := pitchforkProject{config: config}
	if err := json.Unmarshal([]byte(strings.TrimSpace(list)), &p.daemons); err != nil {
		return pitchforkProject{}, false, fmt.Errorf("read pitchfork list: %w", err)
	}
	var runs []struct {
		ID  string `json:"id"`
		Run string `json:"run"`
	}
	// Without the commands the daemons still show.
	_ = json.Unmarshal([]byte(strings.TrimSpace(daemons)), &runs)
	for _, r := range runs {
		if i := slices.IndexFunc(p.daemons, func(d pitchforkDaemon) bool { return d.ID == r.ID }); i >= 0 {
			p.daemons[i].run = r.Run
		}
	}
	return p, true, nil
}

// readPitchfork reads the pitchfork project of dir, and how long its running
// daemons have run.
func readPitchfork(ctx context.Context, run toolRunner, dir string) (pitchforkProject, bool, error) {
	out, err := run(ctx, dir, "sh", "-c", pitchforkScript)
	if err != nil {
		return pitchforkProject{}, false, err
	}
	p, found, err := parsePitchfork(string(out))
	if err != nil || !found {
		return p, found, err
	}
	var pids []string
	for _, d := range p.daemons {
		if d.PID != nil {
			pids = append(pids, strconv.Itoa(*d.PID))
		}
	}
	if len(pids) == 0 {
		return p, true, nil
	}
	// Not worth failing for: the daemons show without their uptime.
	ps, _ := run(ctx, "", "ps", "-o", "pid=", "-o", "etime=", "-p", strings.Join(pids, ","))
	for line := range strings.Lines(string(ps)) {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		for i := range p.daemons {
			if d := &p.daemons[i]; d.PID != nil && *d.PID == pid {
				d.uptime = parseElapsed(f[1])
			}
		}
	}
	return p, true, nil
}

// pitchforkLog is a line a daemon logged.
type pitchforkLog struct {
	Timestamp string `json:"timestamp"`
	Message   string `json:"message"`
}

// pitchforkLogLines is how many of a daemon's last lines the panel reads.
const pitchforkLogLines = 200

func readPitchforkLogs(ctx context.Context, run toolRunner, dir, id string) ([]pitchforkLog, error) {
	out, err := run(ctx, dir, "pitchfork", "logs", id, "-n", strconv.Itoa(pitchforkLogLines), "--json", "--no-pager")
	if err != nil {
		return nil, err
	}
	var logs []pitchforkLog
	if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &logs); err != nil {
			return nil, fmt.Errorf("read pitchfork logs: %w", err)
		}
	}
	return logs, nil
}

// pitchforkPanel is the state of the pitchfork panel: the daemon whose logs
// show and whether they follow, its logs, and the daemons an action runs on.
type pitchforkPanel struct {
	selected string
	follow   bool
	logs     []pitchforkLog
	logsOf   string
	logsBusy bool
	logsAt   time.Time
	acting   map[string]bool
}

// pitchforkLogsEvery is how often followed logs are read again.
const pitchforkLogsEvery = 2 * time.Second

func (a *app) openPitchfork() {
	a.pitchforkUI = pitchforkPanel{follow: true, acting: map[string]bool{}}
	if p := a.pitchfork.data; a.pitchfork.ok {
		for _, d := range p.daemons {
			if d.state() == daemonErrored {
				a.pitchforkUI.selected = d.ID
				break
			}
		}
	}
	a.pitchforkOpen = true
}

// pitchforkAction runs pitchfork with args in the project's folder, then reads
// the project again. id is the daemon it acts on, "" for all.
func (a *app) pitchforkAction(id string, args ...string) {
	w := &a.pitchfork
	run, ok := a.toolsAt(w.pl)
	if !ok || !w.ok {
		return
	}
	dir := w.data.dir()
	a.pitchforkUI.acting[id] = true
	traced, finish := a.track(context.Background(), "pitchfork action")
	go func() {
		ctx, cancel := context.WithTimeout(traced, pitchforkActionTimeout)
		defer cancel()
		_, err := run(ctx, dir, append([]string{"pitchfork"}, args...)...)
		a.update(func() {
			defer finish(err)
			delete(a.pitchforkUI.acting, id)
			w.refresh()
			a.pitchforkUI.logsAt = time.Time{}
			var he *herdrError
			if errors.As(err, &he) {
				err = errors.New(he.Message)
			}
			if err != nil {
				a.report(fmt.Errorf("pitchfork %s: %w", strings.Join(args, " "), err))
			}
		})
	}()
}

// followPitchforkLogs reads the selected daemon's logs while the panel shows
// them: once when chosen, then again while they follow.
func (a *app) followPitchforkLogs() {
	ui := &a.pitchforkUI
	w := &a.pitchfork
	if !a.pitchforkOpen || ui.selected == "" || !w.ok || ui.logsBusy {
		return
	}
	if ui.logsOf == ui.selected && (!ui.follow || time.Since(ui.logsAt) < pitchforkLogsEvery) {
		return
	}
	run, ok := a.toolsAt(w.pl)
	if !ok {
		return
	}
	id, dir := ui.selected, w.data.dir()
	if ui.logsOf != id {
		ui.logs = nil
	}
	ui.logsBusy = true
	parent, finish := context.Background(), func(error) {}
	if ui.logsOf != id {
		parent, finish = a.track(parent, "load pitchfork logs")
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, loadTimeout)
		defer cancel()
		logs, err := readPitchforkLogs(ctx, run, dir, id)
		a.update(func() {
			defer finish(err)
			ui.logsBusy, ui.logsAt, ui.logsOf = false, time.Now(), id
			if err != nil {
				ui.logs = []pitchforkLog{{Message: err.Error()}}
				return
			}
			if ui.selected == id {
				ui.logs = logs
			}
		})
	}()
}

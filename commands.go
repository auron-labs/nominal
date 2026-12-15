package main

import (
	"cmp"
	"nominal/locales"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/plugins/terminal"
)

// commandNotice is how long a command must run for its end to be told of, as
// an agent finishing is.
const commandNotice = 30 * time.Second

// foregroundPoll is how often the program in front of a local shell is read.
const foregroundPoll = time.Second

// commandWrappers run the command after them, which names the run instead.
var commandWrappers = map[string]bool{"sudo": true, "doas": true, "env": true, "nohup": true, "time": true, "exec": true, "command": true}

// commandRunners are subcommands that run the argument after them, as "run"
// in "npm run build".
var commandRunners = map[string]bool{"run": true, "run-script": true, "exec": true, "x": true}

// commandLabel names a command from its arguments: its program, without
// folders or ".exe", and the first argument saying what it runs, as "[bun]
// dev" for "bun run dev --port=34" and "[go] server" for "go run
// ./cmd/server". Variables, flags, wrappers such as sudo and runners such as
// "run" are passed over, and a path is shown by its last part. It is "" for
// no arguments.
func commandLabel(args []string) string {
	// A program that retitled itself, as npm does, has one argument holding it all.
	if len(args) == 1 {
		args = strings.Fields(args[0])
	}
	var program, runner string
	for _, arg := range args {
		if arg == "--" { // what follows is passed on to something else
			break
		}
		name := strings.TrimRight(arg, `/\`)
		name = name[strings.LastIndexAny(name, `/\`)+1:]
		switch {
		case strings.HasPrefix(arg, "-") || strings.Contains(arg, "="):
		case program == "":
			// shortcut: a wrapper's flag value, as "root" in "sudo -u root", is taken for the
			// program; learn wrappers' flags if such labels show up.
			if !commandWrappers[name] {
				program = name
				if ext := filepath.Ext(name); strings.EqualFold(ext, ".exe") {
					program = strings.TrimSuffix(name, ext)
				}
			}
		case runner == "" && commandRunners[arg]:
			runner = arg
		case strings.Trim(name, ".") != "": // not ".", "./..." or "/"
			return "[" + program + "] " + name
		}
	}
	if program != "" && runner != "" {
		return "[" + program + "] " + runner
	}
	return program
}

// commandRun is the command in front of a shell: its label, "" when the
// shell doesn't say, and when it started. It is zero while the shell is in
// front.
type commandRun struct {
	name  string
	since time.Time
}

func (r commandRun) running() bool { return !r.since.IsZero() }

// step moves r to whether a command, named name, runs at now, and returns the
// run that ended, if one did. A command following another without the shell
// seen in between continues the run.
func (r *commandRun) step(running bool, name string, now time.Time) (ended commandRun, ok bool) {
	switch {
	case running && !r.running():
		*r = commandRun{name: name, since: now}
	case running:
		r.name = cmp.Or(name, r.name)
	case r.running():
		ended, *r = *r, commandRun{}
		return ended, true
	}
	return commandRun{}, false
}

// setCommand records whether a command runs in the shell of p, a local or SSH
// pane, and tells of one that ended.
func (a *app) setCommand(p *pane, running bool, name string) {
	now := time.Now()
	if ended, ok := p.command.step(running, name, now); ok {
		a.commandEnded(p.session, p, "", "", p.session.title(), cmp.Or(ended.name, a.paneTitle(p)), now.Sub(ended.since), func() { a.showPane(p) })
	}
}

// watchForeground reads which program is in front of a local pane's shell
// until its terminal ends. The terminal tells nothing of it by itself.
func (a *app) watchForeground(p *pane, term *terminal.Terminal) {
	defer errorreport.RecoverAndRepanicWithTags("pane.foreground", "local")
	tick := time.NewTicker(foregroundPoll)
	defer tick.Stop()
	var last, lastDir string
	for {
		select {
		case <-term.Done():
			return
		case <-tick.C:
		}
		name := term.Foreground()
		if name != "" {
			name = cmp.Or(commandLabel(term.ForegroundArgs()), name)
		}
		if name != last {
			last = name
			a.update(func() {
				if p.term == term {
					a.setCommand(p, name != "", name)
				}
			})
		}
		// A program in front, such as ssh, may report another machine's
		// folder: only the shell's own reports are kept.
		if name == "" {
			if dir := term.Dir(); dir != "" && dir != lastDir {
				lastDir = dir
				a.update(func() {
					if p.term == term {
						p.localDir = dir
					}
				})
			}
		}
	}
}

// trackCoreCommands records the commands in front of herdr-core's terminals at
// the place of s, and tells of those that ended. An agent's terminal is left to
// the agent's notifications, and a lost one isn't taken to have finished.
func (a *app) trackCoreCommands(s *session, mp *muxPlace) {
	now := time.Now()
	runs := make(map[string]commandRun, len(mp.commands))
	for _, it := range mp.items {
		if it.agent != nil || it.lost {
			continue
		}
		run := mp.commands[it.id]
		if ended, ok := run.step(it.program != "", it.program, now); ok {
			p, _ := s.paneByKey(it.id)
			where := it.workspace
			if i := slices.IndexFunc(mp.workspaces, func(w muxWorkspace) bool { return w.id == it.workspace }); i >= 0 {
				where = mp.workspaces[i].name
			}
			pp := projectPane{session: s, workspace: &herdrWorkspace{ID: it.workspace}, pane: herdrPane{ID: it.id}}
			a.commandEnded(s, p, it.id, cmp.Or(it.split, it.id), where, ended.name, now.Sub(ended.since), func() { a.showProjectPane(pp) })
		}
		if run.running() {
			runs[it.id] = run
		}
	}
	mp.commands = runs
}

// commandEnded tells the user that a command, name, ran for took in s and
// ended, unless it was short, they were looking at it, or they muted its
// session or its tab, which tabKey names. p is its pane while s shows it, id
// the herdr-core pane it ran in, and where names its workspace or session.
func (a *app) commandEnded(s *session, p *pane, id, tabKey, where, name string, took time.Duration, show func()) {
	if took < a.commandNotice || !a.prefs.Get().NotifyCommands || s.muted || tabKey != "" && s.mutedPanes[tabKey] {
		return
	}
	if p != nil {
		if a.paneOnScreen(p) && a.windowFocused() {
			return
		}
		a.alert(p)
	} else if st := a.attentionOf(s); st != nil {
		st.alert(id)
	}
	if a.notify != nil {
		a.notify(name, locales.CommandFinished(where, s.place.label()), show)
	}
}

// paneRunning is whether a command, not an agent, is in front of p's shell, as
// far as the app can tell.
func (a *app) paneRunning(p *pane) bool {
	if p.muxID == "" || p.session.kind != kindHerdrCore {
		return p.command.running()
	}
	mp := a.mux[muxKey(p.session)]
	if mp == nil {
		return false
	}
	_, ok := mp.commands[p.muxID]
	return ok
}

// startCommandWatch follows the program in front of a local pane's shell.
// Windows consoles have no foreground process to read.
func (a *app) startCommandWatch(p *pane) {
	if p.term == nil || p.muxID != "" || p.session.place.kind != placeLocal || mirrored(p.session.kind) || runtime.GOOS == "windows" {
		return
	}
	go a.watchForeground(p, p.term)
}

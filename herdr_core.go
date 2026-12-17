package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
)

// muxWorkspace is a group of herdr-core terminals, with the name the user gave
// it, else that of the repository or folder its first terminal is in now, and
// the branch checked out there, "" outside a repository.
type muxWorkspace struct{ id, name, branch, title string }

// shown is what the sidebar calls the workspace.
func (w muxWorkspace) shown() string { return cmp.Or(w.title, w.name) }

// coreRepos is what git said of the folders of herdr-core's workspaces.
type coreRepos struct {
	// names and branches are by folder.
	names, branches map[string]string
	// activity is what each workspace's terminals were doing when its folder
	// was last asked about: a branch is switched by doing something.
	activity map[string]string
}

func newCoreRepos() *coreRepos {
	return &coreRepos{names: map[string]string{}, branches: map[string]string{}, activity: map[string]string{}}
}

// coreTerminal is the part of a herdr-core terminal the app reads.
type coreTerminal struct {
	Address    string            `json:"address"`
	Name       string            `json:"name"`
	Cwd        string            `json:"cwd"`
	Labels     map[string]string `json:"labels"`
	Foreground *coreForeground   `json:"foreground"`
	State      string            `json:"state"` // "live" or "finished"
	Title      string            `json:"title"`
	// Turn goes up each time the status leaves working; Reported is set once
	// the program ever sent a status.
	Turn     uint64      `json:"turn"`
	Reported bool        `json:"reported"`
	Status   *coreStatus `json:"status"`
	// Lost is set between the lost and restarted events of a kept terminal.
	Lost bool `json:"-"`
	// ShellCwd is where the terminal's shell was when it was last in front.
	ShellCwd string `json:"-"`
}

// coreForeground is the program in front of a terminal, and where it is.
type coreForeground struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

// coreStatus is the OSC 7501 report of the program in a terminal's front.
type coreStatus struct {
	State    string `json:"state"`
	Kind     string `json:"kind"`
	Msg      string `json:"msg"`
	Progress *int   `json:"progress"`
	App      string `json:"app"`
	Title    string `json:"title"`
}

// coreAgent is the agent a terminal's status reports, or nil. The core keeps a
// program's last report after it exits, so a shell in front means it is stale.
func coreAgent(t coreTerminal) *herdrAgent {
	if t.Status == nil {
		return nil
	}
	var program string
	if t.Foreground != nil {
		program = t.Foreground.Name
		if _, shell := shellNames[program]; shell {
			return nil
		}
	}
	ag := &herdrAgent{PaneID: t.Address, Name: program, Agent: cmp.Or(t.Status.App, program), Title: cmp.Or(t.Status.Title, t.Title)}
	switch t.Status.State {
	case "idle":
		ag.AgentStatus = agentIdle
	case "working":
		ag.AgentStatus = agentWorking
	case "blocked", "error":
		ag.AgentStatus = agentBlocked
	case "done":
		ag.AgentStatus = agentDone
	default:
		ag.AgentStatus = agentUnknown
	}
	return ag
}

// coreRepoScript prints, for each folder given, the git directory its
// repository shares (the main one's for a worktree) and the branch checked out,
// tab separated, each empty without one.
const coreRepoScript = `for d; do printf '%s\t%s\n' "$(git -C "$d" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" "$(git -C "$d" symbolic-ref --short -q HEAD 2>/dev/null)"; done`

// streamHerdrCore subscribes to herdr-core's events and calls emit with the
// terminals, as items in the order of the layout document and the workspaces
// they form, first from its snapshot, then each time an event or a change of
// the document changes them. It returns when the stream ends, or when nothing
// arrived for silence, as herdr-core sends a heartbeat every 15 s; the error
// says why. repos caches what git said of the workspaces' folders; it
// belongs to the caller's goroutine and this one's. The document is kept in
// doc.
func streamHerdrCore(ctx context.Context, h herdrHost, silence time.Duration, home string, repos *coreRepos, doc *coreDoc, emit func([]muxItem, []muxWorkspace)) error {
	st, err := h.stream(ctx, "connect")
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()
	var quiet atomic.Bool
	watchdog := time.AfterFunc(silence, func() { quiet.Store(true); _ = st.Close() })
	defer watchdog.Stop()
	rpc := &coreRPC{w: st, r: bufio.NewReader(st)}

	// The document is followed from before it is read, so no change is missed.
	docs, err := h.stream(ctx, "connect")
	if err != nil {
		return err
	}
	defer func() { _ = docs.Close() }()
	defer context.AfterFunc(ctx, func() { _ = docs.Close() })()
	docRPC := &coreRPC{w: docs, r: bufio.NewReader(docs)}
	if err := docRPC.call("events.subscribe", map[string]any{"docs": []string{coreLayoutDoc}}, &struct{}{}); err != nil {
		return err
	}
	layout, version, err := readCoreDoc(rpc)
	if err != nil {
		return err
	}
	doc.put(layout, version)

	var sub struct {
		Seq       uint64         `json:"seq"`
		Terminals []coreTerminal `json:"terminals"`
	}
	if err := rpc.call("events.subscribe", struct{}{}, &sub); err != nil {
		return err
	}
	var (
		mu         sync.Mutex // guards what follows and repos
		feed       = coreFeed{terms: liveTerminals(sub.Terminals), seq: sub.Seq}
		items      []muxItem
		workspaces []muxWorkspace
		sent       bool
	)
	feed.rememberShells()
	refresh := func() {
		mu.Lock()
		defer mu.Unlock()
		newItems, newWorkspaces := buildHerdrCore(ctx, h, home, repos, doc.get(), feed.terms)
		if !sent || !reflect.DeepEqual(items, newItems) || !reflect.DeepEqual(workspaces, newWorkspaces) {
			items, workspaces, sent = newItems, newWorkspaces, true
			emit(items, workspaces)
		}
	}
	refresh()

	// A change of the document is read in full, then shown; if that fails the
	// stream ends, which closes the other connection's read.
	var docErr atomic.Pointer[error]
	docDone := make(chan struct{})
	go func() {
		defer close(docDone)
		defer errorreport.RecoverAndRepanicWithTags("mux.follow", "layout")
		err := followCoreDoc(ctx, h, docRPC, doc, refresh)
		if ctx.Err() == nil {
			docErr.Store(&err)
			_ = st.Close()
		}
	}()
	defer func() { _ = docs.Close(); <-docDone }()

	for {
		line, err := rpc.r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			if e := docErr.Load(); e != nil {
				return *e
			}
			if quiet.Load() {
				return errors.New("herdr-core stopped sending events")
			}
			if errors.Is(err, io.EOF) {
				return errors.New("herdr-core ended the event stream")
			}
			return fmt.Errorf("read herdr-core events: %w", err)
		}
		watchdog.Reset(silence)
		var n coreNote
		if err := json.Unmarshal(line, &n); err != nil {
			slog.Debug("herdr-core event ignored: unreadable", "error", err, "bytes", len(line))
			continue
		}
		mu.Lock()
		changed := feed.apply(n)
		mu.Unlock()
		if changed {
			refresh()
		}
	}
}

// followCoreDoc reads the notes of the connection subscribed to the layout
// document and takes the document into doc, and calls changed, when it
// changes. It returns why the connection ended.
func followCoreDoc(ctx context.Context, h herdrHost, rpc *coreRPC, doc *coreDoc, changed func()) error {
	for {
		line, err := rpc.r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return fmt.Errorf("read herdr-core layout events: %w", err)
		}
		var n struct {
			Params struct {
				Type string `json:"type"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &n) != nil || n.Params.Type != "doc" {
			continue
		}
		err = withCore(ctx, h, func(rpc *coreRPC) error {
			layout, version, err := readCoreDoc(rpc)
			if err == nil && doc.put(layout, version) {
				changed()
			}
			return err
		})
		if err != nil {
			return err
		}
	}
}

// buildHerdrCore groups terminals into items and workspaces by the layout, in
// its order. A workspace the user didn't name is named after the repository,
// or else the folder, its first terminal is in. While it has one tab running a
// titled agent, the sidebar shows that title instead.
func buildHerdrCore(ctx context.Context, h herdrHost, home string, repos *coreRepos, layout coreLayout, terms []coreTerminal) ([]muxItem, []muxWorkspace) {
	byAddress := make(map[string]coreTerminal, len(terms))
	for _, t := range terms {
		byAddress[t.Address] = t
	}
	items := make([]muxItem, 0, len(terms))
	var workspaces []muxWorkspace
	folders := map[string]string{}  // workspace id → its first terminal's folder
	activity := map[string]string{} // workspace id → what its terminals are doing
	for _, w := range layout.reconcile(terms).Workspaces {
		for _, tb := range w.Tabs {
			for i, addr := range tb.Panes {
				t := byAddress[addr]
				it := muxItem{id: t.Address, title: coreTitle(t, home), dir: t.Cwd, workspace: w.ID, agent: coreAgent(t), lost: t.Lost}
				if t.Foreground != nil {
					it.dir = t.Foreground.Cwd
					if _, shell := shellNames[t.Foreground.Name]; !shell {
						// A program may move anywhere, as one that works in a
						// temporary folder does; the terminal stays where its
						// shell is.
						it.dir = cmp.Or(t.ShellCwd, it.dir)
						it.program = cmp.Or(commandLabel(t.Foreground.Argv), t.Foreground.Name)
					}
				}
				if i == 0 {
					it.splitPercent, it.crossPercent, it.lead = tb.Split, tb.Cross, tb.Lead
				} else {
					it.split, it.vertical = tb.Panes[0], tb.Vertical
				}
				items = append(items, it)
				state, title := "", t.Title
				if it.agent != nil {
					// An agent animates its title, so only its state counts.
					state, title = string(it.agent.AgentStatus), ""
				}
				activity[w.ID] += strings.Join([]string{it.id, it.dir, it.program, state, title, ""}, "\x00")
				if _, ok := folders[w.ID]; !ok {
					folders[w.ID] = it.dir
					workspaces = append(workspaces, muxWorkspace{id: w.ID, name: w.Name})
				}
			}
		}
		if w.Name == "" && len(w.Tabs) == 1 {
			for _, addr := range w.Tabs[0].Panes {
				if title := coreAgentTitle(byAddress[addr]); title != "" {
					workspaces[len(workspaces)-1].title = title
					break
				}
			}
		}
	}
	var ask []string
	for id, dir := range folders {
		_, known := repos.names[dir]
		if (!known || repos.activity[id] != activity[id]) && !slices.Contains(ask, dir) {
			ask = append(ask, dir)
		}
		repos.activity[id] = activity[id]
	}
	if len(ask) > 0 {
		slices.Sort(ask)
		findCoreRepos(ctx, h, ask, repos)
	}
	for i, w := range workspaces {
		dir := folders[w.id]
		workspaces[i].name = cmp.Or(w.name, repos.names[dir], path.Base(abbreviateHome(dir, home)))
		workspaces[i].branch = repos.branches[dir]
	}
	return items, workspaces
}

// findCoreRepos records in repos the repository and branch of each folder. It asks over a
// connection of its own, as the event stream's would interleave the answer
// with notifications. Not worth failing for: the workspaces then take their
// folders' names and show no branch.
func findCoreRepos(ctx context.Context, h herdrHost, folders []string, repos *coreRepos) {
	var out struct {
		Stdout []byte `json:"stdout"` // base64 in the JSON
	}
	if err := execCore(ctx, h, append([]string{"sh", "-c", coreRepoScript, "sh"}, folders...), &out); err != nil {
		log.Printf("find the repositories of herdr-core workspaces: %v", err)
	}
	lines := strings.Split(string(out.Stdout), "\n")
	for i, dir := range folders {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		gitDir, branch, _ := strings.Cut(line, "\t")
		repos.names[dir], repos.branches[dir] = repoName(gitDir), strings.TrimSpace(branch)
	}
}

func execCore(ctx context.Context, h herdrHost, argv []string, out any) error {
	return withCore(ctx, h, func(rpc *coreRPC) error {
		return rpc.call("machine.exec", map[string]any{"argv": argv}, out)
	})
}

// withCore calls fn with a connection of its own to herdr-core.
func withCore(ctx context.Context, h herdrHost, fn func(*coreRPC) error) error {
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	st, err := h.stream(ctx, "connect")
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()
	return fn(&coreRPC{w: st, r: bufio.NewReader(st)})
}

// coreFeed is the terminals of herdr-core as its events change them.
type coreFeed struct {
	terms []coreTerminal
	// seq is the last event taken; those up to it are in the terminals.
	seq uint64
}

// rememberShells notes where the terminals whose shell is in front are.
func (f *coreFeed) rememberShells() {
	for i, t := range f.terms {
		if t.Foreground == nil {
			continue
		}
		if _, shell := shellNames[t.Foreground.Name]; shell {
			f.terms[i].ShellCwd = t.Foreground.Cwd
		}
	}
}

// coreNote is a notification of herdr-core's event stream.
type coreNote struct {
	Method string `json:"method"`
	Params struct {
		Type      string          `json:"type"`
		Terminal  string          `json:"terminal"`
		Seq       uint64          `json:"seq"`
		Data      json.RawMessage `json:"data"`
		Terminals []coreTerminal  `json:"terminals"`
	} `json:"params"`
}

func liveTerminals(terms []coreTerminal) []coreTerminal {
	return slices.DeleteFunc(terms, func(t coreTerminal) bool { return t.State == "finished" })
}

// apply takes a note and reports whether it changed the terminals. A
// "missed" note carries a fresh snapshot, after which the events it already
// holds are skipped.
func (f *coreFeed) apply(n coreNote) bool {
	p := n.Params
	defer f.rememberShells()
	if n.Method == "missed" {
		old := f.terms
		f.terms, f.seq = liveTerminals(p.Terminals), p.Seq
		for i, t := range f.terms {
			if j := slices.IndexFunc(old, func(o coreTerminal) bool { return o.Address == t.Address }); j >= 0 {
				f.terms[i].ShellCwd = old[j].ShellCwd
			}
		}
		return true
	}
	if n.Method != "event" || p.Seq <= f.seq {
		return false
	}
	f.seq = p.Seq
	i := slices.IndexFunc(f.terms, func(t coreTerminal) bool { return t.Address == p.Terminal })
	switch {
	case p.Type == "created" && i < 0:
		var t coreTerminal
		if json.Unmarshal(p.Data, &t) != nil || t.State == "finished" {
			return false
		}
		f.terms = append(f.terms, t)
		return true
	case i < 0:
		slog.Debug("herdr-core event ignored: unknown terminal", "type", p.Type, "terminal", p.Terminal, "seq", p.Seq)
		return false
	case p.Type == "finished" || p.Type == "removed":
		f.terms = slices.Delete(f.terms, i, i+1)
		return true
	}
	t := &f.terms[i]
	switch p.Type {
	case "lost", "restarted":
		t.Lost = p.Type == "lost"
		return true
	case "status":
		var d struct {
			Reported bool        `json:"reported"`
			Status   *coreStatus `json:"status"`
		}
		err := json.Unmarshal(p.Data, &d)
		t.Reported, t.Status = d.Reported, d.Status
		logBadCoreEvent(p.Type, p.Terminal, err)
		return err == nil
	case "title", "labels", "turn": // the data has the terminal's own fields
		var d coreTerminal
		if err := json.Unmarshal(p.Data, &d); err != nil {
			logBadCoreEvent(p.Type, p.Terminal, err)
			return false
		}
		switch p.Type {
		case "title":
			t.Title = d.Title
		case "labels":
			t.Labels = d.Labels
		default:
			t.Turn = d.Turn
		}
		return true
	case "foreground":
		t.Foreground = &coreForeground{}
		err := json.Unmarshal(p.Data, t.Foreground)
		logBadCoreEvent(p.Type, p.Terminal, err)
		return err == nil
	}
	return false
}

func logBadCoreEvent(kind, terminal string, err error) {
	if err != nil {
		slog.Debug("herdr-core event ignored: unreadable data", "type", kind, "terminal", terminal, "error", err)
	}
}

// repoName is the name of the repository whose shared git directory is
// gitDir: "/src/app/.git" and "/srv/app.git" are both "app".
func repoName(gitDir string) string {
	gitDir = strings.TrimSpace(gitDir)
	if gitDir == "" {
		return ""
	}
	gitDir = path.Clean(gitDir)
	if path.Base(gitDir) == ".git" {
		return path.Base(path.Dir(gitDir))
	}
	return strings.TrimSuffix(path.Base(gitDir), ".git")
}

// coreTitle names a terminal's tab: the title of the agent in front, else
// the name it was given, else the program in front unless that is a shell,
// else the folder it is in. The agent comes before the name, as a client
// such as herdr's own UI names the terminals it starts after itself.
func coreTitle(t coreTerminal, home string) string {
	fg := t.Foreground
	if title := cmp.Or(coreAgentTitle(t), t.Name); title != "" {
		return title
	}
	if fg == nil {
		return abbreviateHome(t.Cwd, home)
	}
	if _, shell := shellNames[fg.Name]; !shell {
		return cmp.Or(commandLabel(fg.Argv), fg.Name)
	}
	return abbreviateHome(fg.Cwd, home)
}

// coreAgentTitle is the title of the agent in front of a terminal, or "". An
// agent is a program that reports a status, or one known by name; other
// programs' titles are left out.
func coreAgentTitle(t coreTerminal) string {
	if t.Foreground == nil {
		return ""
	}
	if _, shell := shellNames[t.Foreground.Name]; shell {
		return ""
	}
	if t.Status != nil {
		return cmp.Or(t.Status.Title, t.Title)
	}
	// shortcut: an agent run through an interpreter shows as "node" and keeps
	// that name until it reports a status.
	if slices.ContainsFunc(herdrAgentKinds, func(k struct{ kind, name string }) bool { return k.kind == t.Foreground.Name }) {
		return t.Title
	}
	return ""
}

// coreRPC calls herdr-core's JSON-RPC API, one line each way.
type coreRPC struct {
	w  io.Writer
	r  *bufio.Reader
	id int
}

func (c *coreRPC) call(method string, params, result any) error {
	c.id++
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	if _, err := c.w.Write(append(req, '\n')); err != nil {
		return fmt.Errorf("call herdr-core: %w", err)
	}
	line, err := c.r.ReadBytes('\n')
	if len(line) == 0 && err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("herdr-core ended without answering")
		}
		return fmt.Errorf("read herdr-core: %w", err)
	}
	// A failed call, and a failure before any (as a bad setup), both carry
	// error.message.
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
			Data    struct {
				Kind string `json:"kind"`
			} `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return fmt.Errorf("read herdr-core %s: %w", method, err)
	}
	if reply.Error != nil {
		return &herdrError{Kind: reply.Error.Data.Kind, Message: reply.Error.Message}
	}
	if err := json.Unmarshal(reply.Result, result); err != nil {
		return fmt.Errorf("read herdr-core %s: %w", method, err)
	}
	return nil
}

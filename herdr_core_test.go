package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestListHerdrCoreGroupsWorkspaces(t *testing.T) {
	f := &fakeCore{repos: map[string]string{"/home/dev/src/app/web": "/home/dev/src/app/.git\n"}}
	root := f.add("/home/dev/src/app/web", "")
	f.add("/home/dev/src/app", root)
	f.exec("t2", "vim")
	f.add("/home/dev", "")
	f.add("/srv/site", "")
	repos := map[string]string{}

	items, workspaces := buildHerdrCore(context.Background(), f, "/home/dev", repos, f.list())
	want := []muxWorkspace{{id: "t1", name: "app"}, {id: "t3", name: "~"}, {id: "t4", name: "site"}}
	if !slices.Equal(workspaces, want) {
		t.Fatalf("workspaces = %+v", workspaces)
	}
	if items[0].title != "~/src/app/web" || items[1].title != "vim" || items[1].workspace != "t1" {
		t.Fatalf("items = %+v", items)
	}

	// A workspace is named after the folder its first tab is in now, and a
	// folder's repository is looked up once.
	f.cd("t4", "/srv/other")
	if _, workspaces = buildHerdrCore(context.Background(), f, "/home/dev", repos, f.list()); workspaces[2].name != "other" {
		t.Fatalf("workspaces = %+v", workspaces)
	}
	if f.execs != 2 {
		t.Fatalf("looked up repositories %d times", f.execs)
	}
}

func TestRepoName(t *testing.T) {
	for in, want := range map[string]string{"/src/app/.git\n": "app", "/srv/app.git": "app", "": "", "/src/app/.git/": "app"} {
		if got := repoName(in); got != want {
			t.Errorf("repoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHerdrCoreWorkspaces(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{repos: map[string]string{"/home/dev/src/foo": "/home/dev/src/foo/.git"}}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/foo", "t1")
	f.add("/home/dev/src/bar", "")
	a.programHosts = func(place, string) herdrHost { return f }

	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return s.workspace == "t1" && len(s.tabs) == 2 })
	tt.Frame()
	click(t, tt, "bar")
	if s.workspace != "t3" || len(s.tabs) != 1 || s.tabs[0].panes[0].muxID != "t3" {
		t.Fatalf("showing %q with tabs %v", s.workspace, tabLabels(a, s))
	}

	// The workspace follows its first tab's folder.
	f.cd("t3", "/home/dev/src/baz")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return tt.HasText("baz") })
	if got := tabLabels(a, s); !slices.Equal(got, []string{"~/src/baz"}) {
		t.Fatalf("tabs = %v", got)
	}

	// A new tab joins the shown workspace; a new workspace is shown alone.
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if run := f.lastRun(); !slices.Contains(run, coreWorkspaceLabel+"=t3") || !slices.Contains(run, "/home/dev/src/baz") || !slices.Contains(run, "--keep") {
		t.Fatalf("ran %v", run)
	}
	a.newWorkspace(s)
	waitFor(t, tt, func() bool { return s.workspace == "t5" && len(s.tabs) == 1 })
	if run := f.lastRun(); slices.ContainsFunc(run, func(arg string) bool { return strings.HasPrefix(arg, coreWorkspaceLabel+"=") }) {
		t.Fatalf("the new workspace's terminal joined one: %v", run)
	}
	waitFor(t, tt, func() bool { return len(a.mux[muxKey(s)].workspaces) == 3 })
	if s.workspace != "t5" || len(s.tabs) != 1 {
		t.Fatalf("showing %q with tabs %v", s.workspace, tabLabels(a, s))
	}
}

func TestHerdrCoreSplits(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	tab := s.tabs[0]

	// A split is a terminal of the tab's workspace, labelled with the tab's
	// terminal, and stays in the tab once listed.
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(tab.panes) == 2 })
	if run := f.lastRun(); !slices.Contains(run, coreSplitLabel+"=t1") || !slices.Contains(run, coreWorkspaceLabel+"=t1") || !slices.Contains(run, "/home/dev/src/foo") {
		t.Fatalf("ran %v", run)
	}
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return len(a.mux[muxKey(s)].items) == 2 })
	tt.Frame()
	if len(s.tabs) != 1 || len(tab.panes) != 2 || tab.panes[1].muxID != "t2" || tab.focus != 1 {
		t.Fatalf("tabs %v, panes %d, focus %d", tabLabels(a, s), len(tab.panes), tab.focus)
	}

	// Closing the split ends its terminal; closing the tab ends both.
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(f.list()) == 1 && len(a.mux[muxKey(s)].items) == 1 })
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(f.list()) == 2 && len(tab.panes) == 2 })
	a.removeTab(s, tab)
	// An empty session starts a terminal of its own again.
	waitFor(t, tt, func() bool {
		return !slices.ContainsFunc(f.list(), func(ct coreTerminal) bool { return ct.Address == "t1" || ct.Address == "t3" })
	})
}

func TestCoreSplits(t *testing.T) {
	items := []muxItem{{id: "t1"}, {id: "t2", split: "t1"}, {id: "t3", split: "t1"}, {id: "t4", split: "t9"}}
	tabs, splits := coreSplits(items)
	if len(tabs) != 3 || tabs[0].id != "t1" || tabs[1].id != "t3" || tabs[2].id != "t4" || splits["t1"].id != "t2" {
		t.Fatalf("tabs %v, splits %v", tabs, splits)
	}
}

func (f *fakeCore) list() []coreTerminal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.terms)
}

// fakeCore is a herdr-core that answers its CLI and its JSON-RPC API from
// terminals it keeps.
type fakeCore struct {
	mu    sync.Mutex
	terms []coreTerminal
	// repos are the git directories of folders, as git prints them.
	repos map[string]string
	execs int
	runs  [][]string
	// stale makes starts fail as a core does after its executable was replaced,
	// until it restarts, which restarts counts.
	stale    bool
	restarts int
	started  int
	// seq numbers the events, which go to subs.
	seq  uint64
	subs []*fakeCoreConn
}

// emit sends an event of terminal addr to the subscribers; the caller holds
// f.mu.
func (f *fakeCore) emit(typ, addr string, data any) {
	f.seq++
	f.notify(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": typ, "terminal": addr, "seq": f.seq, "data": data}})
}

func (f *fakeCore) notify(note any) {
	line, _ := json.Marshal(note)
	for _, c := range f.subs {
		c.enqueue(append(line, '\n'))
	}
}

// resync tells the subscribers they missed events, with the terminals now.
func (f *fakeCore) resync() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.notify(map[string]any{"jsonrpc": "2.0", "method": "missed", "params": map[string]any{"seq": f.seq, "terminals": f.terms}})
}

// drop ends the subscribers' streams.
func (f *fakeCore) drop() {
	f.mu.Lock()
	subs := slices.Clone(f.subs)
	f.mu.Unlock()
	for _, c := range subs {
		_ = c.Close()
	}
}

// add starts a shell in dir, in workspace when it is not "", and returns its
// address.
func (f *fakeCore) add(dir, workspace string) string {
	labels := map[string]string{}
	if workspace != "" {
		labels[coreWorkspaceLabel] = workspace
	}
	return f.start(dir, labels)
}

func (f *fakeCore) start(dir string, labels map[string]string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	addr := "t" + strconv.Itoa(f.started)
	f.terms = append(f.terms, coreTerminal{Address: addr, Cwd: dir, Labels: labels, Foreground: &coreForeground{Name: "zsh", Cwd: dir}})
	f.emit("created", addr, f.terms[len(f.terms)-1])
	return addr
}

func (f *fakeCore) term(addr string) *coreTerminal {
	i := slices.IndexFunc(f.terms, func(ct coreTerminal) bool { return ct.Address == addr })
	return &f.terms[i]
}

// lose and recover emit the loss of the program of addr and its restart as a
// shell.
func (f *fakeCore) lose(addr string)    { f.emitLifecycle("lost", addr) }
func (f *fakeCore) recover(addr string) { f.emitLifecycle("restarted", addr) }

func (f *fakeCore) emitLifecycle(typ, addr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emit(typ, addr, map[string]any{})
}

// cd moves the shell of addr to dir.
func (f *fakeCore) cd(addr, dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Foreground = &coreForeground{Name: "zsh", Cwd: dir}
	f.emit("foreground", addr, ct.Foreground)
}

// exec runs program in the shell of addr.
func (f *fakeCore) exec(addr, program string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Foreground = &coreForeground{Name: program, Cwd: ct.Foreground.Cwd}
	f.emit("foreground", addr, ct.Foreground)
}

// report sets the status the program in front of addr reported.
func (f *fakeCore) report(addr, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Reported, ct.Status = true, &coreStatus{State: state, App: "claude"}
	f.emit("status", addr, map[string]any{"reported": true, "status": ct.Status})
}

func (f *fakeCore) lastRun() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

func (f *fakeCore) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	switch args[0] {
	case "kill":
		f.terms = slices.DeleteFunc(f.terms, func(ct coreTerminal) bool { return ct.Address == args[1] })
		f.emit("removed", args[1], map[string]any{})
	case "run":
		f.runs = append(f.runs, args)
	case "server":
		f.restarts++
		f.stale = false
	}
	stale := args[0] == "run" && f.stale
	f.mu.Unlock()
	if stale {
		return nil, &herdrError{Kind: "unavailable", Message: "holder build 1 is not current for core build 2"}
	}
	if args[0] != "run" {
		return nil, nil
	}
	labels := map[string]string{}
	for i, arg := range args {
		if arg == "--label" {
			k, v, _ := strings.Cut(args[i+1], "=")
			labels[k] = v
		}
	}
	out, _ := json.Marshal(map[string]string{"address": f.start(args[slices.Index(args, "--cwd")+1], labels)})
	return out, nil
}

func (f *fakeCore) stream(_ context.Context, args ...string) (io.ReadWriteCloser, error) {
	if args[0] != "connect" {
		return nil, errors.New("unexpected " + strings.Join(args, " "))
	}
	return newFakeCoreConn(f), nil
}

func (f *fakeCore) startServer(context.Context) error    { return nil }
func (f *fakeCore) home(context.Context) (string, error) { return "/home/dev", nil }
func (f *fakeCore) release()                             {}

// fakeCoreConn answers each request line written to it with a line to read;
// once it subscribed, it reads the events too.
type fakeCoreConn struct {
	core   *fakeCore
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newFakeCoreConn(f *fakeCore) *fakeCoreConn {
	c := &fakeCoreConn{core: f}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *fakeCoreConn) enqueue(line []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf.Write(line)
	c.cond.Broadcast()
}

func (c *fakeCoreConn) Write(b []byte) (int, error) {
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Argv []string `json:"argv"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b, &req); err != nil {
		return 0, fmt.Errorf("read request: %w", err)
	}
	f := c.core
	f.mu.Lock()
	var result any
	switch req.Method {
	case "terminal.list":
		result = map[string]any{"terminals": slices.Clone(f.terms)}
	case "events.subscribe":
		result = map[string]any{"seq": f.seq, "terminals": slices.Clone(f.terms)}
		f.subs = append(f.subs, c)
	case "machine.exec":
		f.execs++
		var out strings.Builder
		for _, dir := range req.Params.Argv[4:] {
			out.WriteString(strings.TrimSuffix(f.repos[dir], "\n") + "\n")
		}
		result = map[string]any{"stdout": []byte(out.String())}
	}
	reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	c.enqueue(append(reply, '\n'))
	f.mu.Unlock()
	return len(b), nil
}

func (c *fakeCoreConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.buf.Len() == 0 && !c.closed {
		c.cond.Wait()
	}
	if c.buf.Len() == 0 {
		return 0, io.EOF
	}
	return c.buf.Read(b) //nolint:wrapcheck // io.Reader contract
}

func (c *fakeCoreConn) Close() error {
	c.core.mu.Lock()
	c.core.subs = slices.DeleteFunc(c.core.subs, func(x *fakeCoreConn) bool { return x == c })
	c.core.mu.Unlock()
	c.mu.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.mu.Unlock()
	return nil
}

func TestCreateMuxRestartsAStaleCoreOnce(t *testing.T) {
	f := &fakeCore{stale: true}
	id, err := createMux(context.Background(), f, kindHerdrCore, "/home/dev", nil)
	if err != nil || id != "t1" || f.restarts != 1 || len(f.runs) != 2 {
		t.Fatalf("id %q, err %v, %d restarts, %d starts", id, err, f.restarts, len(f.runs))
	}
}

func TestCreateMuxReportsOtherRefusalsWithoutRestart(t *testing.T) {
	f := &refusingCore{fakeCore: &fakeCore{}, err: &herdrError{Kind: "spawn_failed", Message: "cannot start"}}
	if _, err := createMux(context.Background(), f, kindHerdrCore, "/home/dev", nil); err == nil || !strings.Contains(err.Error(), "cannot start") || f.restarts != 0 {
		t.Fatalf("err %v, %d restarts", err, f.restarts)
	}
}

// refusingCore refuses every start with err.
type refusingCore struct {
	*fakeCore
	err error
}

func (r *refusingCore) run(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == "run" {
		return nil, r.err
	}
	return r.fakeCore.run(ctx, args...)
}

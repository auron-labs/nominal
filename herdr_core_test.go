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

	items, workspaces, err := listHerdrCore(context.Background(), f, "/home/dev", repos)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, workspaces, err = listHerdrCore(context.Background(), f, "/home/dev", repos); err != nil || workspaces[2].name != "other" {
		t.Fatalf("workspaces = %+v, %v", workspaces, err)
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
	if run := f.lastRun(); !slices.Contains(run, coreWorkspaceLabel+"=t3") || !slices.Contains(run, "/home/dev/src/baz") {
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

// fakeCore is a herdr-core that answers its CLI and its JSON-RPC API from
// terminals it keeps.
type fakeCore struct {
	mu    sync.Mutex
	terms []coreTerminal
	// repos are the git directories of folders, as git prints them.
	repos map[string]string
	execs int
	runs  [][]string
}

type coreForeground = struct {
	Name string `json:"name"`
	Cwd  string `json:"cwd"`
}

// add starts a shell in dir, in workspace when it is not "", and returns its
// address.
func (f *fakeCore) add(dir, workspace string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	addr := "t" + strconv.Itoa(len(f.terms)+1)
	ct := coreTerminal{Address: addr, Cwd: dir, Foreground: &coreForeground{Name: "zsh", Cwd: dir}}
	if workspace != "" {
		ct.Labels = map[string]string{coreWorkspaceLabel: workspace}
	}
	f.terms = append(f.terms, ct)
	return addr
}

func (f *fakeCore) term(addr string) *coreTerminal {
	i := slices.IndexFunc(f.terms, func(ct coreTerminal) bool { return ct.Address == addr })
	return &f.terms[i]
}

// cd moves the shell of addr to dir.
func (f *fakeCore) cd(addr, dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.term(addr).Foreground = &coreForeground{Name: "zsh", Cwd: dir}
}

// exec runs program in the shell of addr.
func (f *fakeCore) exec(addr, program string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Foreground = &coreForeground{Name: program, Cwd: ct.Foreground.Cwd}
}

func (f *fakeCore) lastRun() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

func (f *fakeCore) run(_ context.Context, args ...string) ([]byte, error) {
	if args[0] != "run" {
		return nil, nil
	}
	f.mu.Lock()
	f.runs = append(f.runs, args)
	f.mu.Unlock()
	dir := args[slices.Index(args, "--cwd")+1]
	workspace := ""
	if i := slices.Index(args, "--label"); i >= 0 {
		workspace = strings.TrimPrefix(args[i+1], coreWorkspaceLabel+"=")
	}
	out, _ := json.Marshal(map[string]string{"address": f.add(dir, workspace)})
	return out, nil
}

func (f *fakeCore) stream(_ context.Context, args ...string) (io.ReadWriteCloser, error) {
	if args[0] != "connect" {
		return nil, errors.New("unexpected " + strings.Join(args, " "))
	}
	return &fakeCoreConn{core: f}, nil
}

func (f *fakeCore) startServer(context.Context) error    { return nil }
func (f *fakeCore) home(context.Context) (string, error) { return "/home/dev", nil }
func (f *fakeCore) release()                             {}

// fakeCoreConn answers each request line written to it with a line to read.
type fakeCoreConn struct {
	core    *fakeCore
	replies bytes.Buffer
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
	case "machine.exec":
		f.execs++
		var out strings.Builder
		for _, dir := range req.Params.Argv[4:] {
			out.WriteString(strings.TrimSuffix(f.repos[dir], "\n") + "\n")
		}
		result = map[string]any{"stdout": []byte(out.String())}
	}
	f.mu.Unlock()
	reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	c.replies.Write(append(reply, '\n'))
	return len(b), nil
}

func (c *fakeCoreConn) Read(b []byte) (int, error) { return c.replies.Read(b) } //nolint:wrapcheck // io.Reader contract
func (c *fakeCoreConn) Close() error               { return nil }

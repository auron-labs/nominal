package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func readFixture(t *testing.T) string {
	t.Helper()
	out, err := os.ReadFile("testdata/herdr_snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func loadSnapshot(t *testing.T) *herdrSnapshot {
	t.Helper()
	snap, err := parseHerdrSnapshot([]byte(readFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestWorkspaceName(t *testing.T) {
	// w94 is a worktree with one tab, labelled after its folder.
	snap := loadSnapshot(t)
	w := snap.workspace("w94")
	name := func(want string) {
		t.Helper()
		if got := snap.workspaceName(w); got != want {
			t.Errorf("name = %q, want %q", got, want)
		}
	}
	name("fix-login") // no agent

	pane := &snap.Panes[2]
	snap.Agents = []herdrAgent{{PaneID: pane.ID, Agent: "claude"}}
	name("fix-login") // the terminal is titled with a path

	pane.Title = "Fix session expiry"
	name("Fix session expiry")
	snap.Agents[0].Title = "Fix login"
	name("Fix login")

	w.Label = "fix/login"
	name("fix/login") // not a branch herdr listed
	snap.branches = map[string]string{w.Worktree.CheckoutPath: "fix/login"}
	name("Fix login")

	w.Label = "release blockers"
	name("release blockers")

	w.Label = "fix-login"
	snap.Tabs = append(snap.Tabs, herdrTab{ID: "w94:t4", WorkspaceID: "w94", Number: 4})
	name("fix-login")
}

func TestSnapshot(t *testing.T) {
	snap := loadSnapshot(t)
	snap.branches = map[string]string{"/home/dev/src/app.worktrees/fix-login": "fix/login"}

	w := snap.workspace("w94")
	if w == nil || w.Label != "fix-login" || snap.workspace("nope") != nil {
		t.Fatalf("workspace = %+v", w)
	}
	if got := snap.branch(w); got != "fix/login" {
		t.Errorf("branch = %q", got)
	}
	if got := snap.branch(snap.workspace("w9K")); got != "" {
		t.Errorf("branch outside git = %q", got)
	}

	tabs := snap.tabsOf("w6W")
	if len(tabs) != 2 || tabs[0].Number > tabs[1].Number {
		t.Errorf("tabs not in order: %+v", tabs)
	}
	first := snap.panesOf("w6W")[0]
	if a := snap.agentOf(first.ID); a == nil || a.DisplayAgent != "Claude Code" || a.AgentStatus != agentWorking {
		t.Errorf("agent = %+v", a)
	}
	if snap.agentOf("nope") != nil {
		t.Error("agent for unknown pane")
	}
}

func TestResolveHerdrFolder(t *testing.T) {
	for in, want := range map[string]string{
		"": "/home/me", "~": "/home/me", "~/src/app": "/home/me/src/app",
		"/srv/app/": "/srv/app", "/": "/",
		`~\src`: "/home/me/src",
	} {
		if got := resolveHerdrFolder(in, "/home/me"); got != want {
			t.Errorf("resolveHerdrFolder(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveHerdrFolderOnWindows(t *testing.T) {
	for in, want := range map[string]string{
		`~\src`: `C:\Users\me\src`, "~/src/app": `C:\Users\me\src\app`, "~": `C:\Users\me`, `D:\work\`: `D:\work`,
	} {
		if got := resolveHerdrFolder(in, `C:\Users\me`); got != want {
			t.Errorf("resolveHerdrFolder(%q) = %q, want %q", in, got, want)
		}
	}
}

// remoteShells are the shells a remote account may run commands in, of those
// installed here.
func remoteShells(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("remote shells are Unix shells")
	}
	var found []string
	for _, sh := range []string{"sh", "fish"} {
		if _, err := exec.LookPath(sh); err == nil {
			found = append(found, sh)
		}
	}
	if len(found) == 0 {
		t.Skip("no POSIX shell")
	}
	return found
}

func TestPosixQuote(t *testing.T) {
	for _, shell := range remoteShells(t) {
		for _, in := range []string{"plain", "", "it's", "a b", "$(rm -rf /)", "`x`", `a\b"c`, `\'`, `\\`, "line\nbreak", "'; exit 1; '"} {
			out, err := exec.Command(shell, "-c", "printf %s "+posixQuote(in)).Output() //nolint:gosec,noctx // the test's own shell
			if err != nil || string(out) != in {
				t.Errorf("%s: posixQuote(%q) = %s gave %q, %v", shell, in, posixQuote(in), out, err)
			}
		}
	}
	if line := commandLine("herdr", []string{"a b"}); !strings.HasSuffix(line, " 'a b'") {
		t.Errorf("command line %q", line)
	}
}

func TestParseHerdrVersion(t *testing.T) {
	if v, err := parseHerdrVersion("herdr 0.9.5\n"); err != nil || v != "0.9.5" {
		t.Errorf("got %q, %v", v, err)
	}
	if _, err := parseHerdrVersion("command not found"); err == nil {
		t.Error("accepted garbage")
	}
}

func TestHerdrFailure(t *testing.T) {
	err := herdrFailure(nil, []byte(`{"id":"x","error":{"code":"server_not_running","message":"no server"}}`), 1, errors.New("exit"))
	var he *herdrError
	if !errors.As(err, &he) || he.Code != errServerNotRunning || he.Message != "no server" {
		t.Errorf("got %v", err)
	}
	if err := herdrFailure(nil, []byte("sh: herdr: not found"), 127, errors.New("exit")); !errors.Is(err, errHerdrMissing) {
		t.Errorf("exit 127 = %v", err)
	}
}

// fakeHerdr answers herdr commands with canned output and records them.
type fakeHerdr struct {
	mu       sync.Mutex
	snapshot string
	calls    [][]string
	started  int
	// open, when set, is the stream of every terminal.
	open func() io.ReadWriteCloser
}

func (f *fakeHerdr) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	switch args[0] + " " + args[1] {
	case "api snapshot":
		return []byte(f.snapshot), nil
	case "workspace create":
		return []byte(`{"id":"x","result":{"workspace":{"workspace_id":"w9","label":"app"},"root_pane":{"pane_id":"w9:p1","terminal_id":"term_1"}}}`), nil
	case "tab create":
		return []byte(`{"id":"x","result":{"tab":{"tab_id":"w6W:t9","workspace_id":"w6W"},"root_pane":{"pane_id":"w6W:p9","tab_id":"w6W:t9","workspace_id":"w6W","terminal_id":"term_9"}}}`), nil
	case "worktree create":
		return []byte(`{"id":"x","result":{"workspace":{"workspace_id":"w77","label":"feat/export"}}}`), nil
	case "pane split":
		return []byte(`{"id":"x","result":{"pane":{"pane_id":"w6W:p8","tab_id":"w6W:t6","workspace_id":"w6W","terminal_id":"term_8"}}}`), nil
	case "pane process-info":
		// lazygit runs in w6W:p6; every other pane is at its shell.
		if args[3] == "w6W:p6" {
			return []byte(`{"id":"x","result":{"process_info":{"foreground_process_group_id":9,"foreground_processes":[{"name":"lazygit","pid":9}],"shell_pid":2}}}`), nil
		}
		return []byte(`{"id":"x","result":{"process_info":{"foreground_process_group_id":2,"foreground_processes":[{"name":"fish","pid":2}],"shell_pid":2}}}`), nil
	case "agent start", "pane close", "tab rename", "workspace close", "workspace rename":
		return []byte(`{"id":"x","result":{}}`), nil
	}
	return nil, errors.New("unexpected " + strings.Join(args, " "))
}

// called returns the recorded commands that start with verb and noun.
func (f *fakeHerdr) called(verb, noun string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if c[0] == verb && c[1] == noun {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeHerdr) stream(context.Context, ...string) (io.ReadWriteCloser, error) {
	if f.open != nil {
		return f.open(), nil
	}
	return nil, errors.New("no stream")
}

func (f *fakeHerdr) startServer(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	return nil
}
func (f *fakeHerdr) home(context.Context) (string, error) { return "/home/dev", nil }
func (f *fakeHerdr) release()                             {}

func TestCreateHerdrWorkspace(t *testing.T) {
	f := &fakeHerdr{}
	id, err := createHerdrWorkspace(context.Background(), f, "~/src/new")
	if err != nil || id != "w9" {
		t.Fatalf("created: %q, %v", id, err)
	}
	want := []string{"workspace", "create", "--cwd", "/home/dev/src/new", "--label", "new", "--no-focus"}
	if got := f.calls[len(f.calls)-1]; strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("create args = %v", got)
	}
}

// fakeScreen records the sizes the conn sets, in order with what Read returned.
type fakeScreen struct{ log *[]string }

func (s fakeScreen) Resize(cols, rows int) {
	*s.log = append(*s.log, fmt.Sprintf("resize %dx%d", cols, rows))
}

type pipeStream struct {
	io.Reader
	out    bytes.Buffer
	closed bool
}

func (p *pipeStream) Write(b []byte) (int, error) { return p.out.Write(b) } //nolint:wrapcheck // test double
func (p *pipeStream) Close() error                { p.closed = true; return nil }

func frame(w, h int, data string) string {
	b, _ := json.Marshal(map[string]any{"type": "terminal.frame", "width": w, "height": h, "bytes": base64.StdEncoding.EncodeToString([]byte(data))})
	return string(b) + "\n"
}

func TestHerdrConnRead(t *testing.T) {
	in := frame(80, 24, "one") + frame(80, 24, "two") + frame(100, 30, "three") +
		`{"type":"terminal.closed","reason":"pane closed"}` + "\n"
	ps := &pipeStream{Reader: strings.NewReader(in)}
	c := newHerdrConn(ps)
	var log []string
	c.setScreen(fakeScreen{&log})

	buf := make([]byte, 64)
	for {
		n, err := c.Read(buf)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			break
		}
		log = append(log, string(buf[:n]))
	}
	want := "resize 80x24,one,two,resize 100x30,three"
	if got := strings.Join(log, ","); got != want {
		t.Errorf("order = %s, want %s", got, want)
	}
	if c.closedReason() != "pane closed" {
		t.Errorf("reason = %q", c.closedReason())
	}
}

func TestHerdrConnWrites(t *testing.T) {
	ps := &pipeStream{Reader: strings.NewReader("")}
	c := newHerdrConn(ps)
	if _, err := c.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	if err := c.ResizePixels(90, 20, 8, 17); err != nil {
		t.Fatal(err)
	}
	c.scroll(-3)
	c.scroll(2)
	_ = c.Close()
	_ = c.Close()

	lines := strings.Split(strings.TrimSpace(ps.out.String()), "\n")
	got := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad line %q: %v", line, err)
		}
		got = append(got, m)
	}
	if len(got) != 5 {
		t.Fatalf("got %d messages: %v", len(got), got)
	}
	if b, _ := base64.StdEncoding.DecodeString(got[0]["bytes"].(string)); string(b) != "ls\r" || got[0]["type"] != "terminal.input" {
		t.Errorf("input = %v", got[0])
	}
	if got[1]["type"] != "terminal.resize" || got[1]["cols"] != float64(90) || got[1]["rows"] != float64(20) || got[1]["cell_width_px"] != float64(8) || got[1]["cell_height_px"] != float64(17) {
		t.Errorf("resize = %v", got[1])
	}
	if got[2]["direction"] != "up" || got[2]["lines"] != float64(3) || got[3]["direction"] != "down" || got[3]["lines"] != float64(2) {
		t.Errorf("scroll = %v %v", got[2], got[3])
	}
	if got[4]["type"] != "terminal.release" || !ps.closed {
		t.Errorf("close = %v, closed %v", got[4], ps.closed)
	}
}

func TestDetectedAgentHasAName(t *testing.T) {
	snap, err := parseHerdrSnapshot([]byte(`{"result":{"snapshot":{"agents":[{"pane_id":"w1:p1","agent":"claude","agent_status":"idle"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := agentTitle(snap.agentOf("w1:p1")); got != "Claude Code" {
		t.Fatalf("agent title = %q", got)
	}
}

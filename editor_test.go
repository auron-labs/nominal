package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/auron-labs/mygo/ui"
	"github.com/pkg/sftp"
)

// remoteEditor opens /srv/handler.go of the in-process server in an editor
// tab, as `nominal edit` in the SSH pane of its session does.
func remoteEditor(t *testing.T) (*app, *ui.Tester, sshServer, *sftp.Client, *pane, *editorFile) {
	t.Helper()
	a, tt := newTestApp(t)
	server := startSSHServer(t, "hunter2")
	r := addSavedRemote(t, a, server, "")
	s := a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, "~")
	shell := a.activePane()
	waitFor(t, tt, func() bool { return shell.status == statusConnected })
	t.Cleanup(a.closeAll)
	c, err := sftp.NewClient(shell.client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Mkdir("/srv"); err != nil {
		t.Fatal(err)
	}
	putFile(t, c, "/srv/handler.go", "package main\n\nfunc main() {}\n")

	a.remoteEdit(shell, "f;3;/srv/handler.go")
	if a.activePane() != shell {
		t.Fatal("the editor tab took the focus from the shell")
	}
	p := s.tabs[len(s.tabs)-1].panes[0]
	if p.edit == nil || p.edit.root != "/srv" {
		t.Fatalf("no editor tab of /srv: %+v", p.edit)
	}
	f := p.edit.files[0]
	waitFor(t, tt, func() bool { return f.st != nil })
	if got := f.st.CursorPos().Line; got != 2 {
		t.Errorf("caret on line %d, want 2", got)
	}
	a.selectTab(s, len(s.tabs)-1)
	tt.Frame()
	return a, tt, server, c, p, f
}

func putFile(t *testing.T, c *sftp.Client, name, text string) {
	t.Helper()
	w, err := c.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func readHandler(t *testing.T, c *sftp.Client) string {
	t.Helper()
	r, err := c.Open("/srv/handler.go")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var b bytes.Buffer
	if _, err := r.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestEditorSavesOverSFTP(t *testing.T) {
	a, tt, _, c, p, f := remoteEditor(t)
	if _, ok := tt.Find("handler.go"); !ok {
		t.Error("no tab for handler.go")
	}
	f.st.Insert("\t// entry\n")
	if !f.dirty() || a.allUnsaved() != 1 {
		t.Fatalf("an edit left the file clean: dirty %v, %d unsaved", f.dirty(), a.allUnsaved())
	}
	a.saveEditorFile(p, f)
	waitFor(t, tt, func() bool { return !f.saving && !f.dirty() })
	if got := readHandler(t, c); got != "package main\n\n\t// entry\nfunc main() {}\n" {
		t.Errorf("saved %q", got)
	}
}

func TestEditorAsksBeforeOverwritingAChangedFile(t *testing.T) {
	a, tt, _, c, p, f := remoteEditor(t)
	putFile(t, c, "/srv/handler.go", "package main\n\nfunc main() { run() }\n")
	f.st.Insert("// mine\n")
	a.saveEditorFile(p, f)
	waitFor(t, tt, func() bool { return a.conflictOpen })
	if got := readHandler(t, c); !strings.Contains(got, "run()") {
		t.Fatalf("the save replaced the other change: %q", got)
	}
	tt.Frame()
	if _, ok := tt.Find("Overwrite"); !ok {
		t.Fatal("no conflict dialog")
	}
	a.overwrite()
	waitFor(t, tt, func() bool { return !f.saving && !f.dirty() })
	if got := readHandler(t, c); !strings.Contains(got, "// mine") {
		t.Errorf("overwrite saved %q", got)
	}
}

func TestEditorSavesAfterReconnecting(t *testing.T) {
	a, tt, server, _, p, f := remoteEditor(t)
	server.drop()
	waitFor(t, tt, func() bool { return p.status != statusConnected })
	f.st.Insert("// offline\n")
	a.saveEditorFile(p, f)
	waitFor(t, tt, func() bool { return p.status == statusConnected && !f.pending && !f.saving && !f.dirty() })
	c, err := sftp.NewClient(p.client)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if got := readHandler(t, c); !strings.Contains(got, "// offline") {
		t.Errorf("the save waiting for the connection wrote %q", got)
	}
}

func TestEditHelperScript(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(home, "nominal")
	if err := os.WriteFile(helper, []byte(editHelperScript("box")), 0o700); err != nil { //nolint:gosec // a script the test runs
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "main.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args   []string
		status int
		osc    string
		says   string
	}{
		{[]string{"edit", "."}, 0, "\x1b]7520;edit;d;0;" + home + "\a", "Opened"},
		{[]string{"edit", "main.go:12"}, 0, "\x1b]7520;edit;f;12;" + filepath.Join(home, "main.go") + "\a", "Opened"},
		{[]string{"edit", "--line", "3", "main.go"}, 0, "\x1b]7520;edit;f;3;" + filepath.Join(home, "main.go") + "\a", "Opened"},
		{[]string{"edit", "gone.go"}, 1, "", "No such file on box: " + filepath.Join(home, "gone.go")},
		{[]string{"edit", "--new", "new.go"}, 0, "\x1b]7520;edit;f;0;" + filepath.Join(home, "new.go") + "\a", "Opened"},
		{[]string{"edit", "--line", "0", "main.go"}, 2, "", "--line takes a line number"},
		{[]string{"edit"}, 2, "", "Usage: nominal edit"},
		{[]string{"edit", "--bogus", "main.go"}, 2, "", "Unknown option --bogus"},
	} {
		cmd := exec.Command("sh", append([]string{helper}, tc.args...)...) //nolint:gosec,noctx // the test's own script
		cmd.Dir = home
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		status := 0
		if err != nil {
			status = cmd.ProcessState.ExitCode()
		}
		got := out.String()
		if status != tc.status || !strings.Contains(got, tc.says) || tc.osc != "" && !strings.Contains(got, tc.osc) || tc.osc == "" && strings.Contains(got, "\x1b]7520") {
			t.Errorf("nominal %q: status %d, printed %q", tc.args, status, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "new.go")); err != nil {
		t.Errorf("--new made no file: %v", err)
	}
}

func TestLocalEditTargetsForwardToTheApp(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "main.go")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	targets, status := localEditTargets([]string{"main.go:7", dir, "gone.go"}, dir, &out)
	if status != 1 || len(targets) != 2 || !strings.Contains(out.String(), "gone.go") {
		t.Fatalf("targets %q, status %d, printed %q", targets, status, out.String())
	}
	pane, reqs, ok := parseForwardedEdit(forwardedEdit("12", targets))
	want := []editRequest{{path: file, line: 7}, {path: dir, dir: true}}
	if !ok || pane != 12 || len(reqs) != 2 || reqs[0] != want[0] || reqs[1] != want[1] {
		t.Errorf("forwarded pane %d, %+v, %v; want 12, %+v", pane, reqs, ok, want)
	}
	if _, _, ok := parseForwardedEdit([]string{"-data-dir", "x"}); ok {
		t.Error("an ordinary launch read as an edit")
	}
}

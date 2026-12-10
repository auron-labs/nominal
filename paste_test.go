package main

import (
	"io"
	"mygo-terminal/locales"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/transfer"
	"github.com/auron-labs/mygo/ui"
	"github.com/pkg/sftp"
)

// uploaded waits for the shell to be typed a path of an upload of name, and
// returns what the remote holds there.
func uploaded(t *testing.T, tt *ui.Tester, server sshServer, p *pane, name string) string {
	t.Helper()
	typed := regexp.MustCompile(`/tmp/mygo-\w+/` + regexp.QuoteMeta(name))
	var at string
	waitFor(t, tt, func() bool {
		_, got := server.stats()
		at = typed.FindString(got)
		return at != ""
	})
	c, err := sftp.NewClient(p.client)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	f, err := c.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func makeTmp(t *testing.T, p *pane) {
	t.Helper()
	c, err := sftp.NewClient(p.client)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Mkdir("/tmp"); err != nil {
		t.Fatal(err)
	}
}

func pasteKey(tt *ui.Tester) {
	paste := defaultBinding(actPaste)
	tt.Key(paste.mods, paste.key)
}

func TestPastedImageAndDroppedFileUploadToTheRemote(t *testing.T) {
	tt, server, p := remoteSSHPane(t, time.Hour)
	makeTmp(t, p)
	waitForTerminalFocus(t, tt)

	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("pixels")))))
	pasteKey(tt)
	tt.Frame()
	click(t, tt, locales.UploadImage())
	if got := uploaded(t, tt, server, p, "image.png"); got != "pixels" {
		t.Fatalf("uploaded %q", got)
	}
	server.state.mu.Lock()
	modes := slices.Clone(server.state.modes)
	server.state.mu.Unlock()
	if !slices.Equal(modes, []os.FileMode{0o700}) {
		t.Fatalf("the upload's folder got %v", modes)
	}

	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !tt.DropFiles(ui.Point{X: 640, Y: 400}, file) {
		t.Fatal("the terminal took no drop")
	}
	tt.Frame()
	if got := uploaded(t, tt, server, p, "notes.txt"); got != "hello" {
		t.Fatalf("uploaded %q", got)
	}
}

func TestPastedImageAsBase64(t *testing.T) {
	tt, server, _ := remoteSSHPane(t, time.Hour)
	waitForTerminalFocus(t, tt)
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("pixels")))))
	pasteKey(tt)
	tt.Frame()
	click(t, tt, locales.PasteBase64())
	waitFor(t, tt, func() bool {
		_, got := server.stats()
		return strings.Contains(got, "cGl4ZWxz")
	})
}

func TestLocalPastedImageIsSaved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	a, tt := newTestApp(t)
	t.Cleanup(a.closeAll)
	a.openSession(place{kind: placeLocal}, "", t.TempDir())
	p := a.activePane()
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	image := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("pixels"))))
	if !a.pasteClipboard(p, image) {
		t.Fatal("the image was left to the terminal")
	}
	waitFor(t, tt, func() bool { return p.sending == 0 })
	files, err := filepath.Glob(filepath.Join(tmp, "mygo-paste-*", "image.png"))
	if err != nil || len(files) != 1 {
		t.Fatalf("saved %v, %v", files, err)
	}
	if got, err := os.ReadFile(files[0]); err != nil || string(got) != "pixels" {
		t.Fatalf("saved %q, %v", got, err)
	}
}

func TestDroppedFolderIsRefused(t *testing.T) {
	tt, server, _ := remoteSSHPane(t, time.Hour)
	tt.DropFiles(ui.Point{X: 640, Y: 400}, t.TempDir())
	waitFor(t, tt, func() bool { return tt.HasText(locales.FoldersNotUploaded()) })
	if _, got := server.stats(); got != "" {
		t.Fatalf("typed %q", got)
	}
}

func TestAProgramThatReadsTheClipboardKeepsItsImages(t *testing.T) {
	_, _, p := remoteSSHPane(t, time.Hour)
	if readsClipboard(p.term) {
		t.Fatal("a plain shell reads the clipboard")
	}
	p.term.Feed([]byte("\x1b[?5522h"))
	image := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("pixels"))))
	if !readsClipboard(p.term) || (&app{}).pasteClipboard(p, image) {
		t.Fatal("the image was taken from the program")
	}
}

func TestTextPasteIsLeftToTheTerminal(t *testing.T) {
	tt, server, _ := remoteSSHPane(t, time.Hour)
	waitForTerminalFocus(t, tt)
	tt.SetClipboard("echo hi")
	pasteKey(tt)
	waitFor(t, tt, func() bool {
		_, got := server.stats()
		return strings.Contains(got, "echo hi")
	})
}

func TestWSLPath(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\ada\a b.png`:                  "/mnt/c/Users/ada/a b.png",
		`\\wsl.localhost\Ubuntu\home\ada\x.txt`: "/home/ada/x.txt",
		`\\wsl$\ubuntu\etc\hosts`:               "/etc/hosts",
		`\\server\share\x`:                      "",
		`\\wsl.localhost\Debian\etc\hosts`:      "",
	} {
		got, err := wslPath("Ubuntu", in)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("wslPath(%s) = %q, %v", in, got, err)
		}
	}
}

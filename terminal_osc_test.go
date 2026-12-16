package main

import (
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

// chunks reads its pieces one Read at a time.
type chunks [][]byte

func (c *chunks) Read(b []byte) (int, error) {
	if len(*c) == 0 {
		return 0, io.EOF
	}
	n := copy(b, (*c)[0])
	if (*c)[0] = (*c)[0][n:]; len((*c)[0]) == 0 {
		*c = (*c)[1:]
	}
	return n, nil
}

func TestBusyTapFollowsOSC133(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pieces []string
		want   []bool
		edits  []string
	}{
		{"BEL", []string{"x\x1b]133;C\x07out\x1b]133;D;0\x07"}, []bool{true, false}, nil},
		{"ST", []string{"\x1b]133;C\x1b\\ out \x1b]133;D\x1b\\"}, []bool{true, false}, nil},
		{"split in the introducer", []string{"out\x1b", "]13", "3;", "C\x07"}, []bool{true}, nil},
		{"split in the terminator", []string{"\x1b]133;C;aid=1\x1b", "\\", "\x1b]133;D;1\x07"}, []bool{true, false}, nil},
		{"prompt start ends it", []string{"\x1b]133;C\x07", "\x1b]133;A\x07"}, []bool{true, false}, nil},
		{"other sequences", []string{"\x1b]0;C\x07\x1b]1337;133;C\x07\x1b[31mC\x1b]133;B\x07"}, nil, nil},
		{"the stream ending is no finish", []string{"\x1b]133;C\x07"}, []bool{true}, nil},
		{"edit", []string{"\x1b]7520;edit;f;12;/srv/a b.go\x07", "\x1b]7520;ed", "it;d;0;/srv\x1b\\"}, nil, []string{"f;12;/srv/a b.go", "d;0;/srv"}},
		{"edit too long", []string{"\x1b]7520;edit;f;0;/" + strings.Repeat("a", maxEditOSC) + "\x07"}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []bool
			var edits []string
			in := make(chunks, len(tc.pieces))
			for i, p := range tc.pieces {
				in[i] = []byte(p)
			}
			tap := newBusyTap(&in, func(b bool) { got = append(got, b) }, func(e string) { edits = append(edits, e) })
			out, err := io.ReadAll(tap)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != strings.Join(tc.pieces, "") {
				t.Errorf("stream changed: %q", out)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("busy changes = %v, want %v", got, tc.want)
			}
			if !slices.Equal(edits, tc.edits) {
				t.Errorf("edits = %q, want %q", edits, tc.edits)
			}
		})
	}
}

// sshPane opens an SSH session on the in-process server, whose shell echoes
// what is sent to the pane back as the program's output.
func sshPane(t *testing.T) (*app, *ui.Tester, *session, *pane) {
	t.Helper()
	a, tt := newTestApp(t)
	r := addSavedRemote(t, a, startSSHServer(t, "hunter2"), "")
	s := a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, "~")
	p := a.activePane()
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	t.Cleanup(a.closeAll)
	return a, tt, s, p
}

func TestSSHPaneBusyFromShellIntegration(t *testing.T) {
	a, tt, s, p := sshPane(t)
	p.term.Send([]byte("\x1b]133;C\x07"))
	waitFor(t, tt, func() bool { return p.command.running() })

	a.closeTab(s, s.tabs[0])
	tt.Frame()
	if !a.closeOpen {
		t.Fatal("no question for a running command")
	}
	click(t, tt, "Cancel")
	if a.closeOpen || len(a.sessions) != 1 || p.closed {
		t.Fatal("Cancel closed the tab")
	}

	a.requestCloseSession(s)
	tt.Frame()
	if !a.closeOpen || a.closeAsk.t != nil {
		t.Fatal("no question for the busy session")
	}
	click(t, tt, "Cancel")

	p.term.Send([]byte("\x1b]133;D;0\x07"))
	waitFor(t, tt, func() bool { return !p.command.running() })
	a.closeTab(s, s.tabs[0])
	if a.closeOpen || len(a.sessions) != 0 {
		t.Fatal("an idle shell was asked about")
	}
}

func TestLongSSHCommandNotifiesOnceOutOfSight(t *testing.T) {
	a, tt, s, first := sshPane(t)
	var notes []string
	var show func()
	a.notify = func(title, body string, c func()) { notes, show = append(notes, title+": "+body), c }
	run := func(p *pane) {
		p.term.Send([]byte("\x1b]133;C\x07"))
		waitFor(t, tt, func() bool { return p.command.running() })
		p.term.Send([]byte("\x1b]133;D;0\x07"))
		waitFor(t, tt, func() bool { return !p.command.running() })
	}

	// Too short, then in view: nothing.
	run(first)
	a.commandNotice = 0
	run(first)
	if len(notes) != 0 {
		t.Fatalf("notified %q", notes)
	}

	a.newTab(s)
	waitFor(t, tt, func() bool { return a.activePane().status == statusConnected })
	run(first)
	if len(notes) != 1 || s.tabs[0].alerts != 1 {
		t.Fatalf("notes %q, alerts %d", notes, s.tabs[0].alerts)
	}
	show()
	if a.activePane() != first {
		t.Fatal("the notification does not show the pane")
	}

	// A dropped connection is no finish.
	notes = nil
	a.newTab(s)
	first.term.Send([]byte("\x1b]133;C\x07"))
	waitFor(t, tt, func() bool { return first.command.running() })
	a.connectionLost(first, "gone", false)
	tt.Frame()
	if len(notes) != 0 || first.command.running() {
		t.Fatalf("notes %q, running %v", notes, first.command.running())
	}
}

func TestTerminalNotifyFromAnotherTab(t *testing.T) {
	a, tt, s, first := sshPane(t)
	type note struct{ title, body string }
	var got []note
	var click func()
	a.notify = func(title, body string, c func()) { got, click = append(got, note{title, body}), c }
	a.newTab(s)
	second := a.activePane()
	if second == first {
		t.Fatal("no second tab")
	}
	waitFor(t, tt, func() bool { return second.status == statusConnected })

	second.term.Send([]byte("\x1b]9;on screen\x07"))
	first.term.Send([]byte("\x1b]9;hello\x07"))
	waitFor(t, tt, func() bool { return len(got) > 0 })
	tt.Frame()
	if len(got) != 1 || got[0].body != "hello" || got[0].title == "" {
		t.Fatalf("notifications = %+v", got)
	}
	if s.tabs[0].alerts != 1 || s.tabs[1].alerts != 0 {
		t.Fatalf("alerts = %d, %d", s.tabs[0].alerts, s.tabs[1].alerts)
	}
	a.update(click)
	tt.Frame()
	if a.activePane() != first {
		t.Fatal("clicking the notification did not show the pane")
	}
}

func TestNewTabStartsInTheShellsDirectory(t *testing.T) {
	a, tt, s, p := sshPane(t)
	p.term.Send([]byte("\x1b]7;file://host/srv/app\x07"))
	waitFor(t, tt, func() bool { return p.dirNow() == "/srv/app" })
	a.newTab(s)
	if got := a.activePane().dir; got != "/srv/app" {
		t.Fatalf("new tab starts in %q", got)
	}
	if saved := a.savedSessions(); len(saved[0].Tabs) != 2 || !slices.Equal(saved[0].Tabs[1].Dirs, []string{"/srv/app"}) {
		t.Fatalf("saved tab folders = %v", saved[0].Tabs)
	}
}

func TestNewTabInLocalShellIgnoresAnotherMachinesDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows consoles have no foreground process")
	}
	a, tt := newTestApp(t)
	a.shells = []localShell{{Name: "sh", Path: "/bin/sh", Default: true}}
	s := a.openSession(place{kind: placeLocal}, a.shells[0].key(), "~")
	p := s.activeTab().active()
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	t.Cleanup(a.closeAll)

	// A command in front, as ssh is, reports the directory of another machine.
	p.term.Send([]byte("sleep 5\r"))
	waitFor(t, tt, func() bool { return p.command.running() })
	want := p.localDir
	p.term.Feed([]byte("\x1b]7;file://host/srv/app\x07"))
	waitFor(t, tt, func() bool { return p.dirNow() == "/srv/app" })

	a.newTab(s)
	if got := a.activePane().dir; got != want {
		t.Fatalf("new tab starts in %q, want the local shell's %q", got, want)
	}
}

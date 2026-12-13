package main

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

func TestZellijSessionNames(t *testing.T) {
	items, err := parseMuxList(kindZellij, []byte("my work [Created 2m ago] \n"))
	if err != nil || len(items) != 1 || items[0].id != "my work" {
		t.Fatalf("listed %+v, %v", items, err)
	}

	// An exited session's name is taken: attaching it would resurrect it.
	f := &fakeMux{short: "app\napp-2\n"}
	name, err := createMux(context.Background(), f, kindZellij, "/home/dev/app")
	if err != nil || name != "app-3" {
		t.Fatalf("created %q, %v", name, err)
	}

	if got := muxKillArgs(kindZellij, "my work"); !slices.Equal(got, []string{"delete-session", "--force", "my work"}) {
		t.Fatalf("closing runs %v", got)
	}
}

const zellijPaneList = `[
 {"id":0,"is_plugin":true,"is_focused":true},
 {"id":0,"is_plugin":false,"is_focused":true,"pane_cwd":"/srv/app"},
 {"id":1,"is_plugin":false,"is_focused":false,"pane_cwd":"/srv/api"}
]`

// zellijEvents is a stream whose lines the test writes.
type zellijEvents struct{ *io.PipeReader }

func (zellijEvents) Write(p []byte) (int, error) { return len(p), nil }

func openZellij(t *testing.T, f *fakeMux) (*app, *ui.Tester, *session) {
	t.Helper()
	// No zellij to attach with: the tab's terminal fails to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	hideSystemPrograms(t)
	a, tt := newTestApp(t)
	a.programHosts = func(place, string) herdrHost { return f }
	f.set("api [Created 1m ago] \n")
	s := a.openSession(place{kind: placeLocal}, kindZellij, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	return a, tt, s
}

func TestZellijTabFollowsFocusedFolder(t *testing.T) {
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	f := &fakeMux{panes: zellijPaneList, events: zellijEvents{r}}
	a, tt, s := openZellij(t, f)
	pn := s.tabs[0].panes[0]
	send := func(line string) {
		t.Helper()
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}

	send(`{"event":"initial_state","clients":[{"pane_id":"terminal_1"}]}`)
	waitFor(t, tt, func() bool { return pn.dirNow() == "/srv/api" })
	send(`{"event":"pane_focused","pane_id":"terminal_0"}`)
	waitFor(t, tt, func() bool { return pn.dirNow() == "/srv/app" })
	send(`{"event":"pane_cwd_changed","pane_id":"terminal_1","cwd":"/elsewhere"}`)
	send(`{"event":"pane_cwd_changed","pane_id":"terminal_0","cwd":"/srv/web"}`)
	waitFor(t, tt, func() bool { return pn.dirNow() == "/srv/web" })

	// The session list, which has no folders, leaves the tab's.
	a.syncMuxSession(s)
	if pn.dirNow() != "/srv/web" {
		t.Fatalf("folder after a list = %q", pn.dirNow())
	}

	// An ending session is listed again at once.
	f.set("other [Created 1s ago] \n")
	send(`{"event":"session_ending"}`)
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 && s.tabs[0].panes[0].muxID == "other" })
}

func TestZellijFolderWithoutEvents(t *testing.T) {
	_, tt, s := openZellij(t, &fakeMux{panes: zellijPaneList})
	waitFor(t, tt, func() bool { return s.tabs[0].panes[0].dirNow() == "/srv/app" })
}

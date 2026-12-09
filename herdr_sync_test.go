package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

// herdrFixtureApp opens a herdr session for folder at This PC against a place
// whose snapshot is the fixture, so that no poller runs.
func herdrFixtureApp(t *testing.T, folder string) (*app, *ui.Tester, *fakeHerdr, *session) {
	t.Helper()
	a, tt := newTestApp(t)
	f := &fakeHerdr{snapshot: readFixture(t)}
	a.herdr = map[string]*herdrPlace{"local": {
		host: f, cancel: func() {}, snap: loadSnapshot(t), home: "/home/dev", poke: make(chan struct{}, 1),
	}}
	s := a.openSession(place{kind: placeLocal}, kindHerdr, folder)
	if !s.started || len(s.tabs) != 0 {
		t.Fatalf("started = %v with %d tabs", s.started, len(s.tabs))
	}
	return a, tt, f, s
}

func tabLabels(a *app, s *session) []string {
	labels := make([]string, 0, len(s.tabs))
	for _, tb := range s.tabs {
		labels = append(labels, a.paneTitle(tb.panes[0]))
	}
	return labels
}

func TestHerdrTabsFollowSnapshot(t *testing.T) {
	a, _, _, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	if got := tabLabels(a, s); !slices.Equal(got, []string{"t3code", "ubiquity"}) {
		t.Fatalf("tabs = %v", got)
	}
	if s.active != 1 {
		t.Fatalf("active = %d, want herdr's active tab", s.active)
	}
	kept := s.tabs[1].panes[0]
	if kept.herdrTerminal != "term_66175d7e2c8ff2" || kept.session != s {
		t.Fatalf("pane = %+v", kept)
	}

	// A new pane adds a tab; the panes already shown keep their terminals.
	hp := a.herdr["local"]
	hp.snap.Tabs = append(hp.snap.Tabs, herdrTab{ID: "w6W:t7", WorkspaceID: "w6W", Label: "build", Number: 7})
	hp.snap.Panes = append(hp.snap.Panes, herdrPane{ID: "w6W:p7", TabID: "w6W:t7", WorkspaceID: "w6W", TerminalID: "term_7", Cwd: "/home/dev/src/app"})
	a.syncHerdr("local")
	if got := tabLabels(a, s); !slices.Equal(got, []string{"t3code", "ubiquity", "build"}) {
		t.Fatalf("tabs after a new pane = %v", got)
	}
	if s.tabs[1].panes[0] != kept || s.active != 1 {
		t.Fatal("the shown pane was replaced or lost the selection")
	}

	// A closed pane takes its tab, and its terminal, with it.
	gone := s.tabs[0].panes[0]
	hp.snap.Panes = slices.DeleteFunc(hp.snap.Panes, func(p herdrPane) bool { return p.ID == "w6W:p5" })
	a.syncHerdr("local")
	if got := tabLabels(a, s); !slices.Equal(got, []string{"ubiquity", "build"}) {
		t.Fatalf("tabs after a pane closed = %v", got)
	}
	if !gone.closed || s.tabs[s.active].panes[0] != kept {
		t.Fatalf("closed = %v, shown pane kept = %v", gone.closed, s.tabs[s.active].panes[0] == kept)
	}
}

func TestHerdrListsEveryWorkspace(t *testing.T) {
	a, tt, _, s := herdrFixtureApp(t, "~")
	a.syncHerdr("local")
	tt.Frame()
	for _, label := range []string{"app", "fix-login", "boat"} {
		if !hasButton(tt, label) {
			t.Fatalf("no sidebar row for workspace %q", label)
		}
	}

	click(t, tt, "boat")
	if s.workspace != "w9K" || len(s.tabs) != 2 {
		t.Fatalf("workspace %q, tabs %v", s.workspace, tabLabels(a, s))
	}

	// When the shown workspace goes away the session shows herdr's focused one.
	hp := a.herdr["local"]
	hp.snap.FocusedWorkspaceID = "w94"
	hp.snap.Workspaces = slices.DeleteFunc(hp.snap.Workspaces, func(w herdrWorkspace) bool { return w.ID == "w9K" })
	a.syncHerdr("local")
	if s.workspace != "w94" || len(s.tabs) != 1 || a.paneTitle(s.tabs[0].panes[0]) != "git" {
		t.Fatalf("workspace %q, tabs %v", s.workspace, tabLabels(a, s))
	}
}

func TestHerdrWorkspaceMenuCloses(t *testing.T) {
	a, tt, f, _ := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	tt.Frame()
	if err := tt.RightClick("boat"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "Close workspace")
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return len(f.called("workspace", "close")) == 1 })
}

func TestHerdrCreatesWorkspaceWhenThereIsNone(t *testing.T) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/new")
	a.herdr["local"].snap.Workspaces = nil
	creates := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, c := range f.calls {
			if c[0] == "workspace" && c[1] == "create" {
				n++
			}
		}
		return n
	}
	a.syncHerdr("local")
	a.syncHerdr("local")
	waitFor(t, tt, func() bool { return creates() > 0 })
	a.syncHerdr("local")
	tt.Frame()
	if n := creates(); n != 1 || !s.workspaceAsked {
		t.Fatalf("workspace create ran %d times", n)
	}
}

func TestHerdrEmptyPanelOffersTheFix(t *testing.T) {
	a, tt, f, _ := herdrFixtureApp(t, "~/src/app")
	hp := a.herdr["local"]
	hp.snap = nil

	hp.err = errHerdrMissing
	a.changed()
	tt.Frame()
	click(t, tt, "Open herdr settings")
	if !a.settingsOpen || a.settingsPage != pageHerdr {
		t.Fatal("the button did not open Settings → herdr")
	}
	a.settingsOpen = false
	a.changed()

	hp.err = &herdrError{Code: errServerNotRunning, Message: "no server"}
	a.changed()
	tt.Frame()
	click(t, tt, "Start herdr")
	waitFor(t, tt, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.started == 1
	})

	hp.err = errors.New("boom")
	a.changed()
	tt.Frame()
	click(t, tt, "Retry")
	select {
	case <-hp.poke:
	default:
		t.Fatal("Retry did not ask for a poll")
	}
}

func TestHerdrProjectShowsItsWorkspaceOrCreatesOne(t *testing.T) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	a.openProject(place{kind: placeLocal}, "~/src/boat")
	if s.workspace != "w9K" || s.pendingProject != "" || len(f.called("workspace", "create")) != 0 {
		t.Fatalf("workspace %q, pending %q", s.workspace, s.pendingProject)
	}

	a.openProject(place{kind: placeLocal}, "~/src/kite")
	waitFor(t, tt, func() bool { return len(f.called("workspace", "create")) == 1 })
	if got := f.called("workspace", "create")[0]; !slices.Contains(got, "/home/dev/src/kite") || !slices.Contains(got, "kite") {
		t.Fatalf("create args = %v", got)
	}
	waitFor(t, tt, func() bool { return s.pendingWorkspace == "w9" })
}

func TestHerdrTabShowsProgramElseFolder(t *testing.T) {
	a, tt, _, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	waitFor(t, tt, func() bool { return a.herdr["local"].programs["w6W:p6"] != "" })
	got := make([]string, 0, len(s.tabs))
	for _, tb := range s.tabs {
		label, _ := a.tabLabel(tb.panes[0])
		got = append(got, label)
	}
	// w6W:p5 has an agent; w6W:p6 runs lazygit.
	if !slices.Equal(got, []string{"Fix login", "lazygit"}) {
		t.Fatalf("labels = %v", got)
	}
	delete(a.herdr["local"].programs, "w6W:p6")
	if label, isPath := a.tabLabel(s.tabs[1].panes[0]); label != "~/src/ubiquity" || !isPath {
		t.Fatalf("idle label = %q, path %v", label, isPath)
	}
}

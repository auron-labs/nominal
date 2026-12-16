package main

import (
	"slices"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

// paneCorners are the top left corners of the shown terminals, by pane.
func paneCorners(t *testing.T, tt *ui.Tester, tb *tab) []ui.Point {
	t.Helper()
	waitFor(t, tt, func() bool { return !slices.ContainsFunc(tb.panes, func(p *pane) bool { return p.term == nil }) })
	corners := make([]ui.Point, len(tb.panes))
	// A click in each quadrant of the panel focuses the pane there.
	for _, at := range []ui.Point{{X: 500, Y: 200}, {X: 1100, Y: 200}, {X: 500, Y: 600}, {X: 1100, Y: 600}} {
		tt.ClickAt(at)
		tt.Frame()
		if corners[tb.focus] == (ui.Point{}) {
			corners[tb.focus] = at
		}
	}
	return corners
}

func TestSplitMenuFillsAGridAndClosingKeepsNeighbours(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.splitTab(false)
	tb := s.activeTab()
	left, right := tb.panes[0], tb.panes[1]
	tt.Frame()
	click(t, tt, "Split pane")
	tt.Frame()
	click(t, tt, "Split into grid")
	if len(tb.panes) != 4 || tb.panes[0] != left || tb.panes[2] != right {
		t.Fatalf("panes %v", tb.panes)
	}
	below := tb.panes[1]
	if tb.active() != below {
		t.Fatalf("focus %d", tb.focus)
	}
	want := []ui.Point{{X: 500, Y: 200}, {X: 500, Y: 600}, {X: 1100, Y: 200}, {X: 1100, Y: 600}}
	if got := paneCorners(t, tt, tb); !slices.Equal(got, want) {
		t.Fatalf("panes at %v", got)
	}

	// The pane below takes the whole left side, and the right stays.
	a.removePane(s, tb, left)
	tt.Frame()
	if got := paneCorners(t, tt, tb); !slices.Equal(got, []ui.Point{{X: 500, Y: 200}, {X: 1100, Y: 200}, {X: 1100, Y: 600}}) {
		t.Fatalf("panes at %v", got)
	}
	a.splitGrid()
	if len(tb.panes) != 4 || tb.panes[0] != below || tb.panes[2] != right {
		t.Fatalf("panes %v", tb.panes)
	}
	a.closeAll()
}

func TestGridsAreRestored(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.splitTab(true)
	a.splitGrid()
	tb := s.activeTab()
	for i, p := range tb.panes {
		p.localDir = []string{"/a", "/b", "/c", "/d"}[i]
	}
	a.removePane(s, tb, tb.panes[3])
	tb.split.Set(30)
	tb.cross.Set(70)
	saved := a.savedSessions()
	if err := a.saveSessionsNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	stored, err := a.store.sessions(t.Context())
	a.closeAll()
	if err != nil || !slices.Equal(stored[0].Tabs[0].Dirs, saved[0].Tabs[0].Dirs) || stored[0].Tabs[0].Lead != 2 || stored[0].Tabs[0].Cross != 70 {
		t.Fatalf("stored %+v from %+v, %v", stored, saved, err)
	}

	b, _ := newTestApp(t)
	b.restoreSessions(stored)
	tt.Frame()
	got := b.sessions[0].tabs[0]
	if len(got.panes) != 3 || got.lead != 2 || !got.vertical || got.split.Get() != 30 || got.cross.Get() != 70 {
		t.Fatalf("restored %+v", got)
	}
	b.closeAll()
}

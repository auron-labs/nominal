package main

import (
	"slices"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

// paletteApp has a local session with tabs "alpha" and a background remote-free
// session whose second tab is named "retry-worker".
func paletteApp(t *testing.T) (*app, *ui.Tester, *session, *session) {
	a, tt := newTestApp(t)
	local := place{kind: placeLocal}
	back := a.openSession(local, "", "~/src/billing")
	a.newTab(back)
	back.tabs[1].active().dir = "~/jobs/retry-worker"
	front := a.openSession(local, "", "~/src/api")
	tt.Frame()
	return a, tt, back, front
}

func TestPaletteSearchSwitchesToTab(t *testing.T) {
	a, tt, back, front := paletteApp(t)
	if a.selected != front {
		t.Fatal("setup")
	}
	a.openPalette()
	tt.Frame()
	tt.Type("retry")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.paletteOpen || a.selected != back || back.active != 1 {
		t.Fatalf("open %v, shown back %v, active tab %d", a.paletteOpen, a.selected == back, back.active)
	}
}

func hasKind(a *app, k paletteKind) bool {
	return slices.ContainsFunc(flatRows(a.paletteSections()), func(r paletteRow) bool { return r.item.kind == k })
}

func TestPaletteTabCyclesScope(t *testing.T) {
	a, tt, _, _ := paletteApp(t)
	a.openPalette()
	tt.Frame()
	tt.Type("retry")
	tt.Frame()
	if !hasKind(a, paletteTab) {
		t.Fatal("the tab row is missing in All")
	}
	tt.Key(0, ui.KeyTab) // Sessions
	tt.Frame()
	if a.command.scope != scopeSessions {
		t.Fatalf("scope %d", a.command.scope)
	}
	if hasKind(a, paletteTab) {
		t.Fatal("the Sessions scope shows a tab row")
	}
	tt.Key(ui.Shift, ui.KeyTab) // back to All
	tt.Frame()
	if a.command.scope != scopeAll {
		t.Fatalf("Shift+Tab left scope %d", a.command.scope)
	}
}

func TestPaletteEscapeClosesAndClears(t *testing.T) {
	a, tt, _, front := paletteApp(t)
	a.openPalette()
	tt.Frame()
	tt.Type("retry")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.paletteOpen || a.command.query != "" || a.selected != front {
		t.Fatalf("open %v, query %q", a.paletteOpen, a.command.query)
	}
}

func TestPaletteRecentStartsWithLastSwitched(t *testing.T) {
	a, tt, back, _ := paletteApp(t)
	a.selectSession(back)
	a.selectTab(back, 0)
	a.openPalette()
	tt.Frame()
	rows := flatRows(a.paletteSections())
	if len(rows) == 0 || rows[0].item.id != tabItemID(back.tabs[0]) {
		t.Fatalf("recent list has %d rows, first is not the last switched tab", len(rows))
	}
}

func TestPaletteArrowsMoveHighlight(t *testing.T) {
	a, tt, _, _ := paletteApp(t)
	a.openPalette()
	tt.Frame()
	first := flatRows(a.paletteSections())[1].item.id
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.paletteOpen || a.command.recent[0] != first {
		t.Fatalf("Down then Enter switched to %q, not %q", a.command.recent[0], first)
	}
}

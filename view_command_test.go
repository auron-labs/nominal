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

// openItem is the palette's item that opens kind at the place with key.
func openItem(t *testing.T, a *app, key, kind string) paletteItem {
	t.Helper()
	for _, it := range a.paletteItems() {
		if it.kind == paletteOpen && it.id == "open:"+key+":"+kind {
			return it
		}
	}
	t.Fatalf("no item opens %s at %s", kind, key)
	return paletteItem{}
}

func TestPaletteOpenStartsANewLocalSession(t *testing.T) {
	a, tt, back, front := paletteApp(t)
	sh := a.shellFor("")
	a.switchToItem(openItem(t, a, "local", sh.key()))
	tt.Frame()
	if len(a.sessions) != 3 || a.selected != a.sessions[2] || len(a.selected.tabs) != 1 || len(front.tabs) != 1 || len(back.tabs) != 2 {
		t.Fatalf("%d sessions, front tabs %d, back tabs %d", len(a.sessions), len(front.tabs), len(back.tabs))
	}
	// A shell's session is named after the folder it is in now.
	a.selected.tabs[0].panes[0].localDir = "/srv/api"
	a.selected.tabs[0].panes[0].term = nil
	if got := a.selected.title(); got != "api" {
		t.Fatalf("title %q", got)
	}
}

func TestPaletteOpenStartsSessionAtPlace(t *testing.T) {
	a, tt := newTestApp(t)
	r := remote{ID: 7, Name: "api-01", Host: "127.0.0.1", Port: 1, User: "deploy"}
	a.remotes = append(a.remotes, r)
	a.switchToItem(openItem(t, a, "remote:7", kindSSH))
	tt.Frame()
	if len(a.sessions) != 1 || a.selected.kind != kindSSH || a.selected.place.remote.ID != 7 || len(a.selected.tabs) != 1 {
		t.Fatalf("%d sessions, shown %+v", len(a.sessions), a.selected)
	}
}

func TestPaletteConnectionsScopeListsShellsAndRemotes(t *testing.T) {
	a, _ := newTestApp(t)
	a.remotes = append(a.remotes, remote{ID: 7, Name: "api-01", Host: "127.0.0.1", Port: 1, User: "deploy"})
	a.openPalette()
	a.command.scope = scopeConnections
	rows := flatRows(a.paletteSections())
	if len(rows) == 0 {
		t.Fatal("the Connections scope is empty")
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		if r.item.kind != paletteOpen {
			t.Fatalf("Connections lists a %d item: %s", r.item.kind, r.item.title)
		}
		ids[i] = r.item.id
	}
	for _, want := range []string{"open:local:" + a.shellFor("").key(), "open:remote:7:" + kindSSH} {
		if !slices.Contains(ids, want) {
			t.Fatalf("Connections does not list %q: %v", want, ids)
		}
	}
}

func TestEmptyPaletteListsPlacesToOpen(t *testing.T) {
	a, tt, _, _ := paletteApp(t)
	a.remotes = append(a.remotes, remote{ID: 7, Name: "api-01", Host: "127.0.0.1", Port: 1, User: "deploy"})
	a.openPalette()
	tt.Frame()
	sections := a.paletteSections()
	if len(sections) < 2 || sections[0].title != "Recent" {
		t.Fatalf("sections = %+v", sections)
	}
	if !slices.ContainsFunc(flatRows(sections), func(r paletteRow) bool { return r.item.id == "open:remote:7:"+kindSSH }) {
		t.Fatal("the empty palette does not offer the remote's SSH shell")
	}
}

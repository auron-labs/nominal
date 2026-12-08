package main

import (
	"testing"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/ui"
)

func TestShiftTap(t *testing.T) {
	type step struct {
		at           int // ms
		shift, other bool
		fires        bool
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"two taps fire", []step{{0, true, false, false}, {80, false, false, false}, {160, true, false, false}, {240, false, false, true}}},
		{"slow taps do not", []step{{0, true, false, false}, {80, false, false, false}, {600, true, false, false}, {680, false, false, false}}},
		{"a long press is not a tap", []step{{0, true, false, false}, {900, false, false, false}, {1000, true, false, false}, {1080, false, false, false}}},
		{"shift with a key does not count", []step{
			{0, true, false, false},
			{20, true, true, false},
			{60, true, false, false},
			{80, false, false, false},
			{120, true, false, false},
			{200, false, false, false},
		}},
		{"a key between the taps starts over", []step{
			{0, true, false, false},
			{80, false, false, false},
			{100, false, true, false},
			{120, false, false, false},
			{160, true, false, false},
			{240, false, false, false},
		}},
		{"another modifier does not count", []step{
			{0, true, false, false}, {80, false, false, false}, {160, true, true, false}, {240, false, false, false},
		}},
		{"a third tap starts over", []step{
			{0, true, false, false},
			{80, false, false, false},
			{160, true, false, false},
			{240, false, false, true},
			{300, true, false, false},
			{380, false, false, false},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s shiftTap
			start := time.Unix(1000, 0)
			for _, st := range tt.steps {
				got := s.update(start.Add(time.Duration(st.at)*time.Millisecond), st.shift, st.other)
				if got != st.fires {
					t.Fatalf("at %dms: fired = %v, want %v", st.at, got, st.fires)
				}
			}
		})
	}
}

func TestParseBinding(t *testing.T) {
	for _, s := range []string{"ctrl+shift+t", "super+t", "ctrl+tab", "ctrl+comma", "alt+f12"} {
		b, ok := parseBinding(s)
		if !ok || b.String() != s {
			t.Errorf("parseBinding(%q) = %q, %v; want it back", s, b.String(), ok)
		}
	}
	if b, ok := parseBinding("cmd+t"); !ok || b != (binding{ui.Super, ui.KeyT}) {
		t.Errorf("cmd+t = %v, %v", b, ok)
	}
	for _, s := range []string{"", "t", "shift+t", "ctrl+", "ctrl+nope", "hyper+t"} {
		if _, ok := parseBinding(s); ok {
			t.Errorf("parseBinding(%q) is valid", s)
		}
	}
}

func TestRecordShortcut(t *testing.T) {
	a, tt := newTestApp(t)
	a.sidebarHidden = true
	a.openSettings(pageKeyboard)
	tt.Frame()

	clickButton(t, tt, "New session")
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyK)
	tt.Frame()
	if got := a.prefs.Get().Shortcuts["newSession"]; got != "ctrl+shift+k" {
		t.Fatalf("recorded %q, want ctrl+shift+k", got)
	}

	// A key another action uses is refused and the recording goes on.
	clickButton(t, tt, "New session")
	tt.Key(defaultBinding(actCloseTab).mods, defaultBinding(actCloseTab).key)
	tt.Frame()
	if a.recording != actNewSession || a.recordError == "" || a.prefs.Get().Shortcuts["newSession"] != "ctrl+shift+k" {
		t.Fatalf("a taken key was accepted: recording %q, error %q", a.recording, a.recordError)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.recording != "" {
		t.Fatal("Escape did not stop recording")
	}

	a.settingsOpen = false
	tt.Key(defaultBinding(actNewSession).mods, defaultBinding(actNewSession).key)
	tt.Frame()
	if a.newSession.open {
		t.Fatal("the old key still opens New session")
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyK)
	tt.Frame()
	if !a.newSession.open {
		t.Fatal("the new key does not open New session")
	}
}

func TestDoubleShiftOpensPalette(t *testing.T) {
	a, tt := newTestApp(t)
	for range 2 {
		tt.HoldModifiers(ui.Shift)
		tt.Advance(80 * time.Millisecond)
		tt.HoldModifiers(0)
		tt.Advance(80 * time.Millisecond)
	}
	if !a.paletteOpen {
		t.Fatal("two Shift taps did not open the palette")
	}
}

// clickButton clicks the button named label, which a row's title of the same
// name is not.
func clickButton(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	b, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no %q button", label)
	}
	tt.ClickAt(ui.Point{X: b.Bounds.X + b.Bounds.W/2, Y: b.Bounds.Y + b.Bounds.H/2})
	tt.Advance(300 * time.Millisecond)
}

// A menu accelerator takes its key before the view does.
func TestMenuLeavesCloseTabKey(t *testing.T) {
	var check func([]*mygo.MenuItem)
	check = func(items []*mygo.MenuItem) {
		for _, it := range items {
			if it.Accelerator == "CmdOrCtrl+W" {
				t.Errorf("menu item %q takes Cmd+W", it.Label)
			}
			check(it.Submenu)
		}
	}
	check((&app{}).menu().Items())
}

func TestCloseTabShortcutClosesTheFocusedPaneOfASplit(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.toggleSplit()
	tab := s.tabs[0]
	first, second := tab.panes[0], tab.panes[1]
	tab.focus = 0
	tt.Frame()
	var closeTab func(*app)
	for _, sa := range shortcutActions {
		if sa.id == actCloseTab {
			closeTab = sa.run
		}
	}
	closeTab(a)
	if len(s.tabs) != 1 || len(tab.panes) != 1 || tab.panes[0] != second || !first.closed {
		t.Fatalf("tabs %d, panes %d, kept the second %v, closed the first %v", len(s.tabs), len(tab.panes), tab.panes[0] == second, first.closed)
	}
	closeTab(a)
	if len(a.sessions) != 0 {
		t.Fatal("closing the last pane kept its tab")
	}
}

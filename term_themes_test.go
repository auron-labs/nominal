package main

import (
	"mygo-terminal/locales"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/ui"
)

const darkRow = "Dark colours"

// openThemePicker opens Settings > Appearance and the dark colours' list, with
// the themes loaded.
func openThemePicker(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "Settings")
	click(t, tt, "Appearance")
	if info, ok := tt.AccessByRole(ui.RoleButton, "Appearance"); !ok || !info.Selected {
		t.Fatal("the shown page is not selected in the settings' list")
	}
	waitFor(t, tt, func() bool { return a.themeNames != nil })
	for _, info := range tt.AccessAll() {
		if info.Name == darkRow && info.Focusable {
			tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
			tt.Advance(300 * time.Millisecond)
			return
		}
	}
	t.Fatal("no dark colours picker")
}

// sampleShows reports whether the pixel at (x, y) is the background of th.
func sampleShows(tt *ui.Tester, x, y float32, th *terminal.Theme) bool {
	got := tt.Image().RGBAAt(int(x), int(y))
	return got.R == th.Background.R && got.G == th.Background.G && got.B == th.Background.B
}

// previewShows reports whether the sample terminal under the font settings
// shows th.
func previewShows(t *testing.T, tt *ui.Tester, th *terminal.Theme) bool {
	t.Helper()
	info, ok := tt.AccessNamed(locales.TerminalPreview())
	if !ok {
		t.Fatal("no terminal preview")
	}
	return sampleShows(tt, info.Bounds.X+8, info.Bounds.Y+8, th)
}

func ghostty(t *testing.T, name string) *terminal.Theme {
	t.Helper()
	th, err := terminal.GhosttyTheme(name)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func TestPickingTerminalThemeAppliesAndPersists(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSession(place{kind: placeLocal}, "", "~/src/api")
	tt.Frame()
	openThemePicker(t, a, tt)
	fill(t, tt, locales.FilterThemes(), "dracula")
	click(t, tt, "Dracula")

	dracula := ghostty(t, "Dracula")
	if got := a.prefs.Get().TerminalThemeDark; got != "Dracula" {
		t.Fatalf("saved theme = %q", got)
	}
	waitFor(t, tt, func() bool { return previewShows(t, tt, dracula) })

	click(t, tt, "api")
	waitFor(t, tt, func() bool {
		term, ok := tt.AccessNamed("Terminal")
		// The frame around the grid takes the theme's background too.
		return ok && sampleShows(tt, term.Bounds.X-6, term.Bounds.Y+term.Bounds.H/2, dracula)
	})
}

func TestPreviewedThemeIsRestoredByEscape(t *testing.T) {
	a, tt := newTestApp(t)
	openThemePicker(t, a, tt)
	_, kept := a.termThemes()
	fill(t, tt, locales.FilterThemes(), "dracula")
	dracula := ghostty(t, "Dracula")
	waitFor(t, tt, func() bool { return previewShows(t, tt, dracula) })
	if got := a.prefs.Get().TerminalThemeDark; got != nominalTheme {
		t.Fatalf("previewing saved %q", got)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if got := a.prefs.Get().TerminalThemeDark; got != nominalTheme {
		t.Fatalf("Escape saved %q", got)
	}
	if _, dark := a.termThemes(); dark != kept {
		t.Fatal("Escape kept the previewed theme")
	}
	if previewShows(t, tt, dracula) {
		t.Fatal("the preview still shows the previewed theme")
	}
}

func TestStarringAThemeFavouritesItWithoutApplying(t *testing.T) {
	a, tt := newTestApp(t)
	openThemePicker(t, a, tt)
	fill(t, tt, locales.FilterThemes(), "dracula")
	click(t, tt, locales.FavouriteTheme("Dracula"))

	prefs := a.prefs.Get()
	if !slices.Equal(prefs.FavouriteThemes, []string{"Dracula"}) {
		t.Fatalf("favourites = %v", prefs.FavouriteThemes)
	}
	if prefs.TerminalThemeDark != nominalTheme {
		t.Fatalf("starring chose %q", prefs.TerminalThemeDark)
	}
	if _, ok := tt.AccessNamed(locales.UnfavouriteTheme("Dracula")); !ok || !tt.HasText(locales.FavouriteThemes()) {
		t.Fatal("Dracula is not listed under favourites")
	}
	if !tt.HasText(locales.FilterThemes()) {
		t.Fatal("starring closed the list")
	}
}

func TestFilteringThemesCountsMatches(t *testing.T) {
	a, tt := newTestApp(t)
	openThemePicker(t, a, tt)
	total := len(a.themeNames)
	if !tt.HasText(locales.ThemeCount(total, total)) {
		t.Fatalf("no count of all %d themes", total)
	}
	matches := 0
	for _, name := range a.themeNames {
		if strings.Contains(strings.ToLower(name), "dracula") {
			matches++
		}
	}
	fill(t, tt, locales.FilterThemes(), "dracula")
	if matches == 0 || matches == total || !tt.HasText(locales.ThemeCount(matches, total)) {
		t.Fatalf("count of %d matches of %d not shown", matches, total)
	}
}

func TestFilterThemesLeadsWithFavourites(t *testing.T) {
	names := []string{"Alpha", "Beta", "Gamma", "Beta Light"}
	favs, rest := filterThemes(names, []string{"Gamma", "Gone"}, "")
	if !slices.Equal(favs, []string{"Gamma"}) || !slices.Equal(rest, []string{"Alpha", "Beta", "Beta Light"}) {
		t.Fatalf("favs %v, rest %v", favs, rest)
	}
	favs, rest = filterThemes(names, []string{"Beta Light"}, " BETA ")
	if !slices.Equal(favs, []string{"Beta Light"}) || !slices.Equal(rest, []string{"Beta"}) {
		t.Fatalf("filtered: favs %v, rest %v", favs, rest)
	}
}

func TestMissingThemeFallsBackToTheAppsColours(t *testing.T) {
	a, tt := newTestApp(t)
	a.prefs.Update(func(p *preferences) { p.TerminalThemeDark = "No such theme" })
	tt.Frame()
	waitFor(t, tt, func() bool { _, loading := a.themes["No such theme"]; return loading })
	tt.Frame()
	if _, dark := a.termThemes(); dark != nominalFor(&darkPalette) {
		t.Fatal("a theme that cannot load did not fall back to the app's colours")
	}
}

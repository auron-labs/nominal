package main

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/plugins/terminal"
)

// nominalTheme is the choice that keeps the app's own colours.
const nominalTheme = ""

var nominalThemes = [2]*terminal.Theme{lightPalette.termTheme(), darkPalette.termTheme()}

// nominalFor is the app's own terminal colours for p's appearance. It is the
// same value each call, so a terminal is only given new colours when the
// choice changes.
func nominalFor(p *palette) *terminal.Theme {
	if p.dark {
		return nominalThemes[1]
	}
	return nominalThemes[0]
}

// themePreview is a theme shown in the terminals while the picker's highlight
// is on it, before it is kept.
type themePreview struct {
	on   bool
	dark bool
	name string
}

// loadThemeNames lists the Ghostty themes, which reads the user's theme
// folders, off the main thread.
func (a *app) loadThemeNames() {
	if a.themeNames != nil || a.themeNamesLoading {
		return
	}
	a.themeNamesLoading = true
	_, finish := a.track(context.Background(), "list themes")
	go func() {
		names := terminal.GhosttyThemes()
		a.update(func() {
			a.themeNames, a.themeNamesLoading = names, false
			finish(nil)
		})
	}()
}

// requestTheme loads a Ghostty theme once, off the main thread. A theme that
// cannot be loaded stays nil in a.themes, and the app's own colours stand in.
func (a *app) requestTheme(name string) {
	if _, ok := a.themes[name]; ok {
		return
	}
	a.themes[name] = nil
	go func() {
		th, err := terminal.GhosttyTheme(name)
		if err != nil {
			log.Printf("terminal theme %q: %v; using the app's colours", name, err)
			return
		}
		a.update(func() { a.themes[name] = th })
	}()
}

// themeFor is the colours of the choice name for p's appearance.
func (a *app) themeFor(name string, p *palette) *terminal.Theme {
	if name != nominalTheme {
		a.requestTheme(name)
		if th := a.themes[name]; th != nil {
			return th
		}
	}
	return nominalFor(p)
}

// termThemes are the colours terminals use in a light and in a dark app: the
// previewed theme, else the kept one.
func (a *app) termThemes() (light, dark *terminal.Theme) {
	prefs := a.prefs.Get()
	lightName, darkName := prefs.TerminalThemeLight, prefs.TerminalThemeDark
	if pv := a.themePreview; pv.on && pv.dark {
		darkName = pv.name
	} else if pv.on {
		lightName = pv.name
	}
	return a.themeFor(lightName, &lightPalette), a.themeFor(darkName, &darkPalette)
}

// shownTheme is the colours of the terminals in p's appearance.
func (a *app) shownTheme(p *palette) *terminal.Theme {
	if p.dark {
		return a.appliedDark
	}
	return a.appliedLight
}

// applyTerminalTheme gives the running terminals the colours when they changed.
func (a *app) applyTerminalTheme() {
	light, dark := a.termThemes()
	if light == a.appliedLight && dark == a.appliedDark {
		return
	}
	a.appliedLight, a.appliedDark = light, dark
	for _, s := range a.sessions {
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.term != nil {
					p.term.SetTheme(light, dark)
				}
			}
		}
	}
	if a.preview != nil {
		a.preview.term.SetTheme(previewThemes(light, dark))
	}
}

// previewThemes lifts the sample terminal off the settings panel: the app's own
// colours get the window's background, as the sample has always had.
func previewThemes(light, dark *terminal.Theme) (*terminal.Theme, *terminal.Theme) {
	lift := func(th *terminal.Theme, p *palette) *terminal.Theme {
		if th != nominalFor(p) {
			return th
		}
		raised := *th
		raised.Background = p.chrome
		return &raised
	}
	return lift(light, &lightPalette), lift(dark, &darkPalette)
}

// setThemePreview shows name in the terminals of a dark or light app, or
// restores the kept theme when clear.
func (a *app) setThemePreview(dark bool, name string, on bool) {
	next := themePreview{on: on, dark: dark, name: name}
	if !on && (!a.themePreview.on || a.themePreview.dark != dark) {
		return // another picker's preview stands
	}
	if next == a.themePreview {
		return
	}
	a.themePreview = next
	a.applyTerminalTheme()
}

// toggleFavouriteTheme adds name to the favourites, or removes it.
func (a *app) toggleFavouriteTheme(name string) {
	a.prefs.Update(func(p *preferences) {
		if i := slices.Index(p.FavouriteThemes, name); i >= 0 {
			p.FavouriteThemes = slices.Delete(slices.Clone(p.FavouriteThemes), i, i+1)
			return
		}
		p.FavouriteThemes = append(slices.Clone(p.FavouriteThemes), name)
	})
}

// filterThemes splits the themes matching query into the favourites and the
// rest, each in the list's order. A favourite that no longer exists is left out.
func filterThemes(names, favourites []string, query string) (favs, rest []string) {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, name := range names {
		if !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		if slices.Contains(favourites, name) {
			favs = append(favs, name)
		} else {
			rest = append(rest, name)
		}
	}
	return favs, rest
}

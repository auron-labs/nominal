package main

import (
	"mygo-terminal/locales"
	"slices"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

const (
	themeMenuWidth  = 300
	themeMenuHeight = 360
)

// themeLabel is how a theme is named in the picker.
func themeLabel(name string) string {
	if name == nominalTheme {
		return appName
	}
	return name
}

// themePicker is the drop-down of terminal themes for a dark or a light app.
// The theme a row takes the focus on shows in the terminals until one is
// chosen; Escape restores the kept one.
func (a *app) themePicker(p *palette, dark bool, label, current string, query *ui.Signal[string]) {
	choice := ui.NewSignal(current)
	sel := components.Select(choice)
	sel.Trigger.Key(label).Style(s.Width(settingsControl)).Label(label).Children(func() {
		ui.Text(func() string { return themeLabel(choice.Get()) }).Style(s.SingleLine(true))
	})
	sel.Trigger.OnChange(a.act(func() {
		a.setThemePreview(dark, "", false)
		a.prefs.Update(func(p *preferences) {
			if dark {
				p.TerminalThemeDark = choice.Peek()
			} else {
				p.TerminalThemeLight = choice.Peek()
			}
		})
	}))
	ui.Watch(func() bool { return sel.Open() }, func(open, _ bool) {
		if open {
			return
		}
		query.Set("")
		a.setThemePreview(dark, "", false)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(s.MaxHeight(themeMenuHeight), s.Width(themeMenuWidth))
		search := sel.SearchField(query)
		search.Label(locales.FilterThemes()).Placeholder(locales.FilterThemes())
		search.OnChange(a.act(func() {
			favs, rest := filterThemes(a.themeNames, a.prefs.Get().FavouriteThemes, query.Peek())
			first := ""
			if len(favs) > 0 {
				first = favs[0]
			} else if len(rest) > 0 {
				first = rest[0]
			}
			a.setThemePreview(dark, first, first != "")
		}))
		a.dynamic(func() {
			favs, rest := filterThemes(a.themeNames, a.prefs.Get().FavouriteThemes, query.Get())
			components.Text(locales.ThemeCount(len(favs)+len(rest), len(a.themeNames))).Style(s.TextColor(p.textMuted), s.SingleLine(true))
			ui.ScrollView().TrackScroll(a.scrollFor("themes:" + label)).Style(s.Shrink(1)).Children(func() {
				row := func(name string) {
					item := a.themeItem(p, sel, name)
					item.OnFocus(func(on bool) {
						if on {
							a.setThemePreview(dark, name, true)
						}
					})
				}
				if query.Peek() == "" {
					row(nominalTheme)
				}
				a.themeGroup(p, locales.FavouriteThemes(), favs, row)
				a.themeGroup(p, locales.AllThemes(), rest, row)
				if len(favs)+len(rest) == 0 && query.Peek() != "" {
					components.Text(locales.PaletteNoResults()).Style(s.TextColor(p.textMuted), s.Padding(8))
				}
			})
		})
	})
}

// themeGroup is a titled run of theme rows; nothing when it is empty.
func (a *app) themeGroup(p *palette, title string, names []string, row func(string)) {
	if len(names) == 0 {
		return
	}
	components.Text(title).Key("group:"+title).Style(s.TextColor(p.textSubtle), s.Padding(8, 8, 4))
	for _, name := range names {
		row(name)
	}
}

// themeItem is a theme's row. Its star toggles the favourite without choosing
// the theme.
func (a *app) themeItem(p *palette, sel *components.SelectParts[string], name string) ui.Element {
	item := sel.Item(name)
	item.Key("theme:" + name)
	item.Label(themeLabel(name)).Children(func() {
		components.Text(themeLabel(name)).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if name == nominalTheme {
			return
		}
		favourite := slices.Contains(a.prefs.Get().FavouriteThemes, name)
		label, color := locales.FavouriteTheme(name), p.iconFaint
		if favourite {
			label, color = locales.UnfavouriteTheme(name), p.connecting
		}
		star := ui.ButtonBase().Key("star:"+name).Style(s.Width(24), s.Height(24), s.Radius(radiusXs), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Hover(s.Background(p.hover))).Label(label).AccessSelected(favourite)
		star.OnClick(a.act(func() {
			a.toggleFavouriteTheme(name)
		}))
		star.Children(func() {
			ui.Icon(lucide.Star()).Style(s.Width(14), s.Height(14), s.TextColor(color))
		})
	})
	return item
}

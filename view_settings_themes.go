package main

import (
	"mygo-terminal/locales"
	"slices"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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

// themePicker is the drop-down of terminal themes for a dark or a light app. The
// theme the highlight is on, by arrow keys or pointer, shows in the terminals
// until Enter or a click keeps it; Escape restores the kept one.
func (a *app) themePicker(c *ui.Context, p *palette, dark bool, label, current string, query *string) {
	choice := current
	sel := components.Select(c.Key(label), &choice)
	sel.Trigger.Width(settingsControl).Label(label).Children(func() { components.Text(c, themeLabel(current)).SingleLine() })
	highlighted, found := "", false
	sel.Popup(func(panel ui.Element) {
		panel.MaxHeight(themeMenuHeight).Width(themeMenuWidth)
		sel.SearchField(query).Label(locales.FilterThemes()).Placeholder(locales.FilterThemes())
		favs, rest := filterThemes(a.themeNames, a.prefs.Get().FavouriteThemes, *query)
		components.Text(c, locales.ThemeCount(len(favs)+len(rest), len(a.themeNames))).TextColor(p.textMuted).SingleLine()
		ui.Scroll(c).Shrink(1).Children(func() {
			row := func(name string) {
				if item := a.themeItem(c, p, sel, name); item.Highlighted() {
					highlighted, found = name, true
				}
			}
			if *query == "" {
				row(nominalTheme)
			}
			a.themeGroup(c, p, locales.FavouriteThemes(), favs, row)
			a.themeGroup(c, p, locales.AllThemes(), rest, row)
			if len(favs)+len(rest) == 0 && *query != "" {
				components.Text(c, locales.PaletteNoResults()).TextColor(p.textMuted).Padding(8)
			}
		})
	})
	switch {
	case choice != current:
		a.setThemePreview(dark, "", false)
		a.prefs.Update(func(p *preferences) {
			if dark {
				p.TerminalThemeDark = choice
			} else {
				p.TerminalThemeLight = choice
			}
		})
	case sel.Open() && found:
		a.setThemePreview(dark, highlighted, true)
	case !sel.Open():
		*query = ""
		a.setThemePreview(dark, "", false)
	}
}

// themeGroup is a titled run of theme rows; nothing when it is empty.
func (a *app) themeGroup(c *ui.Context, p *palette, title string, names []string, row func(string)) {
	if len(names) == 0 {
		return
	}
	components.Text(c.Key("group:"+title), title).TextColor(p.textSubtle).Padding(8, 8, 4)
	for _, name := range names {
		row(name)
	}
}

// themeItem is a theme's row. Its star toggles the favourite without choosing
// the theme.
func (a *app) themeItem(c *ui.Context, p *palette, sel *components.SelectParts[string], name string) ui.Element {
	c.Key("theme:" + name)
	item := sel.Item(name)
	item.Label(themeLabel(name)).Children(func() {
		components.Text(c, themeLabel(name)).SingleLine().Grow(1).MinWidth(0)
		if name == nominalTheme {
			return
		}
		favourite := slices.Contains(a.prefs.Get().FavouriteThemes, name)
		label, color := locales.FavouriteTheme(name), p.iconFaint
		if favourite {
			label, color = locales.UnfavouriteTheme(name), p.connecting
		}
		star := ui.ButtonBase(c.Key("star:"+name)).Size(24, 24).Radius(radiusXs).Center().Shrink(0).Label(label).AccessSelected(favourite)
		if star.Hovered() {
			star.Background(p.hover)
		}
		if star.Clicked() {
			a.toggleFavouriteTheme(name)
		}
		star.Children(func() { ui.Icon(c, lucide.Star()).Size(14, 14).TextColor(color) })
	})
	return item
}

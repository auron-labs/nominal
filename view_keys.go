package main

import (
	"mygo-terminal/locales"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// keyRow is a keybinding in the list of keybindings.
type keyRow struct {
	title string
	caps  []string
}

type keyGroup struct {
	title string
	rows  []keyRow
}

// keysButton is the status bar's button that lists the keybindings.
func (a *app) keysButton(c *ui.Context, p *palette) {
	b := ui.ButtonBase(c.Key("keys")).Height(20).Padding(0, 4).Radius(radiusXs).Center().Label(locales.KeyboardShortcuts())
	color := p.textMuted
	if b.Hovered() {
		b.Background(p.hover)
		color = p.text
	}
	b.Children(func() { ui.Icon(c, lucide.Keyboard()).Size(14, 14).TextColor(color) })
	if b.Clicked() {
		a.keysOpen, a.keysFilter = true, ""
	}
}

// keyGroups are the app's keybindings and, while herdr runs, herdr's.
func (a *app) keyGroups() []keyGroup {
	own := make([]keyRow, 0, 1+len(shortcutActions))
	own = append(own, keyRow{locales.CommandPalette(), []string{"⇧", "⇧"}})
	for _, s := range shortcutActions {
		own = append(own, keyRow{s.title(), a.binding(s.id).caps()})
	}
	if len(a.herdr) == 0 {
		return []keyGroup{{appName, own}}
	}
	m := a.keymap()
	var herdr []keyRow
	for _, b := range m.listed {
		title := strings.ReplaceAll(b.action, "_", " ")
		herdr = append(herdr, keyRow{strings.ToUpper(title[:1]) + title[1:], herdrCaps(b.keys, m.prefixLabel)})
	}
	return []keyGroup{{appName, own}, {kindHerdr, herdr}}
}

// keysSheet lists every keybinding with a filter.
func (a *app) keysSheet(c *ui.Context, p *palette) {
	sheet(c, p, &a.keysOpen, 520, locales.KeyboardShortcuts(), func() {
		sheetHeader(c, p, locales.KeyboardShortcuts(), "")
		ui.Column(c.Key("filter")).Children(func() {
			components.TextBox(c, &a.keysFilter, components.TextBoxOptions{}).Height(32).Background(p.raised).PaddingLeft(34).
				Placeholder(locales.FilterShortcuts()).Label(locales.FilterShortcuts()).AutoFocus()
			ui.Icon(c, lucide.Search()).Size(14, 14).TextColor(p.textMuted).Absolute().Left(12).Top(9).IgnoreInput(true)
		})
		query := strings.ToLower(strings.TrimSpace(a.keysFilter))
		ui.Scroll(c).Height(380).Shrink(0).Scrollbars(false).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				shown := 0
				for _, g := range a.keyGroups() {
					var rows []func()
					for i, r := range g.rows {
						if !strings.Contains(strings.ToLower(r.title+" "+strings.Join(r.caps, " ")), query) {
							continue
						}
						rows = append(rows, func() {
							shortcutRow(c, p, g.title+":"+strconv.Itoa(i), r.title, "", p.textMuted, func() {
								ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
									for _, label := range r.caps {
										keyCap(c, p, label)
									}
								})
							})
						})
					}
					if len(rows) == 0 {
						continue
					}
					shown += len(rows)
					ui.Column(c.Key("group:" + g.title)).Gap(6).Children(func() {
						ui.Text(c, g.title).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textSubtle).SingleLine()
						settingsCard(c, p, rows...)
					})
				}
				if shown == 0 {
					ui.Text(c, locales.PaletteNoResults()).FontSize(textSize(c, 13)).TextColor(p.textMuted).Padding(16, 12)
				}
			})
		})
	})
}

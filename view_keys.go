package main

import (
	"mygo-terminal/locales"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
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
func (a *app) keysButton(p *palette) {
	b := ui.ButtonBase().Key("keys").Style(style.Height(20), style.Padding(0, 4), style.Radius(radiusXs), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.hover))).Label(locales.KeyboardShortcuts())
	b.Children(func() {
		ui.Icon(lucide.Keyboard()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted))
	})
	b.OnClick(a.act(func() {
		a.keysOpen, a.keysFilter = true, ""
	}))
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
func (a *app) keysSheet(p *palette) {
	a.sheet(p, &a.keysOpen, 520, locales.KeyboardShortcuts, func() {
		sheetHeader(p, locales.KeyboardShortcuts(), "")
		filter := mirror(a, &a.keysFilter)
		ui.Column().Key("filter").Children(func() {
			in := components.TextBox(filter, components.TextBoxOptions{})
			in.Placeholder(locales.FilterShortcuts()).Label(locales.FilterShortcuts()).AutoFocus()
			in.Style(style.Height(32), style.Background(p.raised), style.Padding(0, 0, 0, 34))
			ui.Icon(lucide.Search()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.Position(style.Absolute), style.Left(12), style.Top(9)).IgnoreInput(true)
		})
		ui.ScrollView().Key("keys-rows").TrackScroll(a.scrollFor("keys-rows")).Style(style.Height(380), style.NoShrink(true)).Scrollbars(false).Children(func() {
			a.dynamic(func() {
				query := strings.ToLower(strings.TrimSpace(filter.Get()))
				ui.Column().Style(style.Gap(12)).Children(func() {
					shown := 0
					for _, g := range a.keyGroups() {
						var rows []func()
						for i, r := range g.rows {
							if !strings.Contains(strings.ToLower(r.title+" "+strings.Join(r.caps, " ")), query) {
								continue
							}
							rows = append(rows, func() {
								shortcutRow(p, g.title+":"+strconv.Itoa(i), r.title, "", p.textMuted, func() {
									ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
										for _, label := range r.caps {
											keyCap(p, label)
										}
									})
								})
							})
						}
						if len(rows) == 0 {
							continue
						}
						shown += len(rows)
						ui.Column().Key("group:" + g.title).Style(style.Gap(6)).Children(func() {
							ui.Text(g.title).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textSubtle), style.SingleLine(true))
							settingsCard(p, rows...)
						})
					}
					if shown == 0 {
						ui.Text(locales.PaletteNoResults()).Style(style.FontSize(textSize(13)), style.TextColor(p.textMuted), style.Padding(16, 12))
					}
				})
			})
		})
	})
}

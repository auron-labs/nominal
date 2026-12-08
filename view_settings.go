package main

import (
	"mygo-terminal/locales"
	"strconv"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

type settingsPage int

const (
	pageGeneral settingsPage = iota
	pageAppearance
	pageConnections
	pageHerdr
	pageKeyboard
	pageAbout
)

const (
	settingsNavWidth = 200
	// settingsPageWidth keeps rows readable on a wide window.
	settingsPageWidth = 760
	settingsControl   = 240
)

var settingsNav = []struct {
	page  settingsPage
	icon  func() *ui.SVG
	label func() string
}{
	{pageGeneral, lucide.SlidersHorizontal, locales.SettingsGeneral},
	{pageAppearance, lucide.Palette, locales.Appearance},
	{pageConnections, lucide.Plug, locales.SettingsConnections},
	{pageHerdr, lucide.Bot, locales.SettingsHerdr},
	{pageKeyboard, lucide.Keyboard, locales.SettingsKeyboard},
	{pageAbout, lucide.Info, locales.SettingsAbout},
}

// openSettings shows the settings on page in place of the terminal.
func (a *app) openSettings(page settingsPage) {
	a.endFind()
	a.settingsOpen = true
	a.showSettingsPage(page)
	a.loadFonts()
	a.loadThemeNames()
	a.changed()
}

// settings is the panel of the settings: the pages' list and the shown page.
func (a *app) settings(p *palette) {
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Margin(0, panelInset, panelInset, 0), style.Radius(radiusMd), style.Background(p.panel), style.Overflow(style.Clip), style.Align(style.Stretch)).Children(func() {
		a.settingsNavigation(p)
		keyed(a, func() settingsPage { return a.settingsPage }, func(page settingsPage) {
			ui.ScrollView().Key(int(page)).TrackScroll(a.scrollFor("settings:"+strconv.Itoa(int(page)))).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.Column().Style(style.MaxWidth(settingsPageWidth), style.Padding(20, 24), style.Gap(24)).Children(func() {
					switch page {
					case pageGeneral:
						a.generalPage(p)
					case pageAppearance:
						a.appearancePage(p)
					case pageConnections:
						a.connectionsPage(p)
					case pageKeyboard:
						a.keyboardPage(p)
					case pageHerdr:
						a.herdrPage(p)
					case pageAbout:
						a.aboutPage(p)
					}
				})
			})
		})
	})
}

func (a *app) settingsNavigation(p *palette) {
	ui.Column().Style(style.Width(settingsNavWidth), style.NoShrink(true), style.Padding(12), style.Gap(2), style.BorderColor(p.border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
		keyed(a, func() settingsPage { return a.settingsPage }, func(page settingsPage) {
			for _, item := range settingsNav {
				selected := item.page == page
				row := ui.ButtonBase().Key(int(item.page)).Style(style.Height(32), style.NoShrink(true), style.Padding(0, 8), style.Gap(8), style.Justify(style.Start), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(item.label()).AccessSelected(selected)
				iconColor, weight := p.textMuted, 400
				if selected {
					row.Style(style.Background(p.raised))
					iconColor, weight = p.text, 600
				}
				row.OnClick(a.act(func() {
					a.showSettingsPage(item.page)
				}))
				row.Children(func() {
					ui.Icon(item.icon()).Style(style.Width(14), style.Height(14), style.TextColor(iconColor), style.NoShrink(true))
					ui.Text(item.label()).Style(style.FontSize(textSize(13)), style.FontWeight(style.Weight(weight)), style.TextColor(iconColor), style.SingleLine(true))
				})
			}
		})
	})
}

// settingsSection is a page's titled group: the title, an optional caption and
// action button at its end, then the group's card.
func settingsSection(p *palette, title, caption string, action, card func()) {
	ui.Column().Key(title).Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text)).Role(ui.RoleHeading)
				if caption != "" {
					ui.Text(caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				}
			})
			if action != nil {
				action()
			}
		})
		card()
	})
}

// settingsCard is a bordered group of rows divided by hairlines.
func settingsCard(p *palette, rows ...func()) {
	ui.Column().Style(style.Radius(radiusSm), style.BorderWidth(1), style.BorderColor(p.border), style.Overflow(style.Clip)).Children(func() {
		for i, row := range rows {
			if i > 0 {
				ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(p.border))
			}
			row()
		}
	})
}

// settingsRow is a card's row: the title and caption, and the control at its
// end.
func settingsRow(p *palette, key, title, caption string, control func()) {
	ui.Row().Key(key).Style(style.Padding(12), style.Gap(16), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(textSize(13)), style.TextColor(p.text))
			if caption != "" {
				ui.Text(caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
			}
		})
		control()
	})
}

// switchRow is a row with a switch for a boolean preference.
func (a *app) switchRow(p *palette, key, title, caption string, value bool, set func(*preferences, bool)) func() {
	return func() {
		settingsRow(p, key, title, caption, func() {
			on := ui.NewSignal(value)
			ui.Watch(on.Get, func(v, _ bool) {
				if v != value {
					a.prefs.Update(func(p *preferences) { set(p, v) })
					a.changed()
				}
			})
			settingsSwitch(p, on, title)
		})
	}
}

// choiceRow is a row with a menu of options for a string preference.
func (a *app) choiceRow(p *palette, key, title, caption string, value string, options []components.NativeSelectOption[string], set func(*preferences, string)) func() {
	return func() {
		settingsRow(p, key, title, caption, func() {
			choice := value
			if !hasOption(options, choice) && len(options) > 0 {
				choice = options[0].Value
			}
			sig := ui.NewSignal(choice)
			ui.Watch(sig.Get, func(v, _ string) {
				if v != choice {
					a.prefs.Update(func(p *preferences) { set(p, v) })
					a.changed()
				}
			})
			sel := components.NativeSelect(sig, options)
			sel.Trigger.Key("select").Style(style.Width(settingsControl)).Label(title)
		})
	}
}

func hasOption(options []components.NativeSelectOption[string], value string) bool {
	for _, o := range options {
		if o.Value == value {
			return true
		}
	}
	return false
}

// segmentedTrack is a segmented control of labels in the settings' look, which
// the sidebar's filter shares.
func segmentedTrack(p *palette, key string, value *ui.Signal[int], labels []string, accessLabel string, background style.Color, height float32, fontSize float32) ui.Element {
	return segmentedTrackWith(p, key, value, labels, accessLabel, background, height, fontSize, nil)
}

// segmentedTrackWith is segmentedTrack where disabled says which segments
// can't be chosen; nil leaves all choosable.
func segmentedTrackWith(p *palette, key string, value *ui.Signal[int], labels []string, accessLabel string, background style.Color, height float32, fontSize float32, disabled func(i int) bool) ui.Element {
	seg := ui.SegmentedBase(value)
	group := seg.Group.Key(key).Label(accessLabel).Style(style.Height(height), style.NoShrink(true), style.Padding(2), style.Gap(2), style.Radius(radiusSm), style.Background(background), style.Width(style.Fill))
	group.Children(func() {
		for i, name := range labels {
			item := seg.Segment().Style(style.Height(height-4), style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusXs), style.Width(0), style.Grow(1),
				style.Background(func() style.Color {
					if value.Get() == i {
						return p.hover
					}
					return style.Transparent
				}),
				style.Hover(style.Background(p.raised)),
			).Label(name)
			if disabled != nil {
				item.Disabled(disabled(i))
			}
			item.Children(func() {
				ui.Text(name).Style(style.FontSize(fontSize),
					style.FontWeight(func() style.Weight {
						if value.Get() == i {
							return 600
						}
						return 500
					}),
					style.TextColor(func() style.Color {
						if value.Get() == i {
							return p.text
						}
						return p.textMuted
					}),
					style.SingleLine(true))
			})
		}
	})
	return group
}

// settingsSwitch is a switch that shows on in the connected colour, which the
// theme's accent (white) would not.
func settingsSwitch(p *palette, on *ui.Signal[bool], label string) {
	c := ui.Current()
	t := *ui.Untrack(func() *ui.Theme { return c.Theme() })
	t.Accent = p.connected
	ui.Themed(&t).Style(style.Background(style.Transparent)).Children(func() {
		components.Switch(on, label, components.SwitchOptions{HideLabel: true}).Key("switch")
	})
}

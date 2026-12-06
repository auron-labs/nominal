package main

import (
	"mygo-terminal/locales"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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
}

// settings is the panel of the settings: the pages' list and the shown page.
func (a *app) settings(c *ui.Context, p *palette) {
	ui.Row(c).Grow(1).MinHeight(0).Margin(0, panelInset, panelInset, 0).Radius(radiusMd).Background(p.panel).Clip().AlignItems(ui.Stretch).Children(func() {
		a.settingsNavigation(c, p)
		ui.Scroll(c.Key(int(a.settingsPage))).Grow(1).MinWidth(0).Children(func() {
			ui.Column(c).MaxWidth(settingsPageWidth).Padding(20, 24).Gap(24).Children(func() {
				switch a.settingsPage {
				case pageGeneral:
					a.generalPage(c, p)
				case pageAppearance:
					a.appearancePage(c, p)
				case pageConnections:
					a.connectionsPage(c, p)
				case pageKeyboard:
					a.keyboardPage(c, p)
				case pageHerdr:
					a.herdrPage(c, p)
				case pageAbout:
					a.aboutPage(c, p)
				}
			})
		})
	})
}

func (a *app) settingsNavigation(c *ui.Context, p *palette) {
	ui.Column(c).Width(settingsNavWidth).Shrink(0).Padding(12).Gap(2).BorderWidth(0, 1, 0, 0).BorderColor(p.border).Children(func() {
		for _, item := range settingsNav {
			selected := item.page == a.settingsPage
			row := ui.ButtonBase(c.Key(int(item.page))).Height(32).Shrink(0).Padding(0, 8).Gap(8).Justify(ui.Start).AlignItems(ui.Center).Radius(radiusSm).Label(item.label()).AccessSelected(selected)
			iconColor, weight := p.textMuted, 400
			switch {
			case selected:
				row.Background(p.raised)
				iconColor, weight = p.text, 600
			case row.Hovered():
				row.Background(p.hover)
			}
			if row.Clicked() {
				a.showSettingsPage(item.page)
			}
			row.Children(func() {
				ui.Icon(c, item.icon()).Size(14, 14).TextColor(iconColor).Shrink(0)
				ui.Text(c, item.label()).FontSize(textSize(c, 13)).FontWeight(weight).TextColor(iconColor).SingleLine()
			})
		}
	})
}

// settingsSection is a page's titled group: the title, an optional caption and
// action button at its end, then the group's card.
func settingsSection(c *ui.Context, p *palette, title, caption string, action, card func()) {
	ui.Column(c.Key(title)).Gap(10).Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).Role(ui.RoleHeading)
				if caption != "" {
					ui.Text(c, caption).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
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
func settingsCard(c *ui.Context, p *palette, rows ...func()) {
	ui.Column(c).Radius(radiusSm).Border(1, p.border).Clip().Children(func() {
		for i, row := range rows {
			if i > 0 {
				ui.Box(c).Height(1).Shrink(0).Background(p.border)
			}
			row()
		}
	})
}

// settingsRow is a card's row: the title and caption, and the control at its
// end.
func settingsRow(c *ui.Context, p *palette, key, title, caption string, control func()) {
	ui.Row(c.Key(key)).Padding(12).Gap(16).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(textSize(c, 13)).TextColor(p.text)
			if caption != "" {
				ui.Text(c, caption).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
			}
		})
		control()
	})
}

// switchRow is a row with a switch for a boolean preference.
func (a *app) switchRow(c *ui.Context, p *palette, key, title, caption string, value bool, set func(*preferences, bool)) func() {
	return func() {
		settingsRow(c, p, key, title, caption, func() {
			on := value
			settingsSwitch(c, p, &on, title)
			if on != value {
				a.prefs.Update(func(p *preferences) { set(p, on) })
			}
		})
	}
}

// choiceRow is a row with a menu of options for a string preference.
func (a *app) choiceRow(c *ui.Context, p *palette, key, title, caption string, value string, options []components.NativeSelectOption[string], set func(*preferences, string)) func() {
	return func() {
		settingsRow(c, p, key, title, caption, func() {
			choice := value
			if !hasOption(options, choice) && len(options) > 0 {
				choice = options[0].Value
			}
			sel := components.NativeSelect(c.Key("select"), &choice, options)
			sel.Trigger.Width(settingsControl).Label(title)
			if sel.Changed() {
				a.prefs.Update(func(p *preferences) { set(p, choice) })
			}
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
func segmentedTrack(c *ui.Context, p *palette, key string, value *int, labels []string, accessLabel string, background ui.Color, height float32, fontSize float32) ui.Element {
	return segmentedTrackWith(c, p, key, value, labels, accessLabel, background, height, fontSize, nil)
}

// segmentedTrackWith is segmentedTrack where disabled says which segments
// can't be chosen; nil leaves all choosable.
func segmentedTrackWith(c *ui.Context, p *palette, key string, value *int, labels []string, accessLabel string, background ui.Color, height float32, fontSize float32, disabled func(i int) bool) ui.Element {
	seg := ui.SegmentedBase(c.Key(key), value, len(labels))
	seg.Track.Label(accessLabel).Height(height).Shrink(0).Padding(2).Gap(2).Radius(radiusSm).Background(background).Children(func() {
		for i, name := range labels {
			s := seg.Segment(i).Height(height - 4).Center().Radius(radiusXs).Label(name).Disabled(disabled != nil && disabled(i))
			weight, color := 500, p.textMuted
			switch {
			case i == *value:
				s.Background(p.hover)
				weight, color = 600, p.text
			case s.Hovered():
				s.Background(p.raised)
			}
			s.Children(func() { ui.Text(c, name).FontSize(fontSize).FontWeight(weight).TextColor(color).SingleLine() })
		}
	})
	seg.Track.FillEqually()
	return seg.Track
}

// settingsSwitch is a switch that shows on in the connected colour, which the
// theme's accent (white) would not.
func settingsSwitch(c *ui.Context, p *palette, on *bool, label string) {
	t := *c.Theme()
	t.Accent = p.connected
	ui.Themed(c, &t).Background(ui.Transparent).Children(func() {
		components.Switch(c.Key("switch"), on, label, components.SwitchOptions{HideLabel: true})
	})
}

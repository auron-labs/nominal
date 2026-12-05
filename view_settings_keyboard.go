package main

import (
	"mygo-terminal/locales"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

func (a *app) keyboardPage(c *ui.Context, p *palette) {
	a.recordKey(c)
	reset := func() {
		if raisedButton(c, p, "reset", nil, locales.ResetToDefaults()).Clicked() {
			a.recording = ""
			a.prefs.Update(func(p *preferences) { p.Shortcuts = map[string]string{} })
		}
	}
	settingsSection(c, p, locales.Shortcuts(), locales.ShortcutsCaption(), reset, func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Column(c.Key("filter")).Children(func() {
				components.TextBox(c, &a.shortcutFilter, components.TextBoxOptions{}).Height(32).Background(p.raised).PaddingLeft(34).
					Placeholder(locales.FilterShortcuts()).Label(locales.FilterShortcuts())
				ui.Icon(c, lucide.Search()).Size(14, 14).TextColor(p.textMuted).Absolute().Left(12).Top(9).IgnoreInput(true)
			})
			a.shortcutRows(c, p)
		})
	})
}

func (a *app) shortcutRows(c *ui.Context, p *palette) {
	var rows []func()
	matches := func(title string) bool {
		return strings.Contains(strings.ToLower(title), strings.ToLower(strings.TrimSpace(a.shortcutFilter)))
	}
	if matches(locales.CommandPalette()) {
		rows = append(rows, func() {
			shortcutRow(c, p, "palette", locales.CommandPalette(), locales.PressShiftTwice(), p.textMuted, func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					for range 2 {
						keyCap(c, p, "⇧")
					}
				})
			})
		})
	}
	for _, s := range shortcutActions {
		title := s.title()
		if !matches(title) {
			continue
		}
		rows = append(rows, func() { a.bindingRow(c, p, s.id, title) })
	}
	settingsCard(c, p, rows...)
}

// bindingRow is the row of an action: a click on its key caps records a new
// key for it.
func (a *app) bindingRow(c *ui.Context, p *palette, id action, title string) {
	recording := a.recording == id
	caption, captionColor := "", p.textMuted
	if recording {
		caption, captionColor = a.recordError, p.failed
	}
	shortcutRow(c, p, string(id), title, caption, captionColor, func() {
		caps := ui.ButtonBase(c.Key("caps")).Padding(2).Gap(4).AlignItems(ui.Center).Radius(radiusXs).Label(title)
		if caps.Hovered() {
			caps.Background(p.hover)
		}
		if caps.Clicked() {
			a.recording, a.recordError = id, ""
		}
		caps.Children(func() {
			if recording {
				ui.Text(c, locales.PressKeys()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				return
			}
			for _, label := range a.binding(id).caps() {
				keyCap(c, p, label)
			}
		})
	})
}

func shortcutRow(c *ui.Context, p *palette, key, title, caption string, captionColor ui.Color, keys func()) {
	ui.Row(c.Key(key)).Padding(6, 12).Gap(16).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(textSize(c, 13)).TextColor(p.text)
			if caption != "" {
				ui.Text(c, caption).FontSize(textSize(c, 11)).TextColor(captionColor).Wrap()
			}
		})
		keys()
	})
}

// keyCap draws one key of a shortcut.
func keyCap(c *ui.Context, p *palette, label string) {
	ui.Row(c).Height(18).Shrink(0).Padding(0, 5).Center().Radius(radiusXs).Background(p.raised).Border(1, p.border).Children(func() {
		ui.Text(c, label).FontSize(textSize(c, 11)).TextColor(p.text).SingleLine()
	})
}

// recordKey takes the next key pressed with a modifier as the binding of the
// action being recorded. Escape gives up.
func (a *app) recordKey(c *ui.Context) {
	if a.recording == "" {
		return
	}
	mods := c.Modifiers()
	for _, k := range c.KeysDown() {
		if k == ui.KeyEscape && mods == 0 {
			a.recording = ""
			return
		}
		b := binding{mods, k}
		if name, _ := keyName(k); name == "" || mods&^ui.Shift == 0 {
			continue
		}
		if other, taken := a.bindingOwner(b, a.recording); taken {
			a.recordError = locales.ShortcutTaken(actionTitle(other))
			return
		}
		a.setBinding(a.recording, b)
		a.recording, a.recordError = "", ""
		return
	}
}

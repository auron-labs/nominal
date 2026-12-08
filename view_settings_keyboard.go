package main

import (
	"mygo-terminal/locales"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

func (a *app) keyboardPage(p *palette) {
	reset := func() {
		raisedButton(p, "reset", nil, locales.ResetToDefaults()).OnClick(a.act(func() {
			a.recording = ""
			a.prefs.Update(func(p *preferences) { p.Shortcuts = map[string]string{} })
		}))
	}
	settingsSection(p, locales.Shortcuts(), locales.ShortcutsCaption(), reset, func() {
		ui.Column().Style(style.Gap(10)).Children(func() {
			filter := mirror(a, &a.shortcutFilter)
			ui.Column().Key("filter").Children(func() {
				in := components.TextBox(filter, components.TextBoxOptions{})
				in.Placeholder(locales.FilterShortcuts()).Label(locales.FilterShortcuts())
				in.Style(style.Height(32), style.Background(p.raised), style.Padding(0, 0, 0, 34))
				ui.Icon(lucide.Search()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.Position(style.Absolute), style.Left(12), style.Top(9)).IgnoreInput(true)
			})
			a.dynamic(func() { a.shortcutRows(p) })
		})
	})
}

func (a *app) shortcutRows(p *palette) {
	var rows []func()
	matches := func(title string) bool {
		return strings.Contains(strings.ToLower(title), strings.ToLower(strings.TrimSpace(a.shortcutFilter)))
	}
	if matches(locales.CommandPalette()) {
		rows = append(rows, func() {
			shortcutRow(p, "palette", locales.CommandPalette(), locales.PressShiftTwice(), p.textMuted, func() {
				ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					for range 2 {
						keyCap(p, "⇧")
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
		rows = append(rows, func() { a.bindingRow(p, s.id, title) })
	}
	settingsCard(p, rows...)
}

// bindingRow is the row of an action: its keys record a new one.
func (a *app) bindingRow(p *palette, id action, title string) {
	recording := a.recording == id
	caption, captionColor := "", p.textMuted
	if recording {
		caption, captionColor = a.recordError, p.failed
	}
	shortcutRow(p, string(id), title, caption, captionColor, func() {
		if recording {
			box := ui.Box().Key("recording").Style(style.Padding(2, 6), style.Gap(4), style.Align(style.Center), style.Radius(radiusXs), style.Background(p.hover), style.BorderWidth(1), style.BorderColor(p.focusRing)).Label(title)
			box.Focusable().AutoFocus()
			box.OnKey(func(ev ui.KeyEvent) bool { return a.recordBinding(id, ev) })
			box.Children(func() {
				ui.Text(locales.PressKeys()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
			})
			return
		}
		caps := ui.ButtonBase().Key("caps").Style(style.Padding(2), style.Gap(4), style.Align(style.Center), style.Radius(radiusXs), style.Hover(style.Background(p.hover))).Label(title)
		caps.OnClick(a.act(func() {
			a.recording, a.recordError = id, ""
		}))
		caps.Children(func() {
			for _, label := range a.binding(id).caps() {
				keyCap(p, label)
			}
		})
	})
}

// recordBinding takes the key pressed while id records as its binding, or
// gives up on Escape. It reports whether the key was the recording's.
func (a *app) recordBinding(id action, ev ui.KeyEvent) bool {
	if ev.Key == ui.KeyEscape && ev.Mods == 0 {
		a.recording = ""
		a.changed()
		return true
	}
	if name, _ := keyName(ev.Key); name == "" || ev.Mods&^ui.Shift == 0 {
		return false
	}
	b := binding{ev.Mods, ev.Key}
	if other, taken := a.bindingOwner(b, id); taken {
		a.recordError = locales.ShortcutTaken(actionTitle(other))
		a.changed()
		return true
	}
	a.setBinding(id, b)
	a.recording, a.recordError = "", ""
	a.changed()
	return true
}

func shortcutRow(p *palette, key, title, caption string, captionColor style.Color, keys func()) {
	ui.Row().Key(key).Style(style.Padding(6, 12), style.Gap(16), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(textSize(13)), style.TextColor(p.text))
			if caption != "" {
				ui.Text(caption).Style(style.FontSize(textSize(11)), style.TextColor(captionColor))
			}
		})
		keys()
	})
}

// keyCap draws one key of a shortcut.
func keyCap(p *palette, label string) {
	ui.Row().Style(style.Height(18), style.NoShrink(true), style.Padding(0, 5), style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusXs), style.Background(p.raised), style.BorderWidth(1), style.BorderColor(p.border)).Children(func() {
		ui.Text(label).Style(style.FontSize(textSize(11)), style.TextColor(p.text), style.SingleLine(true))
	})
}

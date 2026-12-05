package main

import (
	"reflect"

	"github.com/auron-labs/mygo/plugins/terminal"
)

const (
	// scrollbackBytesPerLine converts the scrollback preference, in lines, to
	// the plugin's bytes. shortcut: a flat estimate (about 10 MB for the default
	// 10,000 lines); wide or heavily styled lines take more, so upgrade when a
	// line count must be exact.
	scrollbackBytesPerLine = 1000
	// naturalLineRatio is JetBrains Mono's own line height as a multiple of its
	// size. shortcut: the plugin does not report a font's line height and
	// ui.Context.MeasureText measures a different line box, so other families
	// are off by their difference (a tenth at most for common ones); upgrade
	// when the plugin exposes its row height.
	naturalLineRatio = 1.32
)

// terminalFont is the font the terminals use. The line height preference is a
// multiple of the font size, as in CSS; the plugin takes a multiple of the
// font's own line height.
func (a *app) terminalFont() terminal.Font {
	prefs := a.prefs.Get()
	font := terminal.Font{
		Family: prefs.TerminalFont, Size: float32(prefs.TerminalFontSize),
		LineHeight: float32(prefs.LineHeight / naturalLineRatio),
	}
	if !prefs.Ligatures {
		font.Features = []string{"-calt", "-liga"}
	}
	return font
}

func copyOnSelect(on bool) terminal.CopyOnSelect {
	if on {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

func cursorStyle(name string) terminal.CursorStyle {
	switch name {
	case cursorBar:
		return terminal.CursorBar
	case cursorUnderline:
		return terminal.CursorUnderline
	}
	return terminal.CursorBlock
}

// scrollbackBytes is the plugin's scrollback size for lines; none when 0.
func scrollbackBytes(lines int) int {
	if lines == 0 {
		return -1
	}
	return lines * scrollbackBytesPerLine
}

// preferenceOptions are the terminal options the preferences set.
func (a *app) preferenceOptions(o terminal.Options) terminal.Options {
	prefs := a.prefs.Get()
	o.Font = a.terminalFont()
	o.Cursor, o.NoBlink = cursorStyle(prefs.Cursor), !prefs.CursorBlink
	o.Scrollback = scrollbackBytes(prefs.Scrollback)
	o.CopyOnSelect = copyOnSelect(prefs.CopyOnSelect)
	o.Keybinds = a.terminalKeybinds()
	return o
}

// applyTerminalPrefs updates the running terminals when the font or copy on
// select changed. The cursor and scrollback are fixed when a terminal starts.
func (a *app) applyTerminalPrefs() {
	font, copyOn := a.terminalFont(), copyOnSelect(a.prefs.Get().CopyOnSelect)
	if reflect.DeepEqual(font, a.appliedFont) && copyOn == a.appliedCopy {
		return
	}
	a.appliedFont, a.appliedCopy = font, copyOn
	for _, s := range a.sessions {
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.term != nil {
					p.term.SetFont(font)
					p.term.SetCopyOnSelect(copyOn)
				}
			}
		}
	}
	if a.preview != nil {
		a.preview.term.SetFont(font)
	}
}

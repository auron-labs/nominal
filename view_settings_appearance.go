package main

import (
	"context"
	"io"
	"log"
	"nominal/locales"
	"runtime"
	"slices"
	"strconv"
	"sync"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

var (
	themeOrder  = []string{themeSystem, themeLight, themeDark}
	cursorOrder = []string{cursorBlock, cursorBar, cursorUnderline}
)

const (
	fontControl        = 200
	minLineHeight      = 1.0
	maxLineHeight      = 2.5
	scrollbackStep     = 1000
	previewPadX        = 16
	previewPadY        = 12
	previewRows        = 2
	previewRowSlack    = 4
	previewSampleLines = "\x1b[32mrelease\x1b[0m \x1b[34m~/src/checkout-api\x1b[0m  \x1b[90m$\x1b[0m go test ./... -> ok != fail\r\n" +
		"\x1b[1;32mok\x1b[0m    checkout-api/payments  \x1b[90m0.412s\x1b[0m "
)

// fontNames are the installed font families, for the font menus.
type fontNames struct {
	all, mono []string
}

// loadFonts lists the installed fonts, which is slow the first time, off the
// main thread.
func (a *app) loadFonts() {
	if a.fonts.all != nil || a.fontsLoading {
		return
	}
	a.fontsLoading = true
	_, finish := a.track(context.Background(), "list fonts")
	go func() {
		var names fontNames
		for _, f := range ui.FontFamilies() {
			names.all = append(names.all, f.Name)
			if f.Monospaced {
				names.mono = append(names.mono, f.Name)
			}
		}
		a.update(func() {
			a.fonts, a.fontsLoading = names, false
			finish(nil)
		})
	}()
}

func (a *app) appearancePage(p *palette) {
	prefs := a.prefs.Get()
	settingsSection(p, locales.Theme(), "", nil, func() {
		settingsCard(p, func() {
			settingsRow(p, "theme", locales.Appearance(), locales.ThemeSystemCaption(platformName()), func() {
				theme := a.prefChoice(slices.Index(themeOrder, prefs.Theme), func(p *preferences, i int) { p.Theme = themeOrder[i] })
				labels := []string{locales.ThemeSystem(), locales.ThemeLight(), locales.ThemeDark()}
				segmentedTrack(p, "theme", theme, labels, locales.Appearance(), p.chrome, 32, 11).Style(style.Width(settingsControl))
			})
		})
	})
	settingsSection(p, locales.Fonts(), locales.FontsCaption(), nil, func() {
		settingsCard(p,
			a.fontRow(p, "ui-font", locales.InterfaceFont(), locales.InterfaceFontCaption(), locales.InterfaceFontSize(),
				prefs.UIFont, a.fonts.all, prefs.UIFontSize,
				func(p *preferences, family string, size int) { p.UIFont, p.UIFontSize = family, size }),
			a.fontRow(p, "terminal-font", locales.TerminalFont(), locales.TerminalFontCaption(), locales.TerminalFontSize(),
				prefs.TerminalFont, a.fonts.mono, prefs.TerminalFontSize,
				func(p *preferences, family string, size int) { p.TerminalFont, p.TerminalFontSize = family, size }),
			func() {
				settingsRow(p, "line-height", locales.LineHeight(), "", func() {
					height := a.quietPref(float64(prefs.LineHeight), func(p *preferences, v float64) { p.LineHeight = v })
					components.NumberInput(height, minLineHeight, maxLineHeight, 0.1).Key("line-height").Style(style.Width(settingsControl / 2)).Label(locales.LineHeight())
				})
			},
			a.switchRow(p, "ligatures", locales.Ligatures(), locales.LigaturesCaption(), prefs.Ligatures,
				func(p *preferences, v bool) { p.Ligatures = v }),
		)
		a.previewCard(p)
	})
	settingsSection(p, locales.TerminalSection(), "", nil, func() {
		settingsCard(p,
			func() {
				settingsRow(p, "theme-dark", locales.TerminalThemeDark(), locales.TerminalThemeDarkCaption(), func() {
					a.themePicker(p, true, locales.TerminalThemeDark(), prefs.TerminalThemeDark, a.themeQueryDark)
				})
			},
			func() {
				settingsRow(p, "theme-light", locales.TerminalThemeLight(), locales.TerminalThemeLightCaption(), func() {
					a.themePicker(p, false, locales.TerminalThemeLight(), prefs.TerminalThemeLight, a.themeQueryLight)
				})
			},
			func() {
				settingsRow(p, "cursor", locales.Cursor(), "", func() {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						shape := a.prefChoice(slices.Index(cursorOrder, prefs.Cursor), func(p *preferences, i int) { p.Cursor = cursorOrder[i] })
						labels := []string{locales.CursorBlock(), locales.CursorBar(), locales.CursorUnderline()}
						segmentedTrack(p, "cursor", shape, labels, locales.Cursor(), p.chrome, 32, 11).Style(style.Width(settingsControl))
						ui.Text(locales.CursorBlink()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
						blink := a.prefBool(prefs.CursorBlink, func(p *preferences, v bool) { p.CursorBlink = v })
						settingsSwitch(p, blink, locales.CursorBlink())
					})
				})
			},
			func() {
				settingsRow(p, "scrollback", locales.Scrollback(), locales.ScrollbackCaption(), func() {
					lines := a.quietPref(float64(prefs.Scrollback), func(p *preferences, v float64) { p.Scrollback = int(v) })
					components.NumberInput(lines, 0, maxScrollback, scrollbackStep).Key("scrollback").Style(style.Width(settingsControl / 2)).Label(locales.Scrollback())
				})
			},
		)
	})
}

// platformName is what the System theme follows.
func platformName() string {
	switch runtime.GOOS {
	case "windows":
		return locales.PlatformWindows()
	case "darwin":
		return locales.PlatformMac()
	}
	return locales.PlatformDesktop()
}

// fontRow is a row with a font menu and a size.
func (a *app) fontRow(p *palette, key, title, caption, sizeLabel, family string, names []string, size int, set func(*preferences, string, int)) func() {
	return func() {
		settingsRow(p, key, title, caption, func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				choice := a.prefChoice(family, func(p *preferences, v string) { set(p, v, size) })
				sel := components.Select(choice)
				sel.Trigger.Key("family").Style(style.Width(fontControl)).Label(title).Children(func() {
					ui.Text(func() string { return choice.Get() }).Style(style.SingleLine(true))
				})
				sel.Popup(func(panel ui.Element) {
					panel.Style(style.MaxHeight(320))
					ui.ScrollView().Style(style.Shrink(1)).Children(func() {
						for _, name := range names {
							sel.Item(name).Children(func() { components.Text(name).Style(style.SingleLine(true)) })
						}
					})
				})
				points := a.quietPref(float64(size), func(p *preferences, v float64) { set(p, family, int(v)) })
				components.NumberInput(points, minFontSize, maxFontSize, 1).Key("size").Style(style.Width(settingsControl / 2)).Label(sizeLabel)
			})
		})
	}
}

// preview is the sample terminal under the font settings.
type preview struct {
	term   *terminal.Terminal
	cursor string
	blink  bool
}

// silentConn is a terminal's connection that never sends: it shows what is fed.
type silentConn struct {
	done chan struct{}
	once sync.Once
}

func (s *silentConn) Read([]byte) (int, error)    { <-s.done; return 0, io.EOF }
func (s *silentConn) Write(b []byte) (int, error) { return len(b), nil }
func (s *silentConn) Close() error                { s.once.Do(func() { close(s.done) }); return nil }

// previewCard shows a few lines in the terminal font, cursor and colours, as
// the settings are now. The cursor is fixed when a terminal starts, so a
// changed cursor makes a new one.
func (a *app) previewCard(_ *palette) {
	// The cursor is fixed when a terminal starts, so a changed cursor makes a
	// new one: the card is remade only for that.
	keyed(a, func() string {
		a.rev.Get()
		prefs := a.prefs.Get()
		return prefs.Cursor + ":" + strconv.FormatBool(prefs.CursorBlink)
	}, func(string) {
		a.closePreview()
		prefs := a.prefs.Get()
		term, err := terminal.New(a.previewOptions())
		if err != nil {
			a.report(err)
			return
		}
		term.Feed([]byte(previewSampleLines))
		a.preview = &preview{term: term, cursor: prefs.Cursor, blink: prefs.CursorBlink}
		ui.Column().Style(style.Height(live(a, func() float32 {
			prefs := a.prefs.Get()
			row := float32(prefs.TerminalFontSize) * float32(prefs.LineHeight)
			return previewRows*row + 2*previewPadY + previewRowSlack
		})), style.NoShrink(true), style.Radius(radiusSm), style.Overflow(style.Clip)).Label(locales.TerminalPreview()).Children(func() {
			terminal.View(term).Style(style.Width(style.Fill), style.Height(style.Fill)).IgnoreInput(true)
		})
	})
}

func (a *app) previewOptions() terminal.Options {
	light, dark := previewThemes(a.termThemes())
	o := a.preferenceOptions(terminal.Options{
		Conn: &silentConn{done: make(chan struct{})}, NoExitMessage: true,
		Theme: light, DarkTheme: dark, Padding: terminal.Padding{X: previewPadX, Y: previewPadY},
	})
	o.Scrollback, o.CopyOnSelect = -1, terminal.CopyOnSelectNone
	return o
}

func (a *app) closePreview() {
	if a.preview == nil {
		return
	}
	if err := a.preview.term.Close(); err != nil {
		log.Printf("close preview terminal: %v", err)
	}
	a.preview = nil
}

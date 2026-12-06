package main

import (
	"io"
	"log"
	"mygo-terminal/locales"
	"runtime"
	"slices"
	"sync"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/plugins/terminal"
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
	go func() {
		var names fontNames
		for _, f := range ui.FontFamilies() {
			names.all = append(names.all, f.Name)
			if f.Monospaced {
				names.mono = append(names.mono, f.Name)
			}
		}
		a.update(func() { a.fonts, a.fontsLoading = names, false })
	}()
}

func (a *app) appearancePage(c *ui.Context, p *palette) {
	prefs := a.prefs.Get()
	settingsSection(c, p, locales.Theme(), "", nil, func() {
		settingsCard(c, p, func() {
			settingsRow(c, p, "theme", locales.Appearance(), locales.ThemeSystemCaption(platformName()), func() {
				theme := slices.Index(themeOrder, prefs.Theme)
				labels := []string{locales.ThemeSystem(), locales.ThemeLight(), locales.ThemeDark()}
				segmentedTrack(c, p, "theme", &theme, labels, locales.Appearance(), p.chrome, 32, 11).Width(settingsControl)
				if next := themeOrder[theme]; next != prefs.Theme {
					a.prefs.Update(func(p *preferences) { p.Theme = next })
				}
			})
		})
	})
	settingsSection(c, p, locales.Fonts(), locales.FontsCaption(), nil, func() {
		settingsCard(c, p,
			a.fontRow(c, p, "ui-font", locales.InterfaceFont(), locales.InterfaceFontCaption(), locales.InterfaceFontSize(),
				prefs.UIFont, a.fonts.all, prefs.UIFontSize,
				func(p *preferences, family string, size int) { p.UIFont, p.UIFontSize = family, size }),
			a.fontRow(c, p, "terminal-font", locales.TerminalFont(), locales.TerminalFontCaption(), locales.TerminalFontSize(),
				prefs.TerminalFont, a.fonts.mono, prefs.TerminalFontSize,
				func(p *preferences, family string, size int) { p.TerminalFont, p.TerminalFontSize = family, size }),
			func() {
				settingsRow(c, p, "line-height", locales.LineHeight(), "", func() {
					height := prefs.LineHeight
					components.NumberInput(c.Key("line-height"), &height, minLineHeight, maxLineHeight, 0.1).Width(settingsControl / 2).Label(locales.LineHeight())
					if height != prefs.LineHeight {
						a.prefs.Update(func(p *preferences) { p.LineHeight = height })
					}
				})
			},
			a.switchRow(c, p, "ligatures", locales.Ligatures(), locales.LigaturesCaption(), prefs.Ligatures,
				func(p *preferences, v bool) { p.Ligatures = v }),
		)
		a.previewCard(c, prefs)
	})
	settingsSection(c, p, locales.TerminalSection(), "", nil, func() {
		settingsCard(c, p,
			func() {
				settingsRow(c, p, "theme-dark", locales.TerminalThemeDark(), locales.TerminalThemeDarkCaption(), func() {
					a.themePicker(c, p, true, locales.TerminalThemeDark(), prefs.TerminalThemeDark, &a.themeQueryDark)
				})
			},
			func() {
				settingsRow(c, p, "theme-light", locales.TerminalThemeLight(), locales.TerminalThemeLightCaption(), func() {
					a.themePicker(c, p, false, locales.TerminalThemeLight(), prefs.TerminalThemeLight, &a.themeQueryLight)
				})
			},
			func() {
				settingsRow(c, p, "cursor", locales.Cursor(), "", func() {
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						shape := slices.Index(cursorOrder, prefs.Cursor)
						labels := []string{locales.CursorBlock(), locales.CursorBar(), locales.CursorUnderline()}
						segmentedTrack(c, p, "cursor", &shape, labels, locales.Cursor(), p.chrome, 32, 11).Width(settingsControl)
						if next := cursorOrder[shape]; next != prefs.Cursor {
							a.prefs.Update(func(p *preferences) { p.Cursor = next })
						}
						ui.Text(c, locales.CursorBlink()).FontSize(textSize(c, 11)).TextColor(p.textMuted)
						blink := prefs.CursorBlink
						settingsSwitch(c, p, &blink, locales.CursorBlink())
						if blink != prefs.CursorBlink {
							a.prefs.Update(func(p *preferences) { p.CursorBlink = blink })
						}
					})
				})
			},
			func() {
				settingsRow(c, p, "scrollback", locales.Scrollback(), locales.ScrollbackCaption(), func() {
					lines := float64(prefs.Scrollback)
					components.NumberInput(c.Key("scrollback"), &lines, 0, maxScrollback, scrollbackStep).Width(settingsControl / 2).Label(locales.Scrollback())
					if int(lines) != prefs.Scrollback {
						a.prefs.Update(func(p *preferences) { p.Scrollback = int(lines) })
					}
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
func (a *app) fontRow(c *ui.Context, p *palette, key, title, caption, sizeLabel, family string, names []string, size int, set func(*preferences, string, int)) func() {
	return func() {
		settingsRow(c, p, key, title, caption, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				choice := family
				sel := components.Select(c.Key("family"), &choice)
				sel.Trigger.Width(fontControl).Label(title).Children(func() { components.Text(c, family).SingleLine() })
				sel.Popup(func(panel ui.Element) {
					panel.MaxHeight(320)
					ui.Scroll(c).Shrink(1).Children(func() {
						for _, name := range names {
							sel.Item(name).Children(func() { components.Text(c, name).SingleLine() })
						}
					})
				})
				points := float64(size)
				components.NumberInput(c.Key("size"), &points, minFontSize, maxFontSize, 1).Width(settingsControl / 2).Label(sizeLabel)
				if choice != family || int(points) != size {
					a.prefs.Update(func(p *preferences) { set(p, choice, int(points)) })
				}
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
func (a *app) previewCard(c *ui.Context, prefs preferences) {
	if a.preview != nil && (a.preview.cursor != prefs.Cursor || a.preview.blink != prefs.CursorBlink) {
		a.closePreview()
	}
	if a.preview == nil {
		term, err := terminal.New(a.previewOptions())
		if err != nil {
			a.report(err)
			return
		}
		term.Feed([]byte(previewSampleLines))
		a.preview = &preview{term: term, cursor: prefs.Cursor, blink: prefs.CursorBlink}
	}
	row := float32(prefs.TerminalFontSize) * float32(prefs.LineHeight)
	height := previewRows*row + 2*previewPadY + previewRowSlack
	ui.Column(c).Height(height).Shrink(0).Radius(radiusSm).Clip().Label(locales.TerminalPreview()).Children(func() {
		terminal.View(c, a.preview.term).Fill().IgnoreInput(true)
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

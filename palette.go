package main

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/auron-labs/mygo/plugins/terminal"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// The design system's fonts ship with the app so every platform renders the
// same type: Inter for the interface, JetBrains Mono for terminal output.
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

const (
	uiFont   = "Inter"
	monoFont = "JetBrains Mono"
)

// registerFonts adds the embedded fonts under their family names.
func registerFonts() error {
	files, err := fs.Glob(fontFiles, "fonts/*.ttf")
	if err != nil {
		return fmt.Errorf("list fonts: %w", err)
	}
	for _, name := range files {
		data, err := fontFiles.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read font %s: %w", name, err)
		}
		family := uiFont
		if strings.HasPrefix(path.Base(name), "JetBrainsMono") {
			family = monoFont
		}
		if err := ui.RegisterFont(data, family); err != nil {
			return fmt.Errorf("register font %s: %w", name, err)
		}
	}
	return nil
}

// palette holds the Mygo design system's colour tokens for one mode.
type palette struct {
	dark bool

	chrome, panel, raised, hover    s.Color
	border, windowBorder            s.Color
	text, textMuted, textSubtle     s.Color
	iconFaint, focusRing            s.Color
	badge, onBadge                  s.Color
	connected, connecting, failed   s.Color
	offline                         s.Color
	termBlue, termCyan, termGreen   s.Color
	termPurple, termRed, termYellow s.Color
	windowClose                     s.Color
}

var darkPalette = palette{
	dark:   true,
	chrome: s.Hex("#0A0B0E"), panel: s.Hex("#12141A"), raised: s.Hex("#1A1D25"), hover: s.Hex("#20232C"),
	border: s.Hex("#232733"), windowBorder: s.Hex("#2A2E38"),
	text: s.Hex("#E6E8EE"), textMuted: s.Hex("#8A90A0"), textSubtle: s.Hex("#7D8393"),
	iconFaint: s.Hex("#565C6B"), focusRing: s.Hex("#FFFFFF"),
	badge: s.Hex("#CD3139"), onBadge: s.Hex("#FFFFFF"),
	connected: s.Hex("#3DD68C"), connecting: s.Hex("#F5A524"), failed: s.Hex("#F2545B"), offline: s.Hex("#666E7F"),
	termBlue: s.Hex("#5B9BFF"), termCyan: s.Hex("#2BC3C3"), termGreen: s.Hex("#3DD68C"),
	termPurple: s.Hex("#B57BFF"), termRed: s.Hex("#F2545B"), termYellow: s.Hex("#F5A524"),
	windowClose: s.Hex("#FF5F57"),
}

var lightPalette = palette{
	chrome: s.Hex("#ECEEF2"), panel: s.Hex("#FFFFFF"), raised: s.Hex("#DFE2E8"), hover: s.Hex("#E4E7EC"),
	border: s.Hex("#D5D9E0"), windowBorder: s.Hex("#C9CED7"),
	text: s.Hex("#171A21"), textMuted: s.Hex("#5C6270"), textSubtle: s.Hex("#646A78"),
	iconFaint: s.Hex("#A3A8B3"), focusRing: s.Hex("#171A21"),
	badge: s.Hex("#C62F37"), onBadge: s.Hex("#FFFFFF"),
	connected: s.Hex("#178F56"), connecting: s.Hex("#B07000"), failed: s.Hex("#C8303A"), offline: s.Hex("#798090"),
	termBlue: s.Hex("#2563D9"), termCyan: s.Hex("#0C8080"), termGreen: s.Hex("#12854D"),
	termPurple: s.Hex("#8040D8"), termRed: s.Hex("#C8303A"), termYellow: s.Hex("#A06500"),
	windowClose: s.Hex("#FF5F57"),
}

// paletteFor returns the palette of the frame's appearance.
func paletteFor() *palette {
	c := ui.Current()
	if ui.Untrack(func() bool { return c.Theme().Dark }) {
		return &darkPalette
	}
	return &lightPalette
}

// uiTheme maps the design tokens onto MyGo's theme, so Onevra components
// (buttons, text boxes, dialogs, menus, tooltips) take the design's colours.
func (p *palette) uiTheme(base *ui.Theme, font string, size int) *ui.Theme {
	t := *base
	t.Dark = p.dark
	t.Background = p.chrome
	t.Surface = p.raised
	t.SurfaceHover = p.hover
	t.SurfacePressed = p.hover.Mix(p.text, 0.06)
	t.Border = p.border
	t.Text = p.text
	t.TextMuted = p.textMuted
	t.Accent = p.focusRing
	t.AccentHover = p.focusRing.Mix(p.chrome, 0.1)
	t.AccentPressed = p.focusRing.Mix(p.chrome, 0.2)
	t.AccentText = p.chrome
	t.InactiveAccent = p.focusRing
	t.Danger = p.failed
	t.Warning = p.connecting
	t.Success = p.connected
	t.Selection = p.termBlue.Alpha(0.3)
	t.Focus = p.focusRing.Alpha(0.6)
	t.Inverse = p.text
	t.InverseText = p.chrome
	t.Scrollbar = p.text.Alpha(0.25)
	t.Radius = 7
	t.FontSize = float32(size) * base.FontSize / ui.DarkTheme().FontSize
	t.Font = font
	return &t
}

// termTheme is the terminal's colours: the panel behind the design's ANSI
// tokens. The design names six hues; their bright kinds reuse them.
func (p *palette) termTheme() *terminal.Theme {
	black, white, brightBlack, brightWhite := p.border, p.text, p.iconFaint, p.focusRing
	if !p.dark {
		black, white, brightBlack, brightWhite = p.text, p.textSubtle, p.textMuted, p.textSubtle
	}
	return &terminal.Theme{
		Foreground: p.text, Background: p.panel,
		Cursor: p.text, CursorText: p.panel,
		Selection: p.termBlue.Alpha(0.3),
		Palette: [16]s.Color{
			black, p.termRed, p.termGreen, p.termYellow, p.termBlue, p.termPurple, p.termCyan, white,
			brightBlack, p.termRed, p.termGreen, p.termYellow, p.termBlue, p.termPurple, p.termCyan, brightWhite,
		},
	}
}

// applyTheme installs the design's theme, light and dark, so the window
// follows the appearance.
func applyTheme(prefs preferences) {
	c := ui.Current()
	base := ui.Untrack(func() *ui.Theme { return c.Theme() })
	light, dark := *base, *base
	light.Dark, dark.Dark = false, true
	c.SetThemes((&lightPalette).uiTheme(&light, prefs.UIFont, prefs.UIFontSize),
		(&darkPalette).uiTheme(&dark, prefs.UIFont, prefs.UIFontSize))
}

// textSize scales a design type size by the interface font size the user
// chose, which the theme's font size carries along with the system's text
// scale.
func textSize(size float32) float32 {
	c := ui.Current()
	return size * c.Theme().FontSize / defaultFontSize
}

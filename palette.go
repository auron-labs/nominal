package main

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/auron-labs/mygo/plugins/terminal"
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

	chrome, panel, raised, hover    ui.Color
	border, windowBorder            ui.Color
	text, textMuted, textSubtle     ui.Color
	iconFaint, focusRing            ui.Color
	badge, onBadge                  ui.Color
	connected, connecting, failed   ui.Color
	offline                         ui.Color
	termBlue, termCyan, termGreen   ui.Color
	termPurple, termRed, termYellow ui.Color
	windowClose                     ui.Color
}

var darkPalette = palette{
	dark:   true,
	chrome: ui.Hex("#0A0B0E"), panel: ui.Hex("#12141A"), raised: ui.Hex("#1A1D25"), hover: ui.Hex("#20232C"),
	border: ui.Hex("#232733"), windowBorder: ui.Hex("#2A2E38"),
	text: ui.Hex("#E6E8EE"), textMuted: ui.Hex("#8A90A0"), textSubtle: ui.Hex("#7D8393"),
	iconFaint: ui.Hex("#565C6B"), focusRing: ui.Hex("#FFFFFF"),
	badge: ui.Hex("#CD3139"), onBadge: ui.Hex("#FFFFFF"),
	connected: ui.Hex("#3DD68C"), connecting: ui.Hex("#F5A524"), failed: ui.Hex("#F2545B"), offline: ui.Hex("#666E7F"),
	termBlue: ui.Hex("#5B9BFF"), termCyan: ui.Hex("#2BC3C3"), termGreen: ui.Hex("#3DD68C"),
	termPurple: ui.Hex("#B57BFF"), termRed: ui.Hex("#F2545B"), termYellow: ui.Hex("#F5A524"),
	windowClose: ui.Hex("#FF5F57"),
}

var lightPalette = palette{
	chrome: ui.Hex("#ECEEF2"), panel: ui.Hex("#FFFFFF"), raised: ui.Hex("#DFE2E8"), hover: ui.Hex("#E4E7EC"),
	border: ui.Hex("#D5D9E0"), windowBorder: ui.Hex("#C9CED7"),
	text: ui.Hex("#171A21"), textMuted: ui.Hex("#5C6270"), textSubtle: ui.Hex("#646A78"),
	iconFaint: ui.Hex("#A3A8B3"), focusRing: ui.Hex("#171A21"),
	badge: ui.Hex("#C62F37"), onBadge: ui.Hex("#FFFFFF"),
	connected: ui.Hex("#178F56"), connecting: ui.Hex("#B07000"), failed: ui.Hex("#C8303A"), offline: ui.Hex("#798090"),
	termBlue: ui.Hex("#2563D9"), termCyan: ui.Hex("#0C8080"), termGreen: ui.Hex("#12854D"),
	termPurple: ui.Hex("#8040D8"), termRed: ui.Hex("#C8303A"), termYellow: ui.Hex("#A06500"),
	windowClose: ui.Hex("#FF5F57"),
}

// paletteFor returns the palette of the frame's appearance.
func paletteFor(c *ui.Context) *palette {
	if c.Theme().Dark {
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
		Palette: [16]ui.Color{
			black, p.termRed, p.termGreen, p.termYellow, p.termBlue, p.termPurple, p.termCyan, white,
			brightBlack, p.termRed, p.termGreen, p.termYellow, p.termBlue, p.termPurple, p.termCyan, brightWhite,
		},
	}
}

// applyTheme installs the design's theme for the frame.
func applyTheme(c *ui.Context, prefs preferences) *palette {
	p := paletteFor(c)
	c.SetTheme(p.uiTheme(c.Theme(), prefs.UIFont, prefs.UIFontSize))
	return p
}

// textSize scales a design type size by the interface font size the user
// chose, which the theme's font size carries along with the system's text
// scale.
func textSize(c *ui.Context, size float32) float32 {
	return size * c.Theme().FontSize / defaultFontSize
}

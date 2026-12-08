package main

import (
	"math"
	"testing"

	"github.com/auron-labs/mygo/style"
)

func luminance(c style.Color) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// contrast is the WCAG contrast ratio of two opaque colours.
func contrast(a, b style.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

// Status dots and marks carry meaning on their own, so they need the 3:1 WCAG
// asks of graphics on every surface the sidebar, tab bar and agent list put
// them on.
func TestStatusColoursReadOnEverySurface(t *testing.T) {
	for _, mode := range []struct {
		name string
		p    *palette
	}{{"dark", &darkPalette}, {"light", &lightPalette}} {
		p := mode.p
		statuses := map[string]style.Color{
			"connected": p.connected, "connecting": p.connecting, "failed": p.failed,
			"offline": p.offline, "badge": p.badge,
		}
		surfaces := map[string]style.Color{"chrome": p.chrome, "panel": p.panel, "raised": p.raised, "hover": p.hover}
		for sn, sc := range statuses {
			for fn, fc := range surfaces {
				if r := contrast(sc, fc); r < 3 {
					t.Errorf("%s %s on %s: contrast %.2f, want at least 3", mode.name, sn, fn, r)
				}
			}
		}
	}
}

package main

import (
	"math"

	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// herdr's mouse buttons and the bits of its modifiers.
const (
	herdrButtonLeft   = "left"
	herdrButtonMiddle = "middle"
	herdrModCtrl      = 2
	herdrModAlt       = 4
)

// herdrMouse follows the pointer over a herdr pane's terminal.
type herdrMouse struct {
	// scale is the window's device pixels per DIP, read as it paints.
	scale float32
	// held is the button reported down, or "", and col and row the cell last
	// reported with it.
	held      string
	col, row  int
	modifiers int
}

// forwardHerdrMouse sends the pointer's presses on a herdr pane to herdr.
// herdr's frames carry no mouse modes, so the terminal itself never reports the
// pointer: herdr gets the presses beside the terminal's own selection, and
// passes them on only when the pane's program asked for the mouse. The right
// button opens the terminal's menu, and Shift keeps the pointer for selecting.
func forwardHerdrMouse(view ui.Element, pn *pane) {
	m, conn := &pn.mouse, pn.herdr
	ui.Box().Key("mouse-scale").Style(s.Position(s.Absolute), s.Width(1), s.Height(1)).Draw(func(p *ui.Painter, _ ui.Rect) { m.scale = p.Scale() })

	cell := func(x, y float32) (col, row int, ok bool) {
		cellW, cellH := conn.cellSize()
		if m.scale == 0 || cellW == 0 || cellH == 0 {
			return 0, 0, false
		}
		cols, rows := pn.term.Size()
		at := func(pos, padding float32, size, count int) int {
			px := float64(pos*m.scale) - math.Round(float64(padding*m.scale))
			return max(0, min(int(math.Floor(px/float64(size))), count-1))
		}
		return at(x, terminalPadX, cellW, cols), at(y, terminalPadY, cellH, rows), true
	}
	view.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind != ui.InputPointerDown && ev.Kind != ui.InputPointerUp {
			return
		}
		button := map[int]string{0: herdrButtonLeft, 2: herdrButtonMiddle}[ev.Button]
		col, row, ok := cell(ev.X, ev.Y)
		if button == "" || !ok {
			return
		}
		if ev.Kind == ui.InputPointerDown {
			if ev.Mods&ui.Shift != 0 {
				return
			}
			m.held, m.col, m.row, m.modifiers = button, col, row, 0
			if ev.Mods&ui.Ctrl != 0 {
				m.modifiers |= herdrModCtrl
			}
			if ev.Mods&ui.Alt != 0 {
				m.modifiers |= herdrModAlt
			}
			conn.mouse("down", button, col, row, m.modifiers)
			return
		}
		if m.held == button {
			if col != m.col || row != m.row {
				conn.mouse("drag", button, col, row, m.modifiers)
			}
			conn.mouse("up", button, col, row, m.modifiers)
			m.held = ""
		}
	})

	view.OnPointerMove(func(x, y float32) {
		col, row, ok := cell(x, y)
		if !ok {
			return
		}
		conn.pointAt(col, row) // where the wheel scrolls
		if m.held == "" {
			return
		}
		if col != m.col || row != m.row {
			m.col, m.row = col, row
			conn.mouse("drag", m.held, col, row, m.modifiers)
		}
	})
	view.OnPointer(func(ev ui.PointerEvent) {
		// Let go outside the terminal, which observes no release there.
		if ev.Kind == ui.PointerMove && ev.Button < 0 && m.held != "" {
			conn.mouse("up", m.held, m.col, m.row, m.modifiers)
			m.held = ""
		}
	})
}

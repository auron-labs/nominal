package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/auron-labs/mygo/framework/errorreport"
)

// herdrScreen is the terminal a herdrConn resizes to the size herdr's frames
// have.
type herdrScreen interface{ Resize(cols, rows int) }

// herdrConn shows a herdr pane in a terminal: it speaks the NDJSON of
// `herdr terminal session control` over a stream, turning its frames into the
// escape bytes the terminal reads and the terminal's input into messages.
type herdrConn struct {
	stream io.ReadWriteCloser
	in     *bufio.Reader
	// pending is the part of a frame the reader hasn't taken yet.
	pending []byte

	writeMu sync.Mutex
	// keys takes herdr's keybindings out of the input; nil sends all of it.
	keys *herdrInput

	mu     sync.Mutex
	screen herdrScreen
	cols   int
	rows   int
	reason string
	once   sync.Once
	// cellW and cellH are the view's cell size in device pixels, and point the
	// cell under the pointer, once it was over the view.
	cellW, cellH int
	point        *[2]int

	// mouseQueue keeps the pointer's messages in order without writing to the
	// stream on the main thread; done ends its sender.
	mouseQueue chan map[string]any
	done       chan struct{}
}

// openHerdrConn takes control of a herdr terminal at the given size.
func openHerdrConn(ctx context.Context, h herdrHost, terminalID string, cols, rows int) (*herdrConn, error) {
	s, err := h.stream(ctx, "terminal", "session", "control", terminalID, "--takeover",
		"--cols", strconv.Itoa(cols), "--rows", strconv.Itoa(rows))
	if err != nil {
		return nil, err
	}
	return newHerdrConn(s), nil
}

func newHerdrConn(s io.ReadWriteCloser) *herdrConn {
	c := &herdrConn{stream: s, in: bufio.NewReader(s), mouseQueue: make(chan map[string]any, 64), done: make(chan struct{})}
	go c.sendMouse()
	return c
}

func (c *herdrConn) sendMouse() {
	defer errorreport.RecoverAndRepanicWithTags("herdr.mouse", "herdr")
	for {
		select {
		case m := <-c.mouseQueue:
			_ = c.send(m) // a broken stream shows through the terminal ending
		case <-c.done:
			return
		}
	}
}

// mouse reports the pointer at a cell: action is "down", "drag" or "up". A
// stream too stalled to take it drops it rather than block the caller.
func (c *herdrConn) mouse(action, button string, col, row, modifiers int) {
	select {
	case c.mouseQueue <- map[string]any{"type": "terminal.mouse", "action": action, "button": button, "column": col, "row": row, "modifiers": modifiers}:
	default:
	}
}

// pointAt records the cell under the pointer, which the wheel scrolls at.
func (c *herdrConn) pointAt(col, row int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.point = &[2]int{col, row}
}

func (c *herdrConn) cellSize() (width, height int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cellW, c.cellH
}

// setScreen sets the terminal to resize, right after it is created.
func (c *herdrConn) setScreen(t herdrScreen) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.screen = t
	if c.cols > 0 {
		t.Resize(c.cols, c.rows)
	}
}

// closedReason is why herdr ended the stream, or "".
func (c *herdrConn) closedReason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reason
}

type herdrMessage struct {
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  string `json:"bytes"`
	Reason string `json:"reason"`
}

// Read returns the bytes of the next frames in order, and io.EOF once herdr
// closes the terminal. Before returning a frame of a new size it resizes the
// screen, so that the frame's bytes lay out at the size herdr drew them for.
func (c *herdrConn) Read(b []byte) (int, error) {
	for len(c.pending) == 0 {
		line, err := c.in.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return 0, err //nolint:wrapcheck // io.Reader contract
		}
		var m herdrMessage
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		switch m.Type {
		case "terminal.frame":
			data, err := base64.StdEncoding.DecodeString(m.Bytes)
			if err != nil {
				return 0, fmt.Errorf("read herdr frame: %w", err)
			}
			c.frameSize(m.Width, m.Height)
			c.pending = data
		case "terminal.closed":
			c.mu.Lock()
			c.reason = m.Reason
			c.mu.Unlock()
			return 0, io.EOF
		}
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *herdrConn) frameSize(cols, rows int) {
	c.mu.Lock()
	changed := cols > 0 && (cols != c.cols || rows != c.rows)
	if changed {
		c.cols, c.rows = cols, rows
	}
	screen := c.screen
	c.mu.Unlock()
	if changed && screen != nil {
		screen.Resize(cols, rows)
	}
}

func (c *herdrConn) send(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode herdr message: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.stream.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write to herdr: %w", err)
	}
	return nil
}

// Write takes the terminal's input.
func (c *herdrConn) Write(b []byte) (int, error) {
	out := b
	if c.keys != nil {
		out = c.keys.filter(b)
	}
	if len(out) > 0 {
		if err := c.input(out); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// input sends typed input to the pane.
func (c *herdrConn) input(b []byte) error {
	return c.send(map[string]any{"type": "terminal.input", "bytes": base64.StdEncoding.EncodeToString(b)})
}

// ResizePixels tells herdr the size the view fits and of its cells, for the
// programs that ask for the size in pixels.
func (c *herdrConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	c.mu.Lock()
	c.cellW, c.cellH = cellWidth, cellHeight
	c.mu.Unlock()
	return c.send(map[string]any{
		"type": "terminal.resize", "cols": cols, "rows": rows,
		"cell_width_px": cellWidth, "cell_height_px": cellHeight,
	})
}

// clear asks the pane's shell to clear the screen, as Ctrl+L does.
func (c *herdrConn) clear() { _ = c.input([]byte{0x0c}) }

// scroll scrolls the pane's view by rows, negative up, as the terminal's
// OnScroll gives it. It reports whether it did.
func (c *herdrConn) scroll(rows int) bool {
	direction := "down"
	if rows < 0 {
		direction, rows = "up", -rows
	}
	m := map[string]any{"type": "terminal.scroll", "direction": direction, "lines": rows}
	c.mu.Lock()
	if c.point != nil {
		m["column"], m["row"] = c.point[0], c.point[1]
	}
	c.mu.Unlock()
	return c.send(m) == nil
}

// Close gives the pane back to herdr and ends the stream.
func (c *herdrConn) Close() error {
	var err error
	c.once.Do(func() {
		close(c.done)
		_ = c.send(map[string]string{"type": "terminal.release"})
		err = c.stream.Close()
	})
	if err != nil {
		return fmt.Errorf("close herdr stream: %w", err)
	}
	return nil
}

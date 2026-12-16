package main

import (
	"io"
	"strings"
)

// OSC 133 is the shell integration's marking of a prompt and its commands:
// ESC ] 133 ; <letter> ..., ended by BEL or ESC \. C starts a command's
// output and D ends the command; A starts the next prompt.
const osc133Prefix = "133;"

// maxEditOSC bounds the edit OSC's payload: a path, with room to spare.
const maxEditOSC = 8192

type oscState int

const (
	oscGround  oscState = iota
	oscEscape           // after ESC
	oscPayload          // inside an OSC
	oscStop             // after ESC inside an OSC: \ ends it
)

// busyTap reads a shell's output and tells when a command runs, from its
// OSC 133 markers, and what `nominal edit` asks to open, from its OSC,
// without changing or copying the stream. A remote shell emits OSC 133 when
// it has shell integration.
type busyTap struct {
	r    io.Reader
	set  func(busy bool)
	edit func(target string)
	busy bool
	// state is the parser's, buf the OSC's payload while it may still be
	// one of those, and keep whether it may.
	state oscState
	buf   []byte
	keep  bool
}

// newBusyTap wraps r; set is called, on the goroutine that reads, whenever
// the shell starts or finishes a command, and edit with the target of each
// edit OSC. The end of r is not a command finishing, so it calls nothing.
func newBusyTap(r io.Reader, set func(busy bool), edit func(target string)) *busyTap {
	return &busyTap{r: r, set: set, edit: edit}
}

func (t *busyTap) Read(b []byte) (int, error) {
	n, err := t.r.Read(b)
	for _, c := range b[:n] {
		t.step(c)
	}
	return n, err //nolint:wrapcheck // io.Reader contract
}

// step advances the parser by one byte, so a sequence may span reads.
func (t *busyTap) step(c byte) {
	switch t.state {
	case oscStop:
		if c == '\\' {
			t.finish()
			t.state = oscGround
			return
		}
		t.state = oscEscape
		t.step(c)
	case oscGround, oscEscape:
		switch {
		case c == 0x1b:
			t.state = oscEscape
		case c == ']' && t.state == oscEscape:
			t.state, t.buf, t.keep = oscPayload, t.buf[:0], true
		default:
			t.state = oscGround
		}
	case oscPayload:
		switch {
		case c == 0x07:
			t.finish()
			t.state = oscGround
		case c == 0x1b:
			t.state = oscStop
		case t.keep:
			t.buf = append(t.buf, c)
			t.keep = t.wanted()
		}
	}
}

// wanted reports whether the payload so far may still be one the tap reads,
// and runs an OSC 133 command as soon as its letter arrives.
func (t *busyTap) wanted() bool {
	p := string(t.buf)
	switch {
	case strings.HasPrefix(osc133Prefix, p) || strings.HasPrefix(editOSCPrefix, p):
		return true
	case len(p) == len(osc133Prefix)+1 && strings.HasPrefix(p, osc133Prefix):
		t.command(p[len(osc133Prefix)])
		return false
	}
	return strings.HasPrefix(p, editOSCPrefix) && len(p) <= maxEditOSC
}

// finish ends an OSC: an edit OSC kept whole goes to edit.
func (t *busyTap) finish() {
	if t.keep && t.edit != nil {
		if target, ok := strings.CutPrefix(string(t.buf), editOSCPrefix); ok {
			t.edit(target)
		}
	}
	t.keep = false
}

func (t *busyTap) command(letter byte) {
	switch letter {
	case 'C':
		t.mark(true)
	case 'D', 'A':
		t.mark(false)
	}
}

func (t *busyTap) mark(busy bool) {
	if busy != t.busy {
		t.busy = busy
		t.set(busy)
	}
}

package main

import "io"

// OSC 133 is the shell integration's marking of a prompt and its commands:
// ESC ] 133 ; <letter> ..., ended by BEL or ESC \. C starts a command's
// output and D ends the command; A starts the next prompt.
const osc133Prefix = "133;"

type oscState int

const (
	oscGround  oscState = iota
	oscEscape           // after ESC
	oscPayload          // inside an OSC, still matching osc133Prefix and the letter
	oscIgnore           // inside an OSC that is not needed any more
	oscStop             // after ESC inside an OSC: \ ends it
)

// busyTap reads a shell's output and tells when a command runs, from its
// OSC 133 markers, without changing or copying the stream. A remote shell
// emits them when it has shell integration.
type busyTap struct {
	r     io.Reader
	set   func(busy bool)
	busy  bool
	state oscState
	// n is how many bytes of the OSC's payload were seen.
	n int
}

// newBusyTap wraps r; set is called, on the goroutine that reads, whenever
// the shell starts or finishes a command. The end of r is not a command
// finishing, so it calls nothing.
func newBusyTap(r io.Reader, set func(busy bool)) *busyTap {
	return &busyTap{r: r, set: set}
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
			t.state, t.n = oscPayload, 0
		default:
			t.state = oscGround
		}
	case oscPayload, oscIgnore:
		switch {
		case c == 0x07:
			t.state = oscGround
		case c == 0x1b:
			t.state = oscStop
		case t.state == oscIgnore:
		case t.n < len(osc133Prefix):
			if c != osc133Prefix[t.n] {
				t.state = oscIgnore
			}
			t.n++
		default:
			t.command(c)
			t.state = oscIgnore
		}
	}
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

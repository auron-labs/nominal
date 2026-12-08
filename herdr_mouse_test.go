package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

// terminalStream is a herdr terminal that sends one frame, stays open and
// records what is written to it.
type terminalStream struct {
	out *io.PipeReader
	in  *io.PipeWriter

	mu      sync.Mutex
	written bytes.Buffer
}

func newTerminalStream() *terminalStream {
	r, w := io.Pipe()
	s := &terminalStream{out: r, in: w}
	go func() { _, _ = io.WriteString(w, frame(80, 24, "ready")) }()
	return s
}

func (s *terminalStream) Read(b []byte) (int, error) { return s.out.Read(b) } //nolint:wrapcheck // test double
func (s *terminalStream) Close() error               { return s.in.Close() }  //nolint:wrapcheck // test double
func (s *terminalStream) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.written.Write(b) //nolint:wrapcheck // test double
}

// messages are the written messages of a type.
func (s *terminalStream) messages(kind string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(s.written.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["type"] == kind {
			out = append(out, m)
		}
	}
	return out
}

// shownHerdrPane is the shown pane of the fixture's project, connected to a
// recording stream and laid out.
func shownHerdrPane(t *testing.T) (*app, *ui.Tester, *pane, *terminalStream) {
	t.Helper()
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	var mu sync.Mutex
	var streams []*terminalStream
	f.open = func() io.ReadWriteCloser {
		mu.Lock()
		defer mu.Unlock()
		streams = append(streams, newTerminalStream())
		return streams[len(streams)-1]
	}
	a.syncHerdr("local")
	pn := s.activeTab().active()
	waitFor(t, tt, func() bool {
		if pn.herdr == nil {
			return false
		}
		w, _ := pn.herdr.cellSize()
		return w > 0
	})
	return a, tt, pn, pn.herdr.stream.(*terminalStream) //nolint:forcetypeassert // the fake's
}

func TestHerdrPaneTakesClicksAndDrags(t *testing.T) {
	_, tt, _, stream := shownHerdrPane(t)
	actions := func() []string {
		msgs := stream.messages("terminal.mouse")
		out := make([]string, 0, len(msgs))
		for _, m := range msgs {
			out = append(out, m["action"].(string)) //nolint:forcetypeassert // the app's own message
		}
		return out
	}

	tt.ClickAt(ui.Point{X: 600, Y: 300})
	waitFor(t, tt, func() bool { return len(actions()) == 2 })
	if got := strings.Join(actions(), " "); got != "down up" {
		t.Fatalf("a click sent %q", got)
	}
	first := stream.messages("terminal.mouse")[0]

	tt.Press(ui.Point{X: 700, Y: 360}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 760, Y: 360})
	tt.Frame()
	tt.Release(ui.Point{X: 760, Y: 360})
	waitFor(t, tt, func() bool { return len(actions()) >= 5 })
	if got := strings.Join(actions()[2:], " "); got != "down drag up" {
		t.Fatalf("a drag sent %q", got)
	}
	msgs := stream.messages("terminal.mouse")
	down, up := msgs[2], msgs[4]
	column := func(m map[string]any, key string) float64 { return m[key].(float64) } //nolint:forcetypeassert // the app's own message
	if column(down, "column") <= column(first, "column") || column(down, "row") <= column(first, "row") || column(up, "column") <= column(down, "column") {
		t.Fatalf("cells do not follow the pointer: %v %v %v", first, down, up)
	}

	before := len(actions())
	tt.Press(ui.Point{X: 600, Y: 300}, ui.Shift)
	tt.Release(ui.Point{X: 600, Y: 300})
	tt.PressButton(ui.Point{X: 600, Y: 300}, 1, 1)
	tt.ReleaseButton(ui.Point{X: 600, Y: 300}, 1)
	tt.Frame()
	if len(actions()) != before {
		t.Fatalf("Shift and the right button reached herdr: %v", actions()[before:])
	}
}

func TestHerdrKeybindingsActOnTheShownPane(t *testing.T) {
	a, tt, pn, stream := shownHerdrPane(t)
	f := a.herdr["local"].host.(*fakeHerdr) //nolint:forcetypeassert // the fake's
	press := func(keys ...string) {
		for _, k := range keys {
			pn.term.Send([]byte(k))
		}
	}

	press("\x02", "T")
	waitFor(t, tt, func() bool { return a.questionOpen })
	tt.Frame()
	tt.Type("-logs")
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return len(f.called("tab", "rename")) == 1 })
	if got := f.called("tab", "rename")[0]; !strings.HasSuffix(got[len(got)-1], "-logs") {
		t.Fatalf("renamed with %v", got)
	}

	// The keys themselves, as the focused terminal encodes them.
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyB)
	waitFor(t, tt, func() bool { return pn.prefixed })
	tt.Type("v")
	waitFor(t, tt, func() bool { return a.selected.activeTab().panes[0].herdrPane == "w6W:p8" })
	if got := f.called("pane", "split"); len(got) != 1 || !slices.Contains(got[0], "right") {
		t.Fatalf("split with %v", got)
	}
	if msgs := stream.messages("terminal.input"); len(msgs) != 0 {
		t.Fatalf("keybindings reached the pane: %v", msgs)
	}
}

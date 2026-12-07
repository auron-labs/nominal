package main

import (
	"context"
	"strings"
	"sync"
)

// fakeTools answers the programs the app runs at a place: by the script
// for sh, else by program, and errHerdrMissing for any it has no answer for.
type fakeTools struct {
	mu    sync.Mutex
	out   map[string]string
	calls [][]string
}

func (f *fakeTools) run(_ context.Context, _ string, argv ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, argv)
	key := argv[0]
	if key == "sh" {
		switch script := argv[len(argv)-1]; {
		case strings.Contains(script, "pitchfork"):
			key = "pitchfork-project"
		case strings.Contains(script, "ss -Hltnp"):
			key = "ports"
		}
	}
	out, ok := f.out[key]
	if !ok {
		return nil, errHerdrMissing
	}
	return []byte(out), nil
}

func withTools(a *app, f *fakeTools) {
	a.tools = func(place) (toolRunner, bool) { return f.run, true }
}

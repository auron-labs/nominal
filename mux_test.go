package main

import (
	"context"
	"errors"
	"io"
	"nominal/locales"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

func TestParseMuxList(t *testing.T) {
	items, err := parseMuxList(kindTmux, []byte("0\t/home/dev\nmy work\t/srv/app\n"))
	if err != nil || len(items) != 2 || items[1] != (muxItem{id: "my work", title: "my work", dir: "/srv/app"}) {
		t.Errorf("tmux: %+v, %v", items, err)
	}

	zellij := "calm-river [Created 2m ago] (current)\nold-one [Created 3days ago] (EXITED - attach to resurrect)\napi [Created 10s ago]\n"
	items, err = parseMuxList(kindZellij, []byte(zellij))
	if err != nil || len(items) != 2 || items[0].id != "calm-river" || items[1].id != "api" {
		t.Errorf("zellij: %+v, %v", items, err)
	}
	if items, _ := parseMuxList(kindZellij, []byte("No active zellij sessions found.\n")); len(items) != 0 {
		t.Errorf("zellij without sessions: %+v", items)
	}
}

func TestMuxNoneAndNames(t *testing.T) {
	if !muxNone(&herdrError{Message: "no server running on /tmp/tmux-1000/default"}) ||
		!muxNone(&herdrError{Message: "error connecting to /tmp/tmux-1000/default (No such file or directory)"}) ||
		muxNone(errHerdrMissing) || muxNone(&herdrError{Message: "permission denied"}) {
		t.Error("muxNone misread a failure")
	}
	taken := []string{"app", "app-2"}
	if got := muxName("/home/dev/src/app", taken); got != "app-3" {
		t.Errorf("name = %q", got)
	}
	if got := muxName("/home/dev/my app.v2", nil); got != "my-app-v2" {
		t.Errorf("name = %q", got)
	}
}

func TestFindMuxOnHost(t *testing.T) {
	f := &fakeMux{detect: "/usr/bin/tmux\n/home/dev/.local/bin/herdr-core\n"}
	found, err := findMux(context.Background(), f, "")
	if err != nil || !slices.Equal(found, []string{kindTmux, kindHerdrCore}) {
		t.Fatalf("found %v, %v", found, err)
	}
	if call := f.calls[0]; call[0] != "-c" || call[1] != muxDetectScript {
		t.Fatalf("ran %v", call)
	}
}

func hideSystemPrograms(t *testing.T) {
	t.Helper()
	dirs := systemProgramDirs
	systemProgramDirs = nil
	t.Cleanup(func() { systemProgramDirs = dirs })
}

func TestNewSessionOffersInstalledMux(t *testing.T) {
	bin := t.TempDir()
	name := "tmux"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // an executable test program
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	hideSystemPrograms(t)
	a, tt := newTestApp(t)
	a.openNewSession()
	waitFor(t, tt, func() bool { return a.muxFound["local"] != nil })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, "tmux"); !ok {
		t.Fatal("installed tmux is not offered")
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, "zellij"); ok {
		t.Fatal("zellij is offered without being installed")
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, "herdr"); ok && runtime.GOOS != "windows" {
		t.Fatal("herdr is offered without being installed")
	}
}

func TestMuxTabsFollowSessions(t *testing.T) {
	// No tmux to attach with: the tabs' terminals fail to start rather than
	// reach a real tmux server.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	hideSystemPrograms(t)
	a, tt := newTestApp(t)
	f := &fakeMux{}
	a.programHosts = func(place, string) herdrHost { return f }

	// Nothing open in tmux: the session starts one in its folder.
	s := a.openSession(place{kind: placeLocal}, kindTmux, "~/src/app")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	if created := f.called("new-session"); len(created) != 1 || created[0][len(created[0])-1] != "/home/dev/src/app" {
		t.Fatalf("created %v", created)
	}
	if got := tabLabels(a, s); !slices.Equal(got, []string{"0"}) {
		t.Fatalf("tabs = %v", got)
	}
	waitFor(t, tt, func() bool { return s.tabs[0].panes[0].status == statusFailed })
	if got := s.tabs[0].panes[0].failure; !strings.Contains(got, "tmux") {
		t.Fatalf("failure = %q", got)
	}

	// Sessions opened elsewhere become tabs; the shown one keeps its pane.
	kept := s.tabs[0].panes[0]
	f.set("0\t/home/dev/src/app\nbuild\t/srv\n")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if s.tabs[0].panes[0] != kept || s.tabs[1].panes[0].muxID != "build" || s.tabs[1].panes[0].dir != "/srv" {
		t.Fatalf("tabs = %v", tabLabels(a, s))
	}

	// Closing a tab asks, then ends its tmux session.
	a.closeTab(s, s.tabs[1])
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return len(f.called("kill-session")) == 1 })
	if kill := f.called("kill-session")[0]; !slices.Equal(kill, []string{"kill-session", "-t", "=build"}) {
		t.Fatalf("killed %v", kill)
	}

	// A session that ends elsewhere takes its tab with it; closing the
	// sidebar session leaves tmux running.
	f.set("build\t/srv\n")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 && s.tabs[0].panes[0].muxID == "build" })
	if !kept.closed {
		t.Fatal("the gone session's pane is still open")
	}
	a.closeSession(s)
	if len(f.called("kill-session")) != 1 || a.mux[kindTmux+"@local"] != nil {
		t.Fatal("closing the session ended tmux sessions or kept listing")
	}
}

func TestMuxEmptyWaitsForTheStartedSession(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeMux{started: make(chan struct{})}
	a.programHosts = func(place, string) herdrHost { return f }

	// While the first session starts, there is nothing to click that would
	// start another.
	s := a.openSession(place{kind: placeLocal}, kindTmux, "~")
	waitFor(t, tt, func() bool { return a.mux[muxKey(s)].loaded })
	tt.Frame()
	if tt.HasText(locales.MuxNone(kindTmux, s.place.label())) || !tt.HasText(locales.MuxStarting(kindTmux)) {
		t.Fatal("the empty state offers to start a session while one starts")
	}
	close(f.started)
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	if created := f.called("new-session"); len(created) != 1 {
		t.Fatalf("created %d sessions", len(created))
	}
}

// fakeMux answers multiplexer commands with canned output and records them.
type fakeMux struct {
	mu     sync.Mutex
	list   string
	detect string
	calls  [][]string
	// started, when set, holds new-session until it is closed.
	started chan struct{}
	// short is zellij's short list, panes its list-panes, and events the
	// stream of `zellij events`, which fails when there is none.
	short, panes string
	events       io.ReadWriteCloser
}

func (f *fakeMux) set(list string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = list
}

func (f *fakeMux) run(_ context.Context, args ...string) ([]byte, error) {
	if args[0] == "new-session" && f.started != nil {
		<-f.started
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	switch args[0] {
	case "-c":
		return []byte(f.detect), nil
	case "--session":
		return []byte(f.panes), nil
	case "attach":
		return nil, nil
	case "list-sessions":
		if args[1] == "--short" {
			return []byte(f.short), nil
		}
		if f.list == "" {
			return nil, &herdrError{Message: "no server running on /tmp/tmux-1000/default"}
		}
		return []byte(f.list), nil
	case "new-session":
		f.list = "0\t" + args[len(args)-1] + "\n"
		return []byte("0\n"), nil
	case "kill-session":
		return nil, nil
	}
	return nil, errors.New("unexpected " + strings.Join(args, " "))
}

func (f *fakeMux) called(verb string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if c[0] == verb {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeMux) stream(context.Context, ...string) (io.ReadWriteCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events == nil {
		return nil, errors.New("no stream")
	}
	return f.events, nil
}
func (f *fakeMux) startServer(context.Context) error    { return nil }
func (f *fakeMux) home(context.Context) (string, error) { return "/home/dev", nil }
func (f *fakeMux) release()                             {}

func TestMuxAttachArgsShowHistoryOnlyForHerdrCore(t *testing.T) {
	if got := strings.Join(muxAttachArgs(kindHerdrCore, "t7", 500), " "); got != "attach --history 500 t7" {
		t.Fatalf("herdr-core: %q", got)
	}
	if got := strings.Join(muxAttachArgs(kindZellij, "api", 500), " "); got != "attach api" {
		t.Fatalf("zellij: %q", got)
	}
}

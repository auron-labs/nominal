package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHerdrCoreTabsFollowEvents(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	mp := a.mux[muxKey(s)]

	f.add("/home/dev/src/foo", "t1")
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })

	f.exec("t2", "claude")
	f.report("t2", "working")
	waitFor(t, tt, func() bool { return a.agentWorking(s.tabs[1].panes[0]) })

	// Changes without events show once the core says events were missed.
	f.mu.Lock()
	f.terms = append(f.terms[:1], coreTerminal{Address: "t9", Cwd: "/home/dev/src/foo", Labels: map[string]string{coreWorkspaceLabel: "t1"}})
	f.mu.Unlock()
	f.resync()
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 && s.tabs[1].panes[0].muxID == "t9" })
	if a.agentWorking(s.tabs[1].panes[0]) {
		t.Fatal("the agent of a terminal that is gone still works")
	}

	// A lost stream shows its error and keeps the tabs; asking again
	// subscribes anew and the error goes.
	f.drop()
	waitFor(t, tt, func() bool { return mp.err != nil })
	if len(s.tabs) != 2 {
		t.Fatalf("tabs after the loss: %v", tabLabels(a, s))
	}
	f.add("/home/dev/src/foo", "t1")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return mp.err == nil && len(s.tabs) == 3 })
}

func TestStreamHerdrCoreEndsWhenSilent(t *testing.T) {
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	var emitted int
	start := time.Now()
	err := streamHerdrCore(context.Background(), f, 100*time.Millisecond, "/home/dev", newCoreRepos(), &coreDoc{}, func([]muxItem, []muxWorkspace) { emitted++ })
	if err == nil || !strings.Contains(err.Error(), "stopped sending") || emitted != 1 || time.Since(start) < 100*time.Millisecond {
		t.Fatalf("err = %v after %v, emitted %d", err, time.Since(start), emitted)
	}
}

func TestCoreFeedSkipsEventsTheSnapshotHas(t *testing.T) {
	f := coreFeed{terms: []coreTerminal{{Address: "t1", Title: "a"}}}
	note := func(raw string) coreNote {
		var n coreNote
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if !f.apply(note(`{"method":"missed","params":{"seq":10,"terminals":[{"address":"t1","title":"b"},{"address":"t2","state":"finished"}]}}`)) || len(f.terms) != 1 {
		t.Fatalf("terminals = %+v", f.terms)
	}
	if f.apply(note(`{"method":"event","params":{"type":"title","terminal":"t1","seq":9,"data":{"title":"old"}}}`)) || f.terms[0].Title != "b" {
		t.Fatal("an event the snapshot has was applied")
	}
	if !f.apply(note(`{"method":"event","params":{"type":"title","terminal":"t1","seq":11,"data":{"title":"c"}}}`)) || f.terms[0].Title != "c" {
		t.Fatal("a newer event was dropped")
	}
	if f.apply(note(`{"method":"heartbeat","params":{"seq":12}}`)) {
		t.Fatal("a heartbeat changed the terminals")
	}
}

func TestCoreTerminalStaysWhereItsShellIs(t *testing.T) {
	f := coreFeed{terms: []coreTerminal{{Address: "t1", Foreground: &coreForeground{Name: "zsh", Cwd: "/home/dev/app"}}}}
	f.rememberShells()
	note := func(raw string) coreNote {
		var n coreNote
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	dir := func() string {
		items, _ := buildHerdrCore(context.Background(), &fakeCore{}, "/home/dev", newCoreRepos(), coreLayout{}, f.terms)
		return items[0].dir
	}

	// A program that works in a temporary folder does not move the terminal.
	f.apply(note(`{"method":"event","params":{"type":"foreground","terminal":"t1","seq":1,"data":{"name":"topgrade","cwd":"/tmp/.tmpAbC"}}}`))
	if got := dir(); got != "/home/dev/app" {
		t.Fatalf("dir = %q while a program is in front", got)
	}
	f.apply(note(`{"method":"missed","params":{"seq":5,"terminals":[{"address":"t1","foreground":{"name":"topgrade","cwd":"/tmp/.tmpAbC"}}]}}`))
	if got := dir(); got != "/home/dev/app" {
		t.Fatalf("dir = %q after a snapshot", got)
	}

	// The shell going elsewhere does.
	f.apply(note(`{"method":"event","params":{"type":"foreground","terminal":"t1","seq":6,"data":{"name":"zsh","cwd":"/home/dev/api"}}}`))
	if got := dir(); got != "/home/dev/api" {
		t.Fatalf("dir = %q after cd", got)
	}
}

func TestHerdrCoreTabReconnectsAfterLoss(t *testing.T) {
	// No herdr-core to attach with: the terminals fail to start, so a tab
	// that is attached again shows failed rather than connecting.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 && s.tabs[0].panes[0].status == statusFailed })
	p := s.tabs[0].panes[0]

	f.lose("t1")
	waitFor(t, tt, func() bool { return p.lost && p.status == statusConnecting })
	if len(s.tabs) != 1 || statusLabel(p) != "Reconnecting…" {
		t.Fatalf("tabs %v, status %q", tabLabels(a, s), statusLabel(p))
	}

	f.recover("t1")
	waitFor(t, tt, func() bool { return !p.lost && p.status == statusFailed })
	if s.tabs[0].panes[0] != p {
		t.Fatal("the tab was replaced")
	}
}

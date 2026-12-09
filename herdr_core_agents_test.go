package main

import (
	"slices"
	"testing"
)

func TestHerdrCoreAgents(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	a.notifyHold = testHold
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	f.exec("t1", "claude")
	f.report("t1", "blocked")
	f.add("/home/dev/src/foo", "t1") // a shell that still holds a program's last report
	f.report("t2", "blocked")
	a.programHosts = func(place, string) herdrHost { return f }
	var notes []string
	a.notify = func(_, body string, _ func()) { notes = append(notes, body) }

	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	tt.Frame()
	const waiting = "foo · claude · Claude Code · waiting for you"
	if !hasButton(tt, waiting) {
		t.Fatalf("the agent list lacks the blocked terminal")
	}
	if n := len(slices.DeleteFunc(a.projectPanes(), func(pp projectPane) bool { return pp.agent == nil })); n != 1 {
		t.Fatalf("%d agents listed; the stale report under a shell must be ignored", n)
	}
	if len(notes) != 0 {
		t.Fatalf("the first listing notified: %v", notes)
	}

	setState := func(state string) {
		f.report("t1", state)
		a.pollMuxNow(s)
		want := map[string]agentStatus{"working": agentWorking, "blocked": agentBlocked, "error": agentBlocked}[state]
		waitFor(t, tt, func() bool { return a.paneAgent(s.tabs[0].panes[0]).AgentStatus == want })
		settle(a, tt)
	}
	setState("working")
	if !a.paneBusy(s.tabs[0].panes[0]) {
		t.Fatal("a working agent does not make its tab busy")
	}
	a.closeTab(s, s.tabs[0])
	if !a.closeOpen {
		t.Fatal("no question for a working agent")
	}
	a.closeOpen = false

	setState("blocked")
	setState("blocked")
	if len(notes) != 1 || notes[0] != "foo · "+(place{kind: placeLocal}).label()+" · waiting for you" {
		t.Fatalf("notifications = %q", notes)
	}
	setState("working")
	setState("error")
	if len(notes) != 2 {
		t.Fatalf("an error did not count as waiting: %q", notes)
	}
	tt.Frame()
	if !hasButton(tt, waiting) {
		t.Fatal("an errored agent is not listed as waiting")
	}
}

func TestHerdrCoreCommandFinishes(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	a.commandNotice, a.notifyHold = 0, testHold
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/bar", "")
	a.programHosts = func(place, string) herdrHost { return f }
	var notes []string
	var show func()
	a.notify = func(title, body string, c func()) { notes, show = append(notes, title+": "+body), c }

	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return s.workspace == "t1" && len(s.tabs) == 1 })
	mp := a.mux[muxKey(s)]

	// A command in another workspace shows as running, and its end is told of.
	f.exec("t2", "cargo")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return coreAgentsStatus(mp, "t2") == agentRunning })
	f.cd("t2", "/home/dev/src/bar")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return len(notes) == 1 })
	if notes[0] != "cargo: bar · "+(place{kind: placeLocal}).label()+" · finished" || coreAgentsStatus(mp, "t2") != agentIdle {
		t.Fatalf("notes %q", notes)
	}
	show()
	if s.workspace != "t2" {
		t.Fatalf("showing %q", s.workspace)
	}

	// A command in view, and an agent, are not told of; the shown tab is busy.
	f.exec("t2", "vim")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return a.paneRunning(s.tabs[0].panes[0]) })
	if !a.paneBusy(s.tabs[0].panes[0]) {
		t.Fatal("a running command does not make its tab busy")
	}
	f.cd("t2", "/home/dev/src/bar")
	f.exec("t1", "claude")
	f.report("t1", "working")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return !a.paneRunning(s.tabs[0].panes[0]) })
	f.cd("t1", "/home/dev/src/foo")
	a.pollMuxNow(s)
	settle(a, tt)
	if len(notes) != 1 {
		t.Fatalf("notes %q", notes)
	}
}

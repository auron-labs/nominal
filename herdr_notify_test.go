package main

import (
	"slices"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

// testHold is the notification hold the tests run with.
const testHold = 20 * time.Millisecond

// settle lets the notifications held back be posted.
func settle(a *app, tt *ui.Tester) {
	time.Sleep(5 * a.notifyHold)
	tt.Frame()
}

// finishApp is the fixture's herdr session with the working agent in its
// first tab, which a test then shows or hides.
func finishApp(t *testing.T) (a *app, tt *ui.Tester, s *session, notes *[]string, finish func()) {
	a, tt, _, s = herdrFixtureApp(t, "~/src/app")
	a.notifyHold = testHold
	notes = new([]string)
	a.notify = func(title, _ string, _ func()) { *notes = append(*notes, title) }
	snap := a.herdr["local"].snap
	snap.Agents[0].AgentStatus = agentWorking
	a.syncHerdr("local")
	tt.Frame()
	finish = func() {
		snap.Agents[0].AgentStatus = agentIdle
		a.syncHerdr("local")
		settle(a, tt)
	}
	return a, tt, s, notes, finish
}

func TestFinishedAgentNotifiesUnlessShownInFocusedWindow(t *testing.T) {
	_, _, s, notes, finish := finishApp(t)
	s.active = 1 // the agent's tab is in the background
	finish()
	if len(*notes) != 1 {
		t.Fatalf("a background tab's finished agent posted %v", *notes)
	}

	_, _, s, notes, finish = finishApp(t)
	s.active = 0
	finish()
	if len(*notes) != 0 {
		t.Fatalf("the shown tab's finished agent posted %v", *notes)
	}

	a, _, s, notes, finish := finishApp(t)
	s.active = 0
	a.focused = func() bool { return false }
	finish()
	if len(*notes) != 1 {
		t.Fatalf("an unfocused window's shown agent posted %v", *notes)
	}
}

func TestWaitingAgentNotifiesInTheShownTab(t *testing.T) {
	a, tt, s, notes, _ := finishApp(t)
	s.active = 0
	a.herdr["local"].snap.Agents[0].AgentStatus = agentBlocked
	a.syncHerdr("local")
	settle(a, tt)
	if len(*notes) != 1 {
		t.Fatalf("a waiting agent in the shown tab posted %v", *notes)
	}
}

func TestFinishedNotificationHasItsOwnSwitch(t *testing.T) {
	a, _, s, notes, finish := finishApp(t)
	s.active = 1
	a.prefs.Update(func(p *preferences) { p.HerdrNotifyDone = false })
	finish()
	if len(*notes) != 0 {
		t.Fatalf("posted with finished notifications off: %v", *notes)
	}
}

func TestFlappingStatusPostsNothing(t *testing.T) {
	a, tt, s, notes, _ := finishApp(t)
	s.active = 1
	agent := &a.herdr["local"].snap.Agents[0]
	for _, st := range []agentStatus{agentBlocked, agentWorking, agentIdle, agentWorking} {
		agent.AgentStatus = st
		a.syncHerdr("local")
	}
	settle(a, tt)
	if len(*notes) != 0 {
		t.Fatalf("a status that settled on working posted %v", *notes)
	}

	agent.AgentStatus = agentBlocked
	a.syncHerdr("local")
	agent.AgentStatus = agentWorking
	a.syncHerdr("local")
	agent.AgentStatus = agentIdle
	a.syncHerdr("local")
	settle(a, tt)
	if len(*notes) != 1 {
		t.Fatalf("the newest transition posted %v", *notes)
	}
}

func TestMutedSessionAndTabPostNothing(t *testing.T) {
	a, tt, s, notes, finish := finishApp(t)
	s.active = 1
	a.toggleSessionMute(s)
	finish()
	if len(*notes) != 0 {
		t.Fatalf("a muted session posted %v", *notes)
	}
	if got := a.paneAgent(s.tabs[0].panes[0]).AgentStatus; got != agentIdle {
		t.Fatalf("the agent's state stopped following: %v", got)
	}
	a.toggleSessionMute(s)

	a.toggleTabMute(s, s.tabs[0])
	agent := &a.herdr["local"].snap.Agents[0]
	agent.AgentStatus = agentBlocked
	a.syncHerdr("local")
	settle(a, tt)
	if len(*notes) != 0 {
		t.Fatalf("a muted tab posted %v", *notes)
	}
	if !a.projectPanes()[0].blocked() {
		t.Fatal("the agent list stopped following the muted tab")
	}
}

func TestMutesSurviveARestart(t *testing.T) {
	a, tt, _, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	a.toggleSessionMute(s)
	a.toggleTabMute(s, s.tabs[1])
	key := paneKey(s.tabs[1].panes[0])
	if err := a.saveSessionsNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := a.store.sessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || !saved[0].Muted || !slices.Equal(saved[0].MutedPanes, []string{key}) {
		t.Fatalf("saved = %+v", saved)
	}

	a.sessions, a.selected = nil, nil
	a.restoreSessions(saved)
	tt.Frame()
	if r := a.sessions[0]; !r.muted || !r.mutedPanes[key] {
		t.Fatalf("restored muted = %v, panes %v", r.muted, r.mutedPanes)
	}
}

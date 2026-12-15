package main

import (
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

// agentRows are the states the sidebar's agent rows show, top down.
func agentRows(tt *ui.Tester) []string {
	var states []string
	for _, in := range tt.AccessAll() {
		if in.Role != ui.RoleButton || !strings.Contains(in.Name, " · ") {
			continue
		}
		for _, st := range []string{"waiting for you", "working", "done", "idle"} {
			if strings.HasSuffix(in.Name, " · "+st) {
				states = append(states, st)
			}
		}
	}
	return states
}

func TestAgentListPutsAttentionFirst(t *testing.T) {
	a, tt, _, _ := attentionApp(t) // t3code waits, ubiquity works
	snap := a.herdr["local"].snap
	snap.Agents[0].AgentStatus = agentWorking
	snap.Agents[1].AgentStatus = agentBlocked
	a.syncHerdr("local")
	tt.Frame()
	if got := strings.Join(agentRows(tt), ","); got != "waiting for you,working" {
		t.Fatalf("rows = %s", got)
	}

	snap.Agents[0].AgentStatus = agentIdle
	snap.Agents[1].AgentStatus = agentDone
	a.syncHerdr("local")
	tt.Frame()
	if got := strings.Join(agentRows(tt), ","); got != "done,idle" {
		t.Fatalf("rows = %s", got)
	}
}

func TestUnreadClearsAfterBeingShownFocused(t *testing.T) {
	a, tt, s, _, finish := finishApp(t)
	a.readHold = 150 * time.Millisecond
	s.active = 1
	finish()
	key := paneKey(s.tabs[0].panes[0])
	if !a.unread(s, key) || a.herdr["local"].attention.alerts[key] != 1 {
		t.Fatalf("unread = %v, alerts = %d after finishing out of view", a.unread(s, key), a.herdr["local"].attention.alerts[key])
	}

	// Passing over the tab doesn't count.
	a.selectTab(s, 0)
	tt.Frame()
	a.selectTab(s, 1)
	tt.Frame()
	time.Sleep(2 * a.readHold)
	tt.Frame()
	if !a.unread(s, key) || a.herdr["local"].attention.alerts[key] != 1 {
		t.Fatal("a brief visit cleared the unread mark")
	}

	// Shown in an unfocused window doesn't either.
	a.focused = func() bool { return false }
	a.changed()
	a.selectTab(s, 0)
	tt.Frame()
	time.Sleep(2 * a.readHold)
	tt.Frame()
	if !a.unread(s, key) {
		t.Fatal("an unfocused window cleared the unread mark")
	}

	a.focused = func() bool { return true }
	a.changed()
	tt.Frame()
	if !a.unread(s, key) {
		t.Fatal("cleared at once")
	}
	time.Sleep(2 * a.readHold)
	tt.Frame()
	if a.unread(s, key) || a.herdr["local"].attention.alerts[key] != 0 {
		t.Fatalf("unread = %v, alerts = %d after a second in view", a.unread(s, key), a.herdr["local"].attention.alerts[key])
	}
}

func TestMutedAgentIsStillUnread(t *testing.T) {
	a, _, s, notes, finish := finishApp(t)
	s.active = 1
	a.toggleSessionMute(s)
	finish()
	if len(*notes) != 0 || !a.unread(s, paneKey(s.tabs[0].panes[0])) {
		t.Fatalf("notes = %v, unread = %v", *notes, a.unread(s, paneKey(s.tabs[0].panes[0])))
	}
}

func TestShownAgentIsNotUnread(t *testing.T) {
	a, _, s, _, finish := finishApp(t)
	s.active = 0
	finish()
	if a.unread(s, paneKey(s.tabs[0].panes[0])) {
		t.Fatal("an agent finishing in view is unread")
	}
}

func TestEmptyPaletteListsAgentsNeedingYouFirst(t *testing.T) {
	a, _, _, _ := attentionApp(t) // t3code waits, ubiquity works
	snap := a.herdr["local"].snap
	snap.Agents[0].AgentStatus = agentWorking
	snap.Agents[1].AgentStatus = agentBlocked
	a.syncHerdr("local")
	var working, blocked string
	for _, it := range a.paletteItems() {
		if it.agent == agentWorking {
			working = it.id
		}
		if it.agent == agentBlocked {
			blocked = it.id
		}
	}
	a.command.remember(blocked)
	a.command.remember(working) // the working one is the more recent
	a.openPalette()
	rows := flatRows(a.paletteSections())
	if len(rows) < 2 || rows[0].item.id != blocked || rows[1].item.id != working {
		t.Fatalf("rows = %+v", rows)
	}
}

// badgeRow is the sidebar row whose alert badge reads count: the name of the
// session or workspace before it, or "" when no badge does.
func badgeRow(tt *ui.Tester, count string) string {
	row := ""
	for _, text := range tt.Texts() {
		switch text {
		case kindHerdr, "app", "fix-login", "boat":
			row = text
		case "Agents": // the list under the sessions ends here
			return ""
		case count:
			return row
		}
	}
	return ""
}

func TestAlertBadgeIsOnTheAgentsWorkspace(t *testing.T) {
	a, tt, s, _, _ := finishApp(t)
	a.readHold = 150 * time.Millisecond
	snap := a.herdr["local"].snap
	// An agent in a workspace the session has no tabs for.
	snap.Agents = append(snap.Agents, herdrAgent{PaneID: "w94:p3", Agent: "codex", AgentStatus: agentWorking})
	a.syncHerdr("local")
	snap.Agents[1].AgentStatus = agentBlocked
	a.syncHerdr("local")
	settle(a, tt)
	if got := badgeRow(tt, "1"); got != "fix-login" {
		t.Fatalf("badge on %q, want fix-login", got)
	}

	a.showHerdrWorkspace(s, "w94")
	a.changed()
	tt.Frame()
	time.Sleep(2 * a.readHold)
	tt.Frame()
	if got := badgeRow(tt, "1"); got != "" {
		t.Fatalf("badge on %q after being shown", got)
	}
}

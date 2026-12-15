package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

// attentionApp is a herdr session on the fixture's project where the agent in
// the t3code pane waits for the user and another works in ubiquity.
func attentionApp(t *testing.T) (*app, *ui.Tester, *fakeHerdr, *session) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	snap := a.herdr["local"].snap
	snap.Agents[0].AgentStatus = agentBlocked
	snap.Agents = append(snap.Agents, herdrAgent{PaneID: "w6W:p6", Agent: "codex", AgentStatus: agentWorking})
	a.syncHerdr("local")
	tt.Frame()
	return a, tt, f, s
}

func hasButton(tt *ui.Tester, label string) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, label)
	return ok
}

func TestSidebarListsAgents(t *testing.T) {
	a, tt, _, s := attentionApp(t)
	const blocked = "app · t3code · Claude Code · waiting for you"
	if !hasButton(tt, blocked) || !hasButton(tt, "app · ubiquity · Codex · working") {
		t.Fatal("the list must name every agent's project, kind and state")
	}
	if s.active != 1 {
		t.Fatalf("setup: active = %d", s.active)
	}
	click(t, tt, blocked)
	if a.selected != s || s.active != 0 {
		t.Fatalf("click showed session %v, tab %d", a.selected == s, s.active)
	}

	a.prefs.Update(func(p *preferences) { p.HerdrShowAttention = false })
	tt.Frame()
	if hasButton(tt, blocked) {
		t.Fatal("the list shows with the preference off")
	}
}

func TestNotifiesWhenAgentStartsWaiting(t *testing.T) {
	a, tt, _, s := herdrFixtureApp(t, "~/src/app")
	a.notifyHold = testHold
	type note struct{ title, body string }
	var got []note
	var click func()
	a.notify = func(title, body string, c func()) { got, click = append(got, note{title, body}), c }
	snap := a.herdr["local"].snap
	setStatus := func(st agentStatus) {
		snap.Agents[0].AgentStatus = st
		a.syncHerdr("local")
		settle(a, tt)
	}

	setStatus(agentBlocked) // already waiting when the app first looks
	if len(got) != 0 {
		t.Fatalf("the first snapshot notified: %v", got)
	}
	setStatus(agentWorking)
	setStatus(agentBlocked)
	setStatus(agentBlocked)
	if len(got) != 1 || got[0].title != "Fix login" || !strings.HasPrefix(got[0].body, "app · ") || !strings.HasSuffix(got[0].body, " · waiting for you") {
		t.Fatalf("notifications = %v", got)
	}
	if n := a.herdr["local"].attention.alerts[paneKey(s.tabs[0].panes[0])]; n != 1 {
		t.Fatalf("the hidden tab has %d alerts", n)
	}

	s.active = 1
	click()
	if s.active != 0 {
		t.Fatal("clicking the notification did not show the pane")
	}

	a.prefs.Update(func(p *preferences) { p.HerdrNotify = false })
	setStatus(agentWorking)
	setStatus(agentBlocked)
	if len(got) != 1 {
		t.Fatal("notified with the preference off")
	}
	tt.Frame()
}

func TestAgentQueueHoldsStartsAtTheLimit(t *testing.T) {
	a, tt, f, s := attentionApp(t)
	a.prefs.Update(func(p *preferences) { p.HerdrAgentsPerHost = 1 })
	hp := a.herdr["local"]
	hp.snap.Agents[0].AgentStatus = agentWorking // one running, at the limit

	a.startAgent(s.place, "w6W:p6", "codex")
	a.syncHerdr("local")
	if n := len(f.called("agent", "start")); n != 0 {
		t.Fatalf("%d agents started at the limit", n)
	}
	if running, queued := a.queuedAgentOf(s.tabs[1].panes[0]); !queued || running != 2 {
		t.Fatalf("queued = %v with %d running", queued, running)
	}

	hp.snap.Agents[0].AgentStatus = agentIdle
	hp.snap.Agents[1].AgentStatus = agentIdle
	a.syncHerdr("local")
	waitFor(t, tt, func() bool { return len(f.called("agent", "start")) == 1 })
	args := f.called("agent", "start")[0]
	if !slices.Contains(args, "codex") || !slices.Contains(args, "w6W:p6") {
		t.Fatalf("agent start args = %v", args)
	}
	if _, queued := a.queuedAgentOf(s.tabs[1].panes[0]); queued {
		t.Fatal("still queued after starting")
	}
}

func TestNewTabStartsTheDefaultAgent(t *testing.T) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	a.prefs.Update(func(p *preferences) { p.HerdrDefaultAgent = "claude" })
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(f.called("agent", "start")) == 1 })
	args := f.called("agent", "start")[0]
	if !slices.Contains(args, "claude") || !slices.Contains(args, "w6W:p9") {
		t.Fatalf("agent start args = %v", args)
	}

	a.prefs.Update(func(p *preferences) { p.HerdrDefaultAgent = agentNone })
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(f.called("tab", "create")) == 2 })
	tt.Frame()
	if n := len(f.called("agent", "start")); n != 1 {
		t.Fatalf("%d agents started with none chosen", n)
	}
}

func TestClosingABusyTabAsks(t *testing.T) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	busy := s.tabs[0] // its agent is working

	a.closeTab(s, busy)
	tt.Frame()
	if !a.closeOpen {
		t.Fatal("no question for a working agent")
	}
	click(t, tt, "Cancel")
	if a.closeOpen || len(s.tabs) != 2 || len(f.called("pane", "close")) != 0 {
		t.Fatalf("Cancel closed the tab: open %v, tabs %d", a.closeOpen, len(s.tabs))
	}

	a.closeTab(s, busy)
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return len(f.called("pane", "close")) == 1 })

	a.prefs.Update(func(p *preferences) { p.WarnBusy = false })
	a.closeTab(s, s.tabs[0])
	if a.closeOpen {
		t.Fatal("asked with the warning off")
	}
}

func TestWorktreePath(t *testing.T) {
	for _, c := range []struct{ pattern, root, branch, want string }{
		{"~/.herdr/worktrees/{repo}", "/home/dev/src/app", "feat/x", "/home/dev/.herdr/worktrees/app/feat-x"},
		{"~/.herdr/worktrees", "/home/dev/src/app", "fix", "/home/dev/.herdr/worktrees/fix"},
		{"../{repo}.worktrees", "/home/dev/src/app", "feat/export", "/home/dev/src/app.worktrees/feat-export"},
		{"/srv/trees/{repo}", "/home/dev/app", "fix", "/srv/trees/app/fix"},
		{".wt", "/home/dev/app", "a/b/c", "/home/dev/app/.wt/a-b-c"},
	} {
		if got := worktreePath(c.pattern, c.root, "/home/dev", c.branch, false); got != c.want {
			t.Errorf("worktreePath(%q, %q, %q) = %q, want %q", c.pattern, c.root, c.branch, got, c.want)
		}
	}
}

func TestNewWorktreeSheetCreatesAtPatternPath(t *testing.T) {
	a, tt, f, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	if !a.canCreateWorktree(s) {
		t.Fatal("a git project must offer worktrees")
	}
	a.openWorktree(s)
	tt.Frame()
	click(t, tt, "Create")
	if !a.worktreeOpen || a.worktree.err == "" {
		t.Fatal("an empty branch was accepted")
	}
	fill(t, tt, "Branch name", "feat/export")
	click(t, tt, "Create")
	waitFor(t, tt, func() bool { return len(f.called("worktree", "create")) == 1 })
	args := f.called("worktree", "create")[0]
	want := []string{"--cwd", "/home/dev/src/app", "--branch", "feat/export", "--path", filepath.FromSlash("/home/dev/src/app.worktrees/feat-export")}
	if got := strings.Join(args[2:8], "\x00"); got != strings.Join(want, "\x00") {
		t.Fatalf("worktree create args = %v", args)
	}
	waitFor(t, tt, func() bool { return s.pendingWorkspace == "w77" })

	// The workspace shows once a poll lists it.
	s.pendingWorkspace = "w94"
	a.syncHerdr("local")
	if s.workspace != "w94" || s.pendingWorkspace != "" {
		t.Fatalf("workspace %q, pending %q", s.workspace, s.pendingWorkspace)
	}
}

func TestPaletteListsHerdrPanes(t *testing.T) {
	a, tt, _, s := herdrFixtureApp(t, "~/src/app")
	a.syncHerdr("local")
	a.openPalette()
	tt.Frame()
	rows := flatRows(a.paletteSections())
	var panes []paletteItem
	for _, r := range rows {
		if r.item.kind == paletteHerdrPane {
			panes = append(panes, r.item)
		}
		if r.item.kind == paletteTab && r.item.place.kind == placeLocal {
			t.Fatalf("a herdr tab is listed twice: %q", r.item.title)
		}
	}
	a.command.query = "git"
	var worktreePane paletteItem
	for _, r := range flatRows(a.paletteSections()) {
		if r.item.id == "pane:local:w94:p3" {
			worktreePane = r.item
		}
	}
	if worktreePane.id != "pane:local:w94:p3" || worktreePane.detail == "" {
		t.Fatalf("panes %d, worktree pane = %+v", len(panes), worktreePane)
	}
	a.switchToItem(worktreePane)
	if s.workspace != "w94" || a.selected != s || a.paletteOpen {
		t.Fatalf("workspace %q", s.workspace)
	}
}

func TestClosingAWaitingAgentsTabNamesIt(t *testing.T) {
	a, tt, _, s := attentionApp(t)
	a.herdr["local"].snap.Agents = a.herdr["local"].snap.Agents[:1] // only the waiting one
	a.syncHerdr("local")

	a.closeTab(s, s.tabs[0])
	tt.Frame()
	if !a.closeOpen || !tt.HasText("Claude Code is waiting for you.") {
		t.Fatalf("open = %v, without the agent named", a.closeOpen)
	}
	click(t, tt, "Cancel")

	a.herdr["local"].snap.Agents[0].AgentStatus = agentWorking
	a.syncHerdr("local")
	a.closeTab(s, s.tabs[0])
	tt.Frame()
	if !tt.HasText("Claude Code is working.") {
		t.Fatal("a working agent is not named")
	}
	click(t, tt, "Cancel")

	a.closeTab(s, s.tabs[1]) // no agent
	if a.closeOpen {
		t.Fatal("asked about a pane without an agent")
	}
}

func TestClosingASessionCountsItsAgents(t *testing.T) {
	a, tt, _, s := attentionApp(t)
	a.requestCloseSession(s)
	tt.Frame()
	if !a.closeOpen || !tt.HasText("2 agents are working or waiting for you.") {
		t.Fatalf("open = %v, without the agents counted", a.closeOpen)
	}
}

func TestHerdrRowShowsTheMostPressingState(t *testing.T) {
	a, _, _, s := herdrFixtureApp(t, "~/src/app")
	workspaces := a.herdr["local"].snap.Workspaces
	for i := range workspaces {
		workspaces[i].AgentStatus = agentUnknown
	}
	if got, _ := a.herdrState(s); got != agentIdle {
		t.Fatalf("unknown only = %q", got)
	}
	workspaces[0].AgentStatus = agentDone
	if got, _ := a.herdrState(s); got != agentDone {
		t.Fatalf("done = %q", got)
	}
}

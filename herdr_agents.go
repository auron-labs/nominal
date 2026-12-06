package main

import (
	"cmp"
	"context"
	"mygo-terminal/locales"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// herdrAgentKinds are the agents the New tab menu offers, by herdr's kind. The
// other kinds herdr supports can be set as the default agent.
var herdrAgentKinds = []struct{ kind, name string }{
	{"claude", "Claude Code"},
	{"codex", "Codex"},
	{"gemini", "Gemini"},
	{"opencode", "OpenCode"},
	{"cursor", "Cursor"},
	{"amp", "Amp"},
	{"copilot", "Copilot"},
	{"droid", "Droid"},
	{"pi", "Pi"},
}

// agentTitle is how an agent is named: its title, else the kind of agent.
func agentTitle(ag *herdrAgent) string {
	if ag.Title != "" {
		return ag.Title
	}
	return agentName(ag)
}

// agentName names the kind of agent.
func agentName(ag *herdrAgent) string {
	if ag.DisplayAgent != "" {
		return ag.DisplayAgent
	}
	for _, k := range herdrAgentKinds {
		if k.kind == ag.Agent {
			return k.name
		}
	}
	return cmp.Or(ag.Agent, ag.Name)
}

// agentStateLabel is what an agent's state reads as.
func agentStateLabel(status agentStatus) string {
	switch status {
	case agentIdle:
		return locales.AgentStateIdle()
	case agentWorking:
		return locales.AgentStateWorking()
	case agentBlocked:
		return locales.AgentStateBlocked()
	case agentDone:
		return locales.AgentStateDone()
	case agentUnknown:
	}
	return locales.AgentStateUnknown()
}

// projectPane is a pane of a workspace at the place of an open herdr or
// herdr-core session, with its agent when it has one. A herdr-core terminal
// is a pane whose id is its address.
type projectPane struct {
	session   *session
	workspace *herdrWorkspace
	pane      herdrPane
	agent     *herdrAgent
	// title names the pane, and tabs counts the tabs of its workspace.
	title string
	tabs  int
}

func (pp projectPane) blocked() bool { return pp.agent != nil && pp.agent.AgentStatus == agentBlocked }

// projectPanes lists the panes of every workspace at the places of the
// started herdr and herdr-core sessions.
func (a *app) projectPanes() []projectPane {
	var out []projectPane
	for _, s := range a.sessions {
		switch {
		case !s.started:
		case s.kind == kindHerdr:
			out = append(out, a.herdrProjectPanes(s)...)
		case s.kind == kindHerdrCore:
			out = append(out, a.coreProjectPanes(s)...)
		}
	}
	return out
}

func (a *app) herdrProjectPanes(s *session) []projectPane {
	hp := a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return nil
	}
	var out []projectPane
	for i := range hp.snap.Workspaces {
		w := &hp.snap.Workspaces[i]
		tabs := len(hp.snap.tabsOf(w.ID))
		for _, p := range hp.snap.panesOf(w.ID) {
			out = append(out, projectPane{session: s, workspace: w, pane: p, agent: hp.snap.agentOf(p.ID), title: herdrPaneTitle(hp.snap, &p), tabs: tabs})
		}
	}
	return out
}

func (a *app) coreProjectPanes(s *session) []projectPane {
	mp := a.mux[muxKey(s)]
	if mp == nil || !mp.loaded {
		return nil
	}
	var out []projectPane
	for _, w := range mp.workspaces {
		var items []muxItem
		for _, it := range mp.items {
			if it.workspace == w.id {
				items = append(items, it)
			}
		}
		tabs, _ := coreSplits(items)
		ws := &herdrWorkspace{ID: w.id, Label: w.name}
		for _, it := range items {
			out = append(out, projectPane{session: s, workspace: ws, pane: herdrPane{ID: it.id, WorkspaceID: w.id}, agent: it.agent, title: it.title, tabs: len(tabs)})
		}
	}
	return out
}

// showProjectPane shows the tab of a pane of a project.
func (a *app) showProjectPane(pp projectPane) {
	if pp.session.kind == kindHerdr {
		a.showHerdrPane(pp.session, pp.pane.ID)
		return
	}
	a.showMuxWorkspace(pp.session, pp.workspace.ID)
	for i, t := range pp.session.tabs {
		if j := slices.IndexFunc(t.panes, func(p *pane) bool { return p.muxID == pp.pane.ID }); j >= 0 {
			a.selectTab(pp.session, i)
			t.focus = j
			return
		}
	}
}

// showHerdrPane shows the tab of a herdr pane at the session's place.
func (a *app) showHerdrPane(s *session, paneID string) {
	hp := a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return
	}
	i := slices.IndexFunc(hp.snap.Panes, func(p herdrPane) bool { return p.ID == paneID })
	if i < 0 {
		return
	}
	a.showHerdrWorkspace(s, hp.snap.Panes[i].WorkspaceID)
	a.selectTab(s, slices.IndexFunc(s.tabs, func(t *tab) bool { return t.panes[0].herdrPane == paneID }))
}

// attentionState is what notifyBlocked remembers of a place: the panes whose
// agent waited for the user at the last sync, and whether a sync recorded
// them yet.
type attentionState struct {
	blocked map[string]bool
	synced  bool
}

// notifyBlocked tells the user of agents in the sessions match picks, which
// share a place, that started waiting for them since the last sync. The first
// sync only records who is waiting.
func (a *app) notifyBlocked(st *attentionState, match func(*session) bool) {
	seen, blocked := false, map[string]bool{}
	var fresh []projectPane
	for _, pp := range a.projectPanes() {
		if !match(pp.session) {
			continue
		}
		seen = true
		if pp.blocked() {
			blocked[pp.pane.ID] = true
			if st.synced && !st.blocked[pp.pane.ID] {
				fresh = append(fresh, pp)
			}
		}
	}
	if !seen {
		return
	}
	st.blocked, st.synced = blocked, true
	if !a.prefs.Get().HerdrNotify {
		return
	}
	for _, pp := range fresh {
		s := pp.session
		if a.notify != nil {
			a.notify(agentTitle(pp.agent), locales.AgentWaiting(pp.workspace.Label, s.place.label()), func() { a.showProjectPane(pp) })
		}
		for _, t := range s.tabs {
			if slices.ContainsFunc(t.panes, func(p *pane) bool { return cmp.Or(p.herdrPane, p.muxID) == pp.pane.ID }) {
				a.alert(t.panes[0])
			}
		}
	}
}

// queuedAgent is an agent waiting to start in a pane. seen is set once a
// snapshot listed the pane, so that a pane the last snapshot predates isn't
// taken for a closed one.
type queuedAgent struct {
	paneID, kind string
	seen         bool
}

// running is how many agents work at the place, counting those being started.
func (hp *herdrPlace) running() int {
	n := hp.starting
	if hp.snap != nil {
		for _, ag := range hp.snap.Agents {
			if ag.AgentStatus == agentWorking {
				n++
			}
		}
	}
	return n
}

// startAgent starts an agent of kind in a pane of pl, or queues it while the
// place runs as many agents as the preferences allow.
func (a *app) startAgent(pl place, paneID, kind string) {
	hp := a.herdr[pl.key()]
	if hp == nil {
		return
	}
	if hp.running() >= a.prefs.Get().HerdrAgentsPerHost {
		hp.queued = append(hp.queued, queuedAgent{paneID: paneID, kind: kind})
		return
	}
	hp.starting++
	a.herdrAsync(pl, func(ctx context.Context, h herdrHost) error {
		return startHerdrAgent(ctx, h, paneID, kind, kind)
	}, func(err error) {
		hp.starting--
		a.report(err)
		a.pollHerdrNow(pl)
	})
}

// drainAgentQueue starts the queued agents the limit now allows, and forgets
// those whose pane closed.
func (a *app) drainAgentQueue(hp *herdrPlace) {
	if hp.snap == nil || len(hp.queued) == 0 {
		return
	}
	hp.queued = slices.DeleteFunc(hp.queued, func(q queuedAgent) bool {
		return !slices.ContainsFunc(hp.snap.Panes, func(p herdrPane) bool { return p.ID == q.paneID }) && q.seen
	})
	for i := range hp.queued {
		hp.queued[i].seen = slices.ContainsFunc(hp.snap.Panes, func(p herdrPane) bool { return p.ID == hp.queued[i].paneID })
	}
	for len(hp.queued) > 0 && hp.running() < a.prefs.Get().HerdrAgentsPerHost && hp.queued[0].seen {
		q := hp.queued[0]
		hp.queued = hp.queued[1:]
		a.startAgent(hp.place, q.paneID, q.kind)
	}
}

// queuedAgentOf reports whether an agent waits to start in the pane, and how
// many agents run meanwhile.
func (a *app) queuedAgentOf(p *pane) (running int, queued bool) {
	hp := a.herdr[p.session.place.key()]
	if hp == nil || p.herdrPane == "" || !slices.ContainsFunc(hp.queued, func(q queuedAgent) bool { return q.paneID == p.herdrPane }) {
		return 0, false
	}
	return hp.running(), true
}

// defaultAgent is the agent a new herdr tab starts, or "" for a plain shell.
func (a *app) defaultAgent() string {
	switch kind := a.prefs.Get().HerdrDefaultAgent; kind {
	case agentAsk, agentNone:
		return ""
	default:
		return kind
	}
}

// paneAgent is the agent running in a herdr or herdr-core pane, or nil.
func (a *app) paneAgent(p *pane) *herdrAgent {
	if p.session.kind == kindHerdrCore {
		mp := a.mux[muxKey(p.session)]
		if mp == nil {
			return nil
		}
		if i := slices.IndexFunc(mp.items, func(it muxItem) bool { return it.id == p.muxID }); i >= 0 {
			return mp.items[i].agent
		}
		return nil
	}
	snap, info := a.herdrPaneInfo(p)
	if info == nil {
		return nil
	}
	return snap.agentOf(info.ID)
}

// agentWorking reports whether an agent is working in a pane.
func (a *app) agentWorking(p *pane) bool {
	ag := a.paneAgent(p)
	return ag != nil && ag.AgentStatus == agentWorking
}

// canCreateWorktree is whether the shown workspace is in a git repository.
func (a *app) canCreateWorktree(s *session) bool {
	_, w := a.herdrView(s)
	return w != nil && w.Worktree != nil
}

// worktreePath is where a worktree of a repository for branch goes: the
// pattern, with {repo} the repository's folder name, below the repository's
// folder unless absolute; a leading "~" is the host's home. native picks the
// paths of this computer over POSIX ones.
func worktreePath(pattern, repoRoot, home, branch string, native bool) string {
	join, isAbs := path.Join, path.IsAbs
	if native {
		join, isAbs = filepath.Join, filepath.IsAbs
	}
	repo := repoRoot[strings.LastIndexAny(repoRoot, `/\`)+1:]
	dir := strings.ReplaceAll(pattern, "{repo}", repo)
	if strings.HasPrefix(dir, "~") {
		dir = resolveHerdrFolder(dir, home)
	}
	if !isAbs(dir) {
		dir = join(repoRoot, dir)
	}
	return join(dir, strings.ReplaceAll(branch, "/", "-"))
}

// createWorktree adds a worktree on a new branch to the repository of the
// shown workspace and shows it once herdr lists it.
func (a *app) createWorktree(s *session, branch string) {
	hp, w := a.herdrView(s)
	if w == nil || w.Worktree == nil {
		return
	}
	root := w.Worktree.RepoRoot
	target := worktreePath(a.prefs.Get().HerdrWorktreePattern, root, hp.home, branch, s.place.kind == placeLocal)
	var created herdrCreated
	a.herdrAsync(s.place, func(ctx context.Context, h herdrHost) (err error) {
		created, err = createHerdrWorktree(ctx, h, root, branch, target, branch)
		return err
	}, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		if created.Workspace != nil {
			s.pendingWorkspace = created.Workspace.ID
		}
		a.pollHerdrNow(s.place)
	})
}

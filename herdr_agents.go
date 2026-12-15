package main

import (
	"cmp"
	"context"
	"nominal/locales"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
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

// agentProgram is the program an agent runs as: its kind when herdr knows
// it, else the program in front of its terminal.
func agentProgram(ag *herdrAgent) string {
	if slices.ContainsFunc(herdrAgentKinds, func(k struct{ kind, name string }) bool { return k.kind == ag.Agent }) {
		return ag.Agent
	}
	return cmp.Or(ag.Name, ag.Agent)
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
	case agentUnknown, agentRunning:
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

// attentionState is what notifyAgents remembers of a place: each agent's
// status at the last sync, whether a sync recorded them yet, the
// notifications held back, by pane, and the panes whose agent waited or
// finished out of the user's sight and that they have not looked at since.
// alerts counts, by pane, the bells and notifications of panes out of view. It
// outlasts the tabs, which a session has only for the workspace it shows.
type attentionState struct {
	status  map[string]agentStatus
	synced  bool
	pending map[string]*time.Timer
	unread  map[string]bool
	alerts  map[string]int
}

func (st *attentionState) alert(id string) {
	if st.alerts == nil {
		st.alerts = map[string]int{}
	}
	st.alerts[id]++
}

// attentionOf is the attention state of the place of a herdr or herdr-core
// session, or nil.
func (a *app) attentionOf(s *session) *attentionState {
	switch s.kind {
	case kindHerdr:
		if hp := a.herdr[s.place.key()]; hp != nil {
			return &hp.attention
		}
	case kindHerdrCore:
		if mp := a.mux[muxKey(s)]; mp != nil {
			return &mp.attention
		}
	}
	return nil
}

// unread is whether the agent in pane id of s waited or finished unseen.
func (a *app) unread(s *session, id string) bool {
	st := a.attentionOf(s)
	return st != nil && st.unread[id]
}

// agentRank orders agents by how much they need the user: waiting first, then
// working, finished, idle and the rest.
func agentRank(status agentStatus) int {
	switch status {
	case agentBlocked:
		return 0
	case agentWorking:
		return 1
	case agentRunning:
		return 2
	case agentDone:
		return 3
	case agentIdle:
		return 4
	case agentUnknown:
	}
	return 5
}

// noticeKind is what a notification tells of an agent.
type noticeKind int

const (
	noticeWaiting noticeKind = iota
	noticeFinished
)

// notifyHold is how long a notification waits for the agent's status to settle.
const notifyHold = time.Second

// noticeFor is what a change of an agent's status from old to now tells the
// user, if anything.
func noticeFor(old, now agentStatus) (noticeKind, bool) {
	switch {
	case now == agentBlocked && old != agentBlocked:
		return noticeWaiting, true
	case old == agentWorking && (now == agentDone || now == agentIdle):
		return noticeFinished, true
	}
	return 0, false
}

// noticeHolds is whether an agent in status still warrants a notification.
func noticeHolds(kind noticeKind, status agentStatus) bool {
	if kind == noticeWaiting {
		return status == agentBlocked
	}
	return status == agentDone || status == agentIdle
}

// notifyAgents tells the user of agents in the sessions match picks, which
// share a place, that started waiting for them or finished since the last
// sync. A notification is held for notifyHold and dropped if the agent's
// status moved on; the first sync only records the statuses.
func (a *app) notifyAgents(st *attentionState, match func(*session) bool) {
	seen, status := false, map[string]agentStatus{}
	for _, pp := range a.projectPanes() {
		if !match(pp.session) {
			continue
		}
		seen = true
		if pp.agent == nil {
			continue
		}
		id, now := pp.pane.ID, pp.agent.AgentStatus
		status[id] = now
		old, known := st.status[id]
		if !st.synced || known && old == now {
			continue
		}
		if t := st.pending[id]; t != nil {
			t.Stop()
			delete(st.pending, id)
		}
		if kind, ok := noticeFor(old, now); ok {
			a.holdNotice(st, pp, kind)
		}
	}
	if seen {
		st.status, st.synced = status, true
	}
}

// holdNotice posts the notification of pp's agent once notifyHold has passed
// without a newer status change of the pane.
func (a *app) holdNotice(st *attentionState, pp projectPane, kind noticeKind) {
	if st.pending == nil {
		st.pending = map[string]*time.Timer{}
	}
	id := pp.pane.ID
	var timer *time.Timer
	timer = time.AfterFunc(a.notifyHold, func() {
		a.update(func() {
			if st.pending[id] != timer {
				return
			}
			delete(st.pending, id)
			for _, now := range a.projectPanes() {
				if now.session == pp.session && now.pane.ID == id && now.agent != nil && noticeHolds(kind, now.agent.AgentStatus) {
					a.markUnread(st, now)
					a.postNotice(now, kind)
				}
			}
		})
	})
	st.pending[id] = timer
}

// markUnread flags the agent of pp as unread unless its pane is in view of the
// user. Mutes and notification switches don't affect it.
func (a *app) markUnread(st *attentionState, pp projectPane) {
	if p, _ := pp.session.paneByKey(pp.pane.ID); p != nil && a.paneOnScreen(p) && a.windowFocused() {
		return
	}
	if st.unread == nil {
		st.unread = map[string]bool{}
	}
	st.unread[pp.pane.ID] = true
}

// postNotice tells the user that the agent of pp waits for them or finished,
// unless they muted it or switched it off. A finished agent they are looking
// at needs no word.
func (a *app) postNotice(pp projectPane, kind noticeKind) {
	prefs := a.prefs.Get()
	if kind == noticeWaiting && !prefs.HerdrNotify || kind == noticeFinished && !prefs.HerdrNotifyDone {
		return
	}
	s := pp.session
	p, t := s.paneByKey(pp.pane.ID)
	if s.muted || t != nil && s.tabMuted(t) {
		return
	}
	if kind == noticeFinished && p != nil && a.paneOnScreen(p) && a.windowFocused() {
		return
	}
	if a.notify != nil {
		body := locales.AgentWaiting(pp.workspace.Label, s.place.label())
		if kind == noticeFinished {
			body = locales.AgentFinished(pp.workspace.Label, s.place.label())
		}
		a.notify(agentTitle(pp.agent), body, func() { a.showProjectPane(pp) })
	}
	if p != nil {
		a.alert(p)
	} else if st := a.attentionOf(s); st != nil {
		st.alert(pp.pane.ID)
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
	a.herdrAsync("start herdr agent", pl, func(ctx context.Context, h herdrHost) error {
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

// atStake is whether closing the pane of an agent, or nil, would lose its
// work: it works, or waits for the user.
func atStake(ag *herdrAgent) bool {
	return ag != nil && (ag.AgentStatus == agentWorking || ag.AgentStatus == agentBlocked)
}

// agentsAtStake are the agents in the panes of tabs that work or wait for the
// user, whose work closing would lose.
func (a *app) agentsAtStake(tabs ...*tab) []*herdrAgent {
	var agents []*herdrAgent
	for _, t := range tabs {
		for _, p := range t.panes {
			if ag := a.paneAgent(p); atStake(ag) {
				agents = append(agents, ag)
			}
		}
	}
	return agents
}

// closeAgentsMessage says which agents closing would stop.
func closeAgentsMessage(agents []*herdrAgent) string {
	if len(agents) > 1 {
		return locales.CloseAgentsBusy(len(agents))
	}
	if agents[0].AgentStatus == agentBlocked {
		return locales.CloseAgentWaiting(agentName(agents[0]))
	}
	return locales.CloseAgentWorking(agentName(agents[0]))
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
	a.herdrAsync("new herdr worktree", s.place, func(ctx context.Context, h herdrHost) (err error) {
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

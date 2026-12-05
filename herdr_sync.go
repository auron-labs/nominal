package main

import (
	"context"
	"path"
	"slices"
)

// herdrView is what a herdr session shows of its place: the last snapshot and
// the project it finds in it for the session's folder.
func (a *app) herdrView(s *session) (hp *herdrPlace, pr herdrProject) {
	hp = a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return hp, herdrProject{}
	}
	return hp, hp.snap.project(resolveHerdrFolder(s.folder, hp.home))
}

// shown is the workspace a herdr session shows: the linked worktree it was
// pointed at, else the project's own.
func (s *session) shown(pr herdrProject) *herdrWorkspace {
	if s.workspace != "" {
		for _, w := range pr.Linked {
			if w.ID == s.workspace {
				return w
			}
		}
	}
	return pr.Main
}

// shownWorkspace is the workspace the session shows now, or nil.
func (a *app) shownWorkspace(s *session) *herdrWorkspace {
	_, pr := a.herdrView(s)
	return s.shown(pr)
}

// syncHerdr brings the herdr sessions at a place in line with its latest
// snapshot.
func (a *app) syncHerdr(key string) {
	for _, s := range a.sessions {
		if s.kind == kindHerdr && s.started && s.place.key() == key {
			a.syncHerdrSession(s)
		}
	}
	a.notifyBlocked(key)
	a.drainAgentQueue(a.herdr[key])
}

// syncHerdrSession makes the session's tabs the panes of the workspace it
// shows, keeping the tabs (and their streams) of panes that are still there.
func (a *app) syncHerdrSession(s *session) {
	hp, pr := a.herdrView(s)
	if hp == nil || hp.snap == nil {
		return
	}
	if i := slices.IndexFunc(pr.Linked, func(w *herdrWorkspace) bool { return w.ID == s.pendingWorkspace }); i >= 0 {
		s.workspace, s.pendingWorkspace = s.pendingWorkspace, ""
	}
	w := s.shown(pr)
	if s.workspace != "" && (w == nil || w.ID != s.workspace) {
		s.workspace = "" // the worktree is gone
	}
	if pr.Main == nil && !s.workspaceAsked {
		s.workspaceAsked = true
		a.ensureHerdrWorkspace(s, func(_ string, err error) { a.report(err) })
	}
	var panes []herdrPane
	if w != nil {
		panes = hp.snap.panesOf(w.ID)
	}
	a.reconcileHerdrTabs(s, panes, w)
}

// reconcileHerdrTabs sets the session's tabs to panes, in order. w is the
// workspace they belong to.
func (a *app) reconcileHerdrTabs(s *session, panes []herdrPane, w *herdrWorkspace) {
	var shownID string
	if t := s.activeTab(); t != nil {
		shownID = t.panes[0].herdrPane
	}
	old := s.tabs
	tabs := make([]*tab, 0, len(panes))
	for _, hpane := range panes {
		i := slices.IndexFunc(old, func(t *tab) bool { return t.panes[0].herdrPane == hpane.ID })
		if i >= 0 {
			tabs = append(tabs, old[i])
			old = slices.Delete(old, i, i+1)
			continue
		}
		tabs = append(tabs, a.newHerdrTabFor(s, hpane))
	}
	for _, t := range old {
		for _, p := range t.panes {
			p.close()
		}
	}
	s.tabs = tabs
	s.active = herdrActive(panes, w, shownID)
	if s == a.selected && (s.activeTab() == nil || s.activeTab().panes[0].herdrPane != shownID) {
		a.endFind()
		a.filesFollow(a.activePane())
	}
}

// herdrActive is the index of the pane to show: the one shown so far, else
// the one herdr has in front, else the first.
func herdrActive(panes []herdrPane, w *herdrWorkspace, shownID string) int {
	if i := slices.IndexFunc(panes, func(p herdrPane) bool { return p.ID == shownID }); i >= 0 {
		return i
	}
	if w != nil {
		if i := slices.IndexFunc(panes, func(p herdrPane) bool { return p.TabID == w.ActiveTabID }); i >= 0 {
			return i
		}
	}
	return 0
}

// newHerdrTabFor makes the tab of a herdr pane and starts its terminal.
func (a *app) newHerdrTabFor(s *session, hpane herdrPane) *tab {
	a.nextID++
	pn := a.newPane(s, hpane.Cwd)
	pn.herdrPane, pn.herdrTerminal = hpane.ID, hpane.TerminalID
	a.start(pn)
	return &tab{id: a.nextID, panes: []*pane{pn}, split: 50}
}

// newHerdrTab opens a tab in the workspace the session shows and selects it.
// A kind starts that agent in it, "" leaves a shell.
func (a *app) newHerdrTab(s *session, kind string) {
	w := a.shownWorkspace(s)
	if w == nil || !s.started {
		return
	}
	var created herdrCreated
	a.herdrAsync(s.place, func(ctx context.Context, h herdrHost) (err error) {
		created, err = createHerdrTab(ctx, h, w.ID)
		return err
	}, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		if created.RootPane == nil || !slices.Contains(a.sessions, s) {
			return
		}
		// A poll may have listed the pane before this reply arrived.
		i := slices.IndexFunc(s.tabs, func(t *tab) bool { return t.panes[0].herdrPane == created.RootPane.ID })
		if i < 0 {
			s.tabs = append(s.tabs, a.newHerdrTabFor(s, *created.RootPane))
			i = len(s.tabs) - 1
		}
		a.selectTab(s, i)
		if kind != "" {
			a.startAgent(s.place, created.RootPane.ID, kind)
		}
	})
}

// closeHerdrTab closes the herdr pane of a tab.
func (a *app) closeHerdrTab(s *session, t *tab) {
	a.herdrAsync(s.place, func(ctx context.Context, h herdrHost) error {
		return closeHerdrPane(ctx, h, t.panes[0].herdrPane)
	}, a.report)
}

// herdrPaneInfo finds the snapshot's pane for p, or nil.
func (a *app) herdrPaneInfo(p *pane) (snap *herdrSnapshot, info *herdrPane) {
	hp := a.herdr[p.session.place.key()]
	if hp == nil || hp.snap == nil {
		return nil, nil
	}
	i := slices.IndexFunc(hp.snap.Panes, func(x herdrPane) bool { return x.ID == p.herdrPane })
	if i < 0 {
		return hp.snap, nil
	}
	return hp.snap, &hp.snap.Panes[i]
}

// herdrTabTitle names a herdr pane's tab: its herdr tab's label, else its
// agent, else its title, else the folder it is in.
func (a *app) herdrTabTitle(p *pane) string {
	snap, info := a.herdrPaneInfo(p)
	if info == nil {
		return ""
	}
	return herdrPaneTitle(snap, info)
}

func herdrPaneTitle(snap *herdrSnapshot, info *herdrPane) string {
	for _, t := range snap.Tabs {
		if t.ID == info.TabID && t.Label != "" {
			return t.Label
		}
	}
	if ag := snap.agentOf(info.ID); ag != nil {
		return agentTitle(ag)
	}
	if info.Title != "" {
		return info.Title
	}
	return path.Base(info.Cwd)
}

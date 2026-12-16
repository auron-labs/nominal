package main

import (
	"context"
	"path"
	"slices"

	"github.com/auron-labs/mygo/ui"
)

// herdrView is what a herdr session shows of its place: the last snapshot and
// the workspace the session shows, or nil.
func (a *app) herdrView(s *session) (hp *herdrPlace, w *herdrWorkspace) {
	return a.herdrWorkspace(s, s.workspace)
}

// herdrWorkspace is herdr at the session's place and its workspace id, if
// listed.
func (a *app) herdrWorkspace(s *session, id string) (hp *herdrPlace, w *herdrWorkspace) {
	hp = a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return hp, nil
	}
	return hp, hp.snap.workspace(id)
}

// shownWorkspace is the workspace the session shows now, or nil.
func (a *app) shownWorkspace(s *session) *herdrWorkspace {
	_, w := a.herdrView(s)
	return w
}

// syncHerdr brings the herdr sessions at a place in line with its latest
// snapshot.
func (a *app) syncHerdr(key string) {
	for _, s := range a.sessions {
		if s.kind == kindHerdr && s.started && s.place.key() == key {
			a.syncHerdrSession(s)
		}
	}
	a.notifyAgents(&a.herdr[key].attention, func(s *session) bool { return s.kind == kindHerdr && s.place.key() == key })
	a.drainAgentQueue(a.herdr[key])
	a.fetchHerdrPrograms(key)
	a.changed()
}

// fetchHerdrPrograms asks herdr, after each poll, which programs run in the
// panes of the shown session when it is herdr's at key: the snapshot does not
// say. Panes that can't tell, as with an older herdr, show their folder.
func (a *app) fetchHerdrPrograms(key string) {
	hp, s := a.herdr[key], a.selected
	if hp == nil || hp.programsBusy || s == nil || s.kind != kindHerdr || s.place.key() != key || len(s.tabs) == 0 {
		return
	}
	ids := make([]string, len(s.tabs))
	for i, t := range s.tabs {
		ids[i] = t.panes[0].herdrPane
	}
	programs := map[string]string{}
	hp.programsBusy = true
	a.herdrAsync("", s.place, func(ctx context.Context, h herdrHost) error {
		for _, id := range ids {
			if name, err := herdrForeground(ctx, h, id); err == nil && name != "" {
				programs[id] = name
			}
		}
		return nil
	}, func(error) {
		hp.programsBusy, hp.programs = false, programs
	})
}

// syncHerdrSession makes the session's tabs the panes of the workspace it
// shows, keeping the tabs (and their streams) of panes that are still there.
// A session that shows none, or one that is gone, shows herdr's focused
// workspace, else its first.
func (a *app) syncHerdrSession(s *session) {
	hp, _ := a.herdrView(s)
	if hp == nil || hp.snap == nil {
		return
	}
	snap := hp.snap
	if s.pendingWorkspace != "" && snap.workspace(s.pendingWorkspace) != nil {
		s.workspace, s.pendingWorkspace = s.pendingWorkspace, ""
	}
	if s.pendingProject != "" {
		a.showPendingProject(s, snap)
	}
	if snap.workspace(s.workspace) == nil {
		s.workspace = snap.FocusedWorkspaceID
		if snap.workspace(s.workspace) == nil && len(snap.Workspaces) > 0 {
			s.workspace = snap.Workspaces[0].ID
		}
	}
	if len(snap.Workspaces) == 0 && !s.workspaceAsked {
		s.workspaceAsked = true
		a.herdrAsync("new herdr workspace", s.place, func(ctx context.Context, h herdrHost) error {
			_, err := createHerdrWorkspace(ctx, h, s.folder)
			return err
		}, func(err error) {
			a.report(err)
			a.pollHerdrNow(s.place)
		})
	}
	w := snap.workspace(s.workspace)
	var panes []herdrPane
	if w != nil {
		panes = snap.panesOf(w.ID)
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
	return &tab{id: a.nextID, panes: []*pane{pn}, split: ui.NewSignal(float32(50)), cross: ui.NewSignal(float32(50))}
}

// newHerdrTab opens a tab in the workspace the session shows and selects it.
// A kind starts that agent in it, "" leaves a shell.
func (a *app) newHerdrTab(s *session, kind string) {
	w := a.shownWorkspace(s)
	if w == nil || !s.started {
		return
	}
	var created herdrCreated
	a.herdrAsync("new herdr tab", s.place, func(ctx context.Context, h herdrHost) (err error) {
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
		a.showCreatedPane(s, *created.RootPane)
		if kind != "" {
			a.startAgent(s.place, created.RootPane.ID, kind)
		}
	})
}

// showCreatedPane shows the tab of a pane herdr just made, adding it unless a
// poll already listed it.
func (a *app) showCreatedPane(s *session, hpane herdrPane) {
	if !slices.Contains(a.sessions, s) {
		return
	}
	i := slices.IndexFunc(s.tabs, func(t *tab) bool { return t.panes[0].herdrPane == hpane.ID })
	if i < 0 {
		s.tabs = append(s.tabs, a.newHerdrTabFor(s, hpane))
		i = len(s.tabs) - 1
	}
	a.selectTab(s, i)
}

// closeHerdrTab closes the herdr pane of a tab.
func (a *app) closeHerdrTab(s *session, t *tab) {
	a.herdrAsync("close herdr pane", s.place, func(ctx context.Context, h herdrHost) error {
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

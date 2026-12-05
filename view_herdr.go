package main

import (
	"context"
	"errors"
	"mygo-terminal/locales"
	"path"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// herdrState is how herdr's state of a session or worktree shows in the
// sidebar: the main workspace's agent status, and whether herdr can be
// reached.
func (a *app) herdrState(s *session) (status agentStatus, failed bool) {
	hp, pr := a.herdrView(s)
	failed = hp != nil && hp.err != nil
	if pr.Main != nil {
		status = pr.Main.AgentStatus
	}
	return status, failed
}

// herdrStateMark draws a state in the slot the rows share: a question mark
// for an agent waiting for the user, green while it works, red when herdr
// can't be reached, muted otherwise.
func herdrStateMark(c *ui.Context, p *palette, status agentStatus, failed bool) {
	switch {
	case failed:
		stateDot(c, p.failed)
	case status == agentBlocked:
		ui.Row(c).Size(16, 16).Shrink(0).Center().Children(func() {
			ui.Icon(c, lucide.CircleQuestionMark()).Size(14, 14).TextColor(p.connecting)
		})
	case status == agentWorking:
		stateDot(c, p.connected)
	default:
		stateDot(c, p.offline)
	}
}

// herdrSubtitle is what a herdr session's row says under its name: where its
// folder is and its branch, else how many agents it has.
func (a *app) herdrSubtitle(s *session) string {
	hp, pr := a.herdrView(s)
	folder, home := s.folder, ""
	if folder == "" {
		folder = homeFolder
	}
	if hp != nil && hp.home != "" {
		home = hp.home
		folder = resolveHerdrFolder(folder, home)
	}
	parent := path.Dir(folder)
	if parent == "." {
		parent = folder
	}
	if rest, ok := strings.CutPrefix(parent, home+"/"); home != "" && ok {
		parent = "~/" + rest
	} else if home != "" && parent == home {
		parent = homeFolder
	}
	caption := locales.SessionCaption(kindHerdr, parent)
	if pr.Main == nil {
		return caption
	}
	if branch := hp.snap.branch(pr.Main); branch != "" {
		return locales.SessionCaption(caption, branch)
	}
	if n := hp.snap.agentCount(pr); n > 0 {
		return locales.SessionCaption(caption, locales.AgentCount(n))
	}
	return caption
}

// agentCount is how many agents run in the workspaces of a project.
func (s *herdrSnapshot) agentCount(pr herdrProject) int {
	ids := map[string]bool{}
	if pr.Main != nil {
		ids[pr.Main.ID] = true
	}
	for _, w := range pr.Linked {
		ids[w.ID] = true
	}
	n := 0
	for _, ag := range s.Agents {
		for _, p := range s.Panes {
			if p.ID == ag.PaneID && ids[p.WorkspaceID] {
				n++
			}
		}
	}
	return n
}

// herdrCaption is the title bar's line of a herdr session: place, kind and
// the branch of the shown workspace.
func (a *app) herdrCaption(s *session) string {
	caption := locales.SessionCaption(s.place.label(), kindHerdr)
	hp, pr := a.herdrView(s)
	if w := s.shown(pr); w != nil {
		if branch := hp.snap.branch(w); branch != "" {
			return locales.SessionCaption(caption, branch)
		}
	}
	return caption
}

// herdrChildren lists the git worktrees of a herdr session's project under
// its row.
func (a *app) herdrChildren(c *ui.Context, p *palette, s *session) {
	hp, pr := a.herdrView(s)
	for _, w := range pr.Linked {
		selected := s == a.selected && !a.settingsOpen && s.workspace == w.ID
		row := ui.ButtonBase(c.Key("ws:"+s.place.key()+":"+w.ID)).Height(30).Shrink(0).Padding(0, 8, 0, 16).Gap(8).
			AlignItems(ui.Center).Radius(radiusSm).Label(w.Label).AccessSelected(selected)
		switch {
		case selected:
			row.Background(p.raised)
		case row.Hovered():
			row.Background(p.hover)
		}
		if row.Clicked() {
			a.showHerdrWorkspace(s, w.ID)
		}
		row.Children(func() {
			ui.Box(c).Size(1, 30).Shrink(0).Background(p.border)
			ui.Box(c).Size(6, 1).Shrink(0)
			ui.Row(c).Size(18, 18).Shrink(0).Radius(radiusXs).Background(p.raised).Center().Children(func() {
				ui.Icon(c, lucide.Bot()).Size(12, 12).TextColor(p.textMuted)
			})
			ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Clip().Children(func() {
				ui.Text(c, w.Label).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Shrink(0)
				if branch := hp.snap.branch(w); branch != "" {
					ui.Text(c, branch).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().Ellipsis("…").MinWidth(0)
				}
			})
			herdrStateMark(c, p, w.AgentStatus, hp.err != nil)
		})
	}
}

// showHerdrWorkspace shows the session with the workspace id of its project.
func (a *app) showHerdrWorkspace(s *session, id string) {
	a.selectSession(s)
	s.workspace = id
	if s.started {
		a.syncHerdrSession(s)
	}
}

// viewSwitch is the title bar's Agent / Terminal switch. The Agent view isn't
// built, so only Terminal can be chosen.
func (a *app) viewSwitch(c *ui.Context, p *palette) {
	view := 1
	segmentedTrackWith(c, p, "view", &view, []string{locales.ViewAgent(), locales.ViewTerminal()}, locales.SwitchView(),
		p.panel, 28, 12, func(i int) bool { return i == 0 }).Width(180)
}

// herdrEmpty is the panel of a herdr session that has no tab: what it waits
// for, or what to do about herdr.
func (a *app) herdrEmpty(c *ui.Context, p *palette, s *session) {
	place := s.place.label()
	hp := a.herdr[s.place.key()]
	var failure *herdrError
	ui.Column(c).Grow(1).Center().Gap(12).Padding(24).Children(func() {
		switch {
		case !s.started:
			ui.Text(c, locales.ConnectToTitle(place)).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "connect", locales.Connect(), nil).Clicked() {
				a.ensureStarted(s)
			}
		case hp == nil || hp.err == nil:
			ui.Text(c, locales.HerdrStarting()).FontSize(textSize(c, 12)).TextColor(p.textMuted)
		case errors.Is(hp.err, errHerdrMissing):
			ui.Text(c, locales.HerdrMissing(place)).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "herdr-settings", locales.OpenHerdrSettings(), nil).Clicked() {
				a.openSettings(pageHerdr)
			}
		case errors.As(hp.err, &failure) && failure.Code == errServerNotRunning:
			ui.Text(c, locales.HerdrNotRunning(place)).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "start-herdr", locales.StartHerdrServer(), nil).Clicked() {
				a.startHerdrServer(s.place)
			}
		default:
			ui.Text(c, hp.err.Error()).FontSize(textSize(c, 12)).TextColor(p.textMuted)
			if components.Button(c.Key("retry-herdr"), locales.Retry(), components.ButtonSecondary).Clicked() {
				a.pollHerdrNow(s.place)
			}
		}
	})
}

// startHerdrServer starts herdr's server at pl, which the poller then finds.
func (a *app) startHerdrServer(pl place) {
	a.herdrAsync(pl, func(ctx context.Context, h herdrHost) error { return h.startServer(ctx) }, func(err error) {
		a.report(err)
		a.pollHerdrNow(pl)
	})
}

// tabIcon is the icon of a tab: the agent's for a herdr pane that has one.
func (a *app) tabIcon(s *session, pn *pane) *ui.SVG {
	if s.kind != kindHerdr {
		return a.sessionIcon(s)
	}
	if snap, info := a.herdrPaneInfo(pn); info != nil && snap.agentOf(info.ID) != nil {
		return lucide.Bot()
	}
	return lucide.SquareTerminal()
}

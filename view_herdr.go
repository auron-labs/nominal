package main

import (
	"context"
	"errors"
	"mygo-terminal/locales"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// herdrState is how herdr at a session's place shows on its sidebar row: an
// agent waiting for the user in any workspace, else one working, and whether
// herdr can be reached.
func (a *app) herdrState(s *session) (status agentStatus, failed bool) {
	hp := a.herdr[s.place.key()]
	if hp == nil {
		return status, false
	}
	if hp.snap != nil {
		for _, w := range hp.snap.Workspaces {
			switch w.AgentStatus {
			case agentBlocked:
				return agentBlocked, hp.err != nil
			case agentWorking:
				status = agentWorking
			case agentIdle, agentDone, agentUnknown:
			}
		}
	}
	return status, hp.err != nil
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

// herdrSubtitle is what a herdr session's row says under its name: how many
// workspaces and agents herdr has at its place.
func (a *app) herdrSubtitle(s *session) string {
	hp := a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return kindHerdr
	}
	caption := locales.WorkspaceCount(len(hp.snap.Workspaces))
	if n := len(hp.snap.Agents); n > 0 {
		return locales.SessionCaption(caption, locales.AgentCount(n))
	}
	return caption
}

// herdrCaption is the title bar's line of a herdr session: place, and the
// shown workspace with its branch.
func (a *app) herdrCaption(s *session) string {
	caption := s.place.label()
	hp, w := a.herdrView(s)
	if w == nil {
		return locales.SessionCaption(caption, kindHerdr)
	}
	caption = locales.SessionCaption(caption, w.Label)
	if branch := hp.snap.branch(w); branch != "" {
		return locales.SessionCaption(caption, branch)
	}
	return caption
}

// herdrChildren lists herdr's workspaces at the session's place under its
// row.
func (a *app) herdrChildren(c *ui.Context, p *palette, s *session) {
	hp := a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return
	}
	for i := range hp.snap.Workspaces {
		w := &hp.snap.Workspaces[i]
		selected := s == a.selected && !a.settingsOpen && s.workspace == w.ID
		if workspaceRow(c, p, s, w.ID, w.Label, hp.snap.branch(w), selected, func() {
			herdrStateMark(c, p, w.AgentStatus, hp.err != nil)
		}, nil) {
			a.showHerdrWorkspace(s, w.ID)
		}
	}
}

// workspaceRow is a workspace's row under its session in the sidebar, with
// its branch when known, trailing after the name and menu, if any, on a right
// click. It reports a click.
func workspaceRow(c *ui.Context, p *palette, s *session, id, label, branch string, selected bool, trailing func(), menu func(*ui.Menu)) bool {
	row := ui.ButtonBase(c.Key("ws:"+s.place.key()+":"+id)).Height(30).Shrink(0).Padding(0, 8, 0, 16).Gap(8).
		AlignItems(ui.Center).Radius(radiusSm).Label(label).AccessSelected(selected)
	switch {
	case selected:
		row.Background(p.raised)
	case row.Hovered():
		row.Background(p.hover)
	}
	if menu != nil {
		row.PopoverMenu(menu)
	}
	row.Children(func() {
		ui.Box(c).Size(1, 30).Shrink(0).Background(p.border)
		ui.Box(c).Size(6, 1).Shrink(0)
		ui.Row(c).Size(18, 18).Shrink(0).Radius(radiusXs).Background(p.raised).Center().Children(func() {
			ui.Icon(c, lucide.Folder()).Size(12, 12).TextColor(p.textMuted)
		})
		ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Clip().Children(func() {
			ui.Text(c, label).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Shrink(0)
			if branch != "" {
				ui.Text(c, branch).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().Ellipsis("…").MinWidth(0)
			}
		})
		if trailing != nil {
			trailing()
		}
	})
	return row.Clicked()
}

// showHerdrWorkspace shows the session with the workspace id.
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

// tabIcon is the icon of a tab: the agent's logo for a pane running one.
func (a *app) tabIcon(s *session, pn *pane) *ui.SVG {
	if ag := a.paneAgent(pn); ag != nil {
		return agentLogo(agentProgram(ag))
	}
	if s.kind != kindHerdr {
		return a.sessionIcon(s)
	}
	return lucide.SquareTerminal()
}

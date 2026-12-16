package main

import (
	"context"
	"errors"
	"nominal/locales"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// herdrState is how herdr at a session's place shows on its sidebar row: the
// state of the workspace that most needs the user, idle at least, and whether
// herdr can be reached.
func (a *app) herdrState(s *session) (status agentStatus, failed bool) {
	status = agentIdle
	hp := a.herdr[s.place.key()]
	if hp == nil {
		return status, false
	}
	if hp.snap != nil {
		for _, w := range hp.snap.Workspaces {
			if agentRank(w.AgentStatus) < agentRank(status) {
				status = w.AgentStatus
			}
		}
	}
	return status, hp.err != nil
}

// herdrStateMark draws an agent's state in the slot the rows share, or that
// herdr can't be reached.
func herdrStateMark(p *palette, status agentStatus, failed bool) {
	ui.Row().Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		icon := func(svg *ui.SVG, color style.Color) ui.Element {
			return ui.Icon(svg).Style(style.Width(12), style.Height(12), style.TextColor(color))
		}
		switch {
		case failed:
			icon(lucide.CircleX(), p.failed)
		case status == agentBlocked:
			ui.Row().Style(style.Width(14), style.Height(14), style.Radius(7), style.Background(p.connecting.Alpha(0.25)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(p.connecting))
			})
		case status == agentWorking:
			turn := ui.Loop(time.Second, ui.Linear)
			icon(lucide.LoaderCircle(), p.connected).Style(style.Rotate(func() float32 { return turn.Get() * 360 }))
		case status == agentRunning:
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.connected))
		case status == agentDone:
			icon(lucide.CircleCheck(), p.connected)
		case status == agentIdle:
			ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.BorderWidth(1.5), style.BorderColor(p.offline))
		default:
			icon(lucide.CircleDashed(), p.offline)
		}
	})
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
	caption = locales.SessionCaption(caption, hp.snap.workspaceName(w))
	if branch := hp.snap.branch(w); branch != "" {
		return locales.SessionCaption(caption, branch)
	}
	return caption
}

// herdrChildren lists herdr's workspaces at the session's place under its
// row.
func (a *app) herdrChildren(p *palette, s *session) {
	hp := a.herdr[s.place.key()]
	if hp == nil || hp.snap == nil {
		return
	}
	for _, w := range hp.snap.Workspaces {
		id := w.ID
		// The row outlasts this snapshot: it reads the workspace anew.
		workspaceRow(a, p, s, id, func() (string, string) {
			if hp, w := a.herdrWorkspace(s, id); w != nil {
				return hp.snap.workspaceName(w), hp.snap.branch(w)
			}
			return "", ""
		}, func() {
			if hp, w := a.herdrWorkspace(s, id); w != nil {
				n := 0
				for _, pn := range hp.snap.panesOf(id) {
					n += hp.attention.alerts[pn.ID]
				}
				alertBadge(p, n)
				herdrStateMark(p, w.AgentStatus, hp.err != nil)
			}
		}, func(m *ui.Menu) {
			m.Item(locales.RenameWorkspace()).OnClick(a.act(func() {
				if hp, w := a.herdrWorkspace(s, id); w != nil {
					a.askHerdrName(s, locales.RenameWorkspace(), hp.snap.workspaceName(w), "workspace", "rename", w.ID)
				}
			}))
			m.Item(locales.CloseWorkspace()).OnClick(a.act(func() {
				if hp, w := a.herdrWorkspace(s, id); w != nil {
					a.askHerdr(s, locales.CloseWorkspaceTitle(hp.snap.workspaceName(w)), locales.CloseWorkspaceMessage(), "workspace", "close", w.ID)
				}
			}))
		}, func() { a.showHerdrWorkspace(s, id) })
	}
}

// workspaceRow is the row of workspace id under its session in the sidebar,
// with the name and branch, if any, names gives, trailing after them, and
// menu, if any, on a right click. choose runs on a click. The row stays while
// the sidebar keeps its shape, so names and trailing follow the app's changes.
func workspaceRow(a *app, p *palette, s *session, id string, names func() (label, branch string), trailing func(), menu func(*ui.Menu), choose func()) {
	selected := live(a, func() bool { return s == a.selected && !a.settingsOpen && s.workspace == id })
	label := live(a, func() string { l, _ := names(); return l })
	row := ui.ButtonBase().Key("ws:"+s.place.key()+":"+id).Style(style.MinHeight(30), style.NoShrink(true), style.Padding(0, 8, 0, 16), style.Gap(8), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover)),
		style.When(selected, style.Background(p.raised))).Label(label).AccessSelected(selected)
	row.OnClick(a.act(choose))
	if menu != nil {
		row.PopoverMenu(menu)
	}
	row.Children(func() {
		ui.Box().Style(style.Width(1), style.AlignSelf(style.Stretch), style.NoShrink(true), style.Background(p.border))
		ui.Box().Style(style.Width(6), style.Height(1), style.NoShrink(true))
		ui.Row().Style(style.Width(18), style.Height(18), style.NoShrink(true), style.Radius(radiusXs), style.Background(p.raised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(lucide.Folder()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(4, 0), style.Overflow(style.Clip)).Children(func() {
			ui.Text(label).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
			a.dynamic(func() {
				if _, branch := names(); branch != "" {
					ui.Text(branch).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
		})
		a.dynamic(trailing)
	})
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
func (a *app) viewSwitch(p *palette) {
	segmentedTrackWith(p, "view", ui.NewSignal(1), []string{locales.ViewAgent(), locales.ViewTerminal()}, locales.SwitchView(),
		p.panel, 28, 12, func(i int) bool { return i == 0 }).Style(style.Width(180))
}

// herdrEmpty is the panel of a herdr session that has no tab: what it waits
// for, or what to do about herdr.
func (a *app) herdrEmpty(p *palette, s *session) {
	place := s.place.label()
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24)).Children(func() {
		a.dynamic(func() {
			hp := a.herdr[s.place.key()]
			var failure *herdrError
			switch {
			case !s.started:
				ui.Text(locales.ConnectToTitle(place)).Style(style.FontWeight(600), style.TextColor(p.text))
				primaryButton("connect", locales.Connect(), nil).OnClick(func() {
					a.ensureStarted(s)
				})
			case hp == nil || hp.err == nil:
				ui.Text(locales.HerdrStarting()).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted))
			case errors.Is(hp.err, errHerdrMissing):
				ui.Text(locales.HerdrMissing(place)).Style(style.FontWeight(600), style.TextColor(p.text))
				primaryButton("herdr-settings", locales.OpenHerdrSettings(), nil).OnClick(func() {
					a.openSettings(pageHerdr)
				})
			case errors.As(hp.err, &failure) && failure.Code == errServerNotRunning:
				ui.Text(locales.HerdrNotRunning(place)).Style(style.FontWeight(600), style.TextColor(p.text))
				primaryButton("start-herdr", locales.StartHerdrServer(), nil).OnClick(func() {
					a.startHerdrServer(s.place)
				})
			default:
				ui.Text(hp.err.Error()).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted))
				components.Button(locales.Retry(), components.ButtonSecondary).Key("retry-herdr").OnClick(a.act(func() {
					a.pollHerdrNow(s.place)
				}))
			}
		})
	})
}

// startHerdrServer starts herdr's server at pl, which the poller then finds.
func (a *app) startHerdrServer(pl place) {
	a.herdrAsync("start herdr server", pl, func(ctx context.Context, h herdrHost) error { return h.startServer(ctx) }, func(err error) {
		a.report(err)
		a.pollHerdrNow(pl)
	})
}

// tabIcon is the icon of a tab: the agent's logo for a pane running one.
func (a *app) tabIcon(s *session, pn *pane) *ui.SVG {
	if ed := pn.edit; ed != nil {
		if ed.folder {
			return lucide.Folder()
		}
		return fileIcon(ed.title())
	}
	if ag := a.paneAgent(pn); ag != nil {
		return agentLogo(agentProgram(ag))
	}
	if s.kind != kindHerdr {
		return a.sessionIcon(s)
	}
	return lucide.SquareTerminal()
}

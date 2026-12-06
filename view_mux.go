package main

import (
	"errors"
	"mygo-terminal/locales"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/ui"
)

// muxWorkspaces lists the workspaces of a herdr-core session under it.
func (a *app) muxWorkspaces(c *ui.Context, p *palette, s *session) {
	mp := a.mux[muxKey(s)]
	if mp == nil {
		return
	}
	for _, w := range mp.workspaces {
		selected := s == a.selected && !a.settingsOpen && s.workspace == w.id
		if workspaceRow(c, p, s, w.id, w.name, "", selected, func() {
			herdrStateMark(c, p, coreAgentsStatus(mp, w.id), mp.err != nil)
		}, func(m *ui.Menu) {
			if m.Item(locales.RenameWorkspace()).Chosen() {
				a.question, a.questionOpen = herdrQuestion{
					title: locales.RenameWorkspace(), name: w.name,
					apply: func(name string) { a.renameCoreWorkspace(s, w.id, name) },
				}, true
			}
		}) {
			a.showMuxWorkspace(s, w.id)
		}
	}
}

// coreAgentsStatus is the state the agents and commands of a herdr-core
// workspace show as, or of all of them for workspace "": an agent waiting for
// the user, else an agent working or a command running.
func coreAgentsStatus(mp *muxPlace, workspace string) agentStatus {
	status := agentIdle
	for _, it := range mp.items {
		if workspace != "" && it.workspace != workspace {
			continue
		}
		if _, running := mp.commands[it.id]; running {
			status = agentWorking
		}
		if it.agent == nil {
			continue
		}
		switch it.agent.AgentStatus {
		case agentBlocked:
			return agentBlocked
		case agentWorking:
			status = agentWorking
		case agentIdle, agentDone, agentUnknown:
		}
	}
	return status
}

// muxEmpty is the panel of a multiplexer session that has no tab: what it
// waits for, or why it can't list.
func (a *app) muxEmpty(c *ui.Context, p *palette, s *session) {
	place := s.place.label()
	mp := a.mux[muxKey(s)]
	ui.Column(c).Grow(1).Center().Gap(12).Padding(24).Children(func() {
		switch {
		case !s.started:
			ui.Text(c, locales.ConnectToTitle(place)).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "connect", locales.Connect(), nil).Clicked() {
				a.ensureStarted(s)
			}
		case mp != nil && errors.Is(mp.err, errHerdrMissing):
			ui.Text(c, locales.MuxMissing(s.kind, place)).FontWeight(600).TextColor(p.text)
		case mp != nil && mp.err != nil:
			ui.Text(c, mp.err.Error()).FontSize(textSize(c, 12)).TextColor(p.textMuted)
			if components.Button(c.Key("retry-mux"), locales.Retry(), components.ButtonSecondary).Clicked() {
				a.pollMuxNow(s)
			}
		case mp == nil || !mp.loaded || s.muxCreating > 0:
			ui.Text(c, locales.MuxStarting(s.kind)).FontSize(textSize(c, 12)).TextColor(p.textMuted)
		default:
			ui.Text(c, locales.MuxNone(s.kind, place)).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "new-mux", locales.NewTab(), nil).Clicked() {
				a.newTab(s)
			}
		}
	})
}

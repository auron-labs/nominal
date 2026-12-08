package main

import (
	"errors"
	"mygo-terminal/locales"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// muxWorkspaces lists the workspaces of a herdr-core session under it.
func (a *app) muxWorkspaces(p *palette, s *session) {
	mp := a.mux[muxKey(s)]
	if mp == nil {
		return
	}
	for _, w := range mp.workspaces {
		selected := s == a.selected && !a.settingsOpen && s.workspace == w.id
		workspaceRow(a, p, s, w.id, w.name, "", selected, func() {
			herdrStateMark(p, coreAgentsStatus(mp, w.id), mp.err != nil)
		}, func(m *ui.Menu) {
			m.Item(locales.RenameWorkspace()).OnClick(a.act(func() {
				a.question, a.questionOpen = herdrQuestion{
					title: locales.RenameWorkspace(), name: w.name,
					apply: func(name string) { a.renameCoreWorkspace(s, w.id, name) },
				}, true
			}))
		}, func() { a.showMuxWorkspace(s, w.id) })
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
func (a *app) muxEmpty(p *palette, s *session) {
	place := s.place.label()
	mp := a.mux[muxKey(s)]
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24)).Children(func() {
		switch {
		case !s.started:
			ui.Text(locales.ConnectToTitle(place)).Style(style.FontWeight(600), style.TextColor(p.text))
			primaryButton("connect", locales.Connect(), nil).OnClick(a.act(func() {
				a.ensureStarted(s)
			}))
		case mp != nil && errors.Is(mp.err, errHerdrMissing):
			ui.Text(locales.MuxMissing(s.kind, place)).Style(style.FontWeight(600), style.TextColor(p.text))
		case mp != nil && mp.err != nil:
			ui.Text(mp.err.Error()).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted))
			components.Button(locales.Retry(), components.ButtonSecondary).Key("retry-mux").OnClick(a.act(func() {
				a.pollMuxNow(s)
			}))
		case mp == nil || !mp.loaded || s.muxCreating > 0:
			ui.Text(locales.MuxStarting(s.kind)).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted))
		default:
			ui.Text(locales.MuxNone(s.kind, place)).Style(style.FontWeight(600), style.TextColor(p.text))
			primaryButton("new-mux", locales.NewTab(), nil).OnClick(a.act(func() {
				a.newTab(s)
			}))
		}
	})
}

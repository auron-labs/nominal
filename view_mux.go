package main

import (
	"errors"
	"nominal/locales"
	"slices"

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
		id := w.id
		// The row outlasts this list: it reads the place anew.
		workspaceRow(a, p, s, id, func() (string, string) {
			w := coreWorkspace(a.mux[muxKey(s)], id)
			return w.shown(), w.branch
		}, func() {
			if mp := a.mux[muxKey(s)]; mp != nil {
				n := 0
				for _, it := range mp.items {
					if it.workspace == id {
						n += mp.attention.alerts[it.id]
					}
				}
				alertBadge(p, n)
				herdrStateMark(p, coreAgentsStatus(mp, id), mp.err != nil)
			}
		}, func(m *ui.Menu) {
			m.Item(locales.RenameWorkspace()).OnClick(a.act(func() {
				name := coreWorkspace(a.mux[muxKey(s)], id).shown()
				a.question, a.questionOpen = herdrQuestion{
					title: locales.RenameWorkspace(), name: name, was: name,
					apply: func(name string) { a.renameCoreWorkspace(s, id, name) },
				}, true
			}))
			m.Item(locales.CloseWorkspace()).OnClick(a.act(func() { a.askCloseCoreWorkspace(s, id) }))
		}, func() { a.showMuxWorkspace(s, id) })
	}
}

// coreWorkspace is the listed herdr-core workspace id, or an empty one.
func coreWorkspace(mp *muxPlace, id string) muxWorkspace {
	if mp == nil {
		return muxWorkspace{}
	}
	if i := slices.IndexFunc(mp.workspaces, func(w muxWorkspace) bool { return w.id == id }); i >= 0 {
		return mp.workspaces[i]
	}
	return muxWorkspace{}
}

// coreAgentsStatus is the state the agents and commands of a herdr-core
// workspace show as, or of all of them for workspace "": an agent waiting for
// the user, else an agent working, else a command running, else an agent done.
func coreAgentsStatus(mp *muxPlace, workspace string) agentStatus {
	status := agentIdle
	for _, it := range mp.items {
		if workspace != "" && it.workspace != workspace {
			continue
		}
		if _, running := mp.commands[it.id]; running && agentRank(agentRunning) < agentRank(status) {
			status = agentRunning
		}
		if it.agent != nil && agentRank(it.agent.AgentStatus) < agentRank(status) {
			status = it.agent.AgentStatus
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

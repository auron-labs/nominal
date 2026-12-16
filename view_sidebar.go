package main

import (
	"cmp"
	"nominal/locales"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// The sidebar's filter segments, in the order they show.
const (
	filterAll = iota
	filterHerdr
	filterSSH
	filterLocal
)

// homeFolder is where a new session starts: the account's home on any place.
const homeFolder = "~"

// placeGroup is a place with the sessions the filter shows on it.
type placeGroup struct {
	place    place
	sessions []*session
}

func (a *app) inFilter(s *session) bool {
	switch a.filter {
	case filterHerdr:
		return s.kind == kindHerdr
	case filterSSH:
		return s.place.kind == placeRemote
	case filterLocal:
		return s.place.kind != placeRemote
	}
	return true
}

// placeGroups lists the places that have a session shown by the filter: this
// computer, then WSL distributions, then remotes, each by name.
func (a *app) placeGroups() []placeGroup { return a.groupPlaces(a.inFilter) }

// allPlaceGroups lists every place with a session, in placeGroups' order.
func (a *app) allPlaceGroups() []placeGroup {
	return a.groupPlaces(func(*session) bool { return true })
}

func (a *app) groupPlaces(include func(*session) bool) []placeGroup {
	var groups []placeGroup
	for _, s := range a.sessions {
		if !include(s) {
			continue
		}
		i := slices.IndexFunc(groups, func(g placeGroup) bool { return g.place.key() == s.place.key() })
		if i < 0 {
			groups = append(groups, placeGroup{place: s.place})
			i = len(groups) - 1
		}
		groups[i].sessions = append(groups[i].sessions, s)
	}
	slices.SortStableFunc(groups, func(x, y placeGroup) int {
		if x.place.kind != y.place.kind {
			return cmp.Compare(x.place.kind, y.place.kind)
		}
		return strings.Compare(strings.ToLower(x.place.label()), strings.ToLower(y.place.label()))
	})
	return groups
}

// sidebar lists the open sessions by place.
func (a *app) sidebar(p *palette) {
	ui.Column().Style(style.Width(sidebarWidth), style.NoShrink(true), style.Padding(8, 8, 12, 8), style.Gap(2)).DragWindow().Children(func() {
		a.sidebarHeader()
		a.filterTrack(p)
		ui.ScrollView().TrackScroll(a.scrollFor("sidebar")).Style(style.Grow(1), style.MinHeight(0)).Scrollbars(false).Children(func() {
			// Rows stay while the list keeps its shape, so a menu open on one
			// isn't closed by every change of the app; they follow the rest.
			keyed(a, a.sidebarShape, func(string) {
				ui.Column().Style(style.Gap(2)).Children(func() {
					for _, g := range a.placeGroups() {
						if _, ok := a.sandboxOf(g.place); ok {
							a.sandboxHeader(p, g.place)
						} else {
							a.dynamic(func() { a.placeHeader(p, g.place) })
						}
						for _, s := range g.sessions {
							a.sessionRow(p, s)
							switch s.kind {
							case kindHerdr:
								a.herdrChildren(p, s)
							case kindHerdrCore:
								a.muxWorkspaces(p, s)
							}
						}
					}
				})
			})
		})
		a.agentList(p)
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(p.border))
		a.sidebarFooter(p)
	})
}

// sidebarShape names the rows the sidebar lists: places, sessions and their
// workspaces, in order.
func (a *app) sidebarShape() string {
	var b strings.Builder
	for _, g := range a.placeGroups() {
		b.WriteString("\x00p" + g.place.key())
		if _, ok := a.sandboxOf(g.place); ok {
			b.WriteString("\x00sandbox")
		}
		for _, s := range g.sessions {
			b.WriteString("\x00s" + strconv.Itoa(s.id))
			switch hp, mp := a.herdr[s.place.key()], a.mux[muxKey(s)]; {
			case s.kind == kindHerdr && hp != nil && hp.snap != nil:
				for _, w := range hp.snap.Workspaces {
					b.WriteString("\x00w" + w.ID)
				}
			case s.kind == kindHerdrCore && mp != nil:
				for _, w := range mp.workspaces {
					b.WriteString("\x00w" + w.id)
				}
			}
		}
	}
	return b.String()
}

// filterTrack chooses which sessions the sidebar lists.
func (a *app) filterTrack(p *palette) {
	labels := []string{locales.FilterAll(), locales.FilterHerdr(), locales.FilterSSH(), locales.FilterLocal()}
	segmentedTrack(p, "filter", mirror(a, &a.filter), labels, locales.FilterSessions(), p.panel, 28, 12).Style(style.Margin(4, 0))
}

func (a *app) sidebarToggle() {
	components.IconButton(lucide.PanelLeft(), locales.ToggleSidebar(), components.IconButtonPlain).Key("sidebar-toggle").OnClick(a.act(func() {
		a.sidebarHidden = !a.sidebarHidden
	}))
}

func (a *app) sidebarHeader() {
	c := ui.Current()
	left := float32(0)
	if runtime.GOOS == "darwin" {
		left = ui.Untrack(func() float32 { return c.TitleBar().Get().Left })
	}
	ui.Row().Style(style.Height(36), style.NoShrink(true), style.Padding(0, 0, 0, left), style.Gap(4), style.Align(style.Center)).Children(func() {
		a.sidebarToggle()
		ui.Spacer()
		components.IconButton(lucide.Search(), locales.Search(), components.IconButtonPlain).Key("search").OnClick(a.act(a.openPalette))
		components.IconButton(lucide.Plus(), locales.NewSession(), components.IconButtonPlain).Key("new-session").OnClick(a.act(a.openNewSession))
	})
}

func (a *app) sidebarFooter(p *palette) {
	ui.Row().Style(style.Height(36), style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
		add := ui.ButtonBase().Key("footer-new-session").Style(style.Height(28), style.Padding(0, 8), style.Gap(8), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(locales.NewSession())
		add.Children(func() {
			ui.Icon(lucide.Plus()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted))
			ui.Text(locales.NewSession()).Style(style.FontSize(textSize(13)), style.TextColor(p.textMuted), style.SingleLine(true))
		})
		add.OnClick(a.act(a.openNewSession))
		ui.Spacer()
		components.IconButton(lucide.Settings(), locales.Settings(), components.IconButtonPlain).Key("settings").AccessSelected(live(a, func() bool { return a.settingsOpen })).OnClick(a.act(func() {
			a.openSettings(a.settingsPage)
		}))
	})
}

// placeHeader names a place, and for a remote its account, environment label
// and connection.
func (a *app) placeHeader(p *palette, pl place) {
	row := ui.Row().Key("place:"+pl.key()).Style(style.Height(36), style.NoShrink(true), style.Padding(0, 8, 6, 8), style.Align(style.End))
	r := pl.remote
	row.Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Height(16), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(placeIcon(pl)).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.NoShrink(true))
			ui.Text(pl.label()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true))
			if r != nil {
				ui.Text(r.User+"@"+r.Host).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				if r.Label != "" {
					labelChip(p, r.Label)
				}
			}
			ui.Spacer()
			if r != nil {
				stateDot(statusColor(p, a.placeStatus(pl)))
			}
		})
	})
}

// loadColor is the colour of a meter at percent: muted, then warning from
// warn, then failed from loadDanger.
func loadColor(p *palette, percent, warn float64) style.Color {
	switch {
	case percent >= loadDanger:
		return p.failed
	case percent >= warn:
		return p.connecting
	}
	return p.textMuted
}

// stateDot is a connection's coloured dot in the 16px slot the rows share.
func stateDot(color style.Color) {
	ui.Row().Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(color))
	})
}

// labelChip marks a remote's environment: prod in red, others muted.
func labelChip(p *palette, label string) {
	color := p.textMuted
	if label == labelProd {
		color = p.failed
	}
	ui.Row().Style(style.Height(16), style.Padding(0, 4), style.Radius(radiusXs), style.BorderWidth(1), style.BorderColor(color), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text(label).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true))
	})
}

func (a *app) sessionRow(p *palette, s *session) {
	selected := live(a, func() bool { return s == a.selected && !a.settingsOpen && s.workspace == "" })
	row := ui.ButtonBase().Key(s.id).Style(style.Height(40), style.NoShrink(true), style.Padding(0, 8), style.Gap(10), style.Align(style.Center), style.Radius(radiusSm),
		style.When(selected, style.Background(p.raised)), style.When(func() bool { return !selected() }, style.Hover(style.Background(p.hover)))).
		Label(live(a, s.title)).AccessSelected(selected)
	row.OnClick(a.act(func() {
		a.selectSession(s)
	}))
	menu := func(m *ui.Menu) {
		if s.kind == kindSetup {
			m.Item(locales.CloseTab()).OnClick(a.act(func() { a.closeSession(s) }))
			return
		}
		m.Item(locales.NewTab()).OnClick(a.act(func() {
			a.selectSession(s)
			a.newTab(s)
		}))
		if hasWorkspaces(s.kind) && s.started {
			m.Item(locales.NewWorkspace()).OnClick(a.act(func() { a.newWorkspace(s) }))
		}
		if s.kind == kindHerdr && a.canCreateWorktree(s) {
			m.Item(locales.NewWorktree()).OnClick(a.act(func() {
				a.selectSession(s)
				a.openWorktree(s)
			}))
		}
		if hasWorkspaces(s.kind) {
			m.Item(muteLabel(s.muted)).OnClick(a.act(func() { a.toggleSessionMute(s) }))
		}
		m.Item(locales.CloseSession()).OnClick(a.act(func() {
			a.requestCloseSession(s)
		}))
	}
	row.PopoverMenu(menu)
	row.Children(func() {
		a.dynamic(func() {
			iconColor := p.textMuted
			weight := 400
			if selected() {
				iconColor, weight = p.text, 600
			}
			ui.Icon(a.sessionIcon(s)).Style(style.Width(16), style.Height(16), style.TextColor(iconColor), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(s.title()).Style(style.FontSize(textSize(13)), style.FontWeight(style.Weight(weight)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(a.sessionSubtitle(s)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true)).TruncateMiddle()
			})
		})
		a.when(selected, func() {
			components.IconButton(lucide.Ellipsis(), locales.More(), components.IconButtonPlain).Key("session-menu").PopoverMenuButton(menu)
		})
		a.dynamic(func() { a.sessionMarks(p, s) })
	})
}

// sessionMarks are the marks trailing a session's row: muted, its alerts, and
// its state.
func (a *app) sessionMarks(p *palette, s *session) {
	if s.kind == kindSetup {
		setupMark(p, s.setup)
		return
	}
	if s.muted {
		mutedMark(p)
	}
	alertBadge(p, s.alerts())
	if s.kind == kindHerdr {
		status, failed := a.herdrState(s)
		herdrStateMark(p, status, failed)
		return
	}
	if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && mp != nil {
		if status := coreAgentsStatus(mp, ""); status != agentIdle {
			herdrStateMark(p, status, false)
			return
		}
	}
	stateDot(statusColor(p, s.status()))
}

// alertBadge counts the alerts of a session or workspace row, if it has any.
func alertBadge(p *palette, n int) {
	if n == 0 {
		return
	}
	label := strconv.Itoa(n)
	if n > 9 {
		label = "9+"
	}
	ui.Row().Style(style.Height(16), style.MinWidth(16), style.Padding(0, 4), style.Radius(999), style.Background(p.badge), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text(label).Style(style.FontSize(textSize(9)), style.FontWeight(700), style.TextColor(p.onBadge))
	})
}

// mutedMark shows that the notifications of a session's or tab's agents are off.
func mutedMark(p *palette) {
	ui.Icon(lucide.BellOff()).Style(style.Width(12), style.Height(12), style.TextColor(p.textSubtle), style.NoShrink(true))
}

func muteLabel(muted bool) string {
	if muted {
		return locales.UnmuteNotifications()
	}
	return locales.MuteNotifications()
}

// sessionSubtitle is what the session runs and where, or how many terminals
// it has.
func (a *app) sessionSubtitle(s *session) string {
	if s.kind == kindSetup {
		return setupSummary(s.setup)
	}
	if s.kind == kindHerdr {
		return a.herdrSubtitle(s)
	}
	if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && mp != nil && mp.loaded {
		return locales.WorkspaceCount(len(mp.workspaces))
	}
	n := 0
	for _, t := range s.tabs {
		if t.panes[0].edit == nil {
			n++
		}
	}
	if n > 1 || isMux(s.kind) {
		return locales.SessionTerminals(a.kindName(s), n)
	}
	folder := s.dir()
	if folder == "" {
		folder = homeFolder
	}
	return locales.SessionCaption(a.kindName(s), folder)
}

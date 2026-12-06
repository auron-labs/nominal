package main

import (
	"cmp"
	"mygo-terminal/locales"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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
func (a *app) placeGroups() []placeGroup {
	var groups []placeGroup
	for _, s := range a.sessions {
		if !a.inFilter(s) {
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
func (a *app) sidebar(c *ui.Context, p *palette) {
	ui.Column(c).Width(sidebarWidth).Shrink(0).Padding(8, 8, 12, 8).Gap(2).DragWindow().Children(func() {
		a.sidebarHeader(c)
		a.filterTrack(c, p)
		ui.Scroll(c).Grow(1).MinHeight(0).Scrollbars(false).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				for _, g := range a.placeGroups() {
					a.placeHeader(c, p, g.place)
					a.portChips(c, p, g.place)
					for _, s := range g.sessions {
						a.sessionRow(c, p, s)
						switch s.kind {
						case kindHerdr:
							a.herdrChildren(c, p, s)
						case kindHerdrCore:
							a.muxWorkspaces(c, p, s)
						}
					}
				}
			})
		})
		a.agentList(c, p)
		ui.Box(c).Height(1).Shrink(0).Background(p.border)
		a.sidebarFooter(c, p)
	})
}

// filterTrack chooses which sessions the sidebar lists.
func (a *app) filterTrack(c *ui.Context, p *palette) {
	labels := []string{locales.FilterAll(), locales.FilterHerdr(), locales.FilterSSH(), locales.FilterLocal()}
	segmentedTrack(c, p, "filter", &a.filter, labels, locales.FilterSessions(), p.panel, 28, 12).Margin(4, 0)
}

func (a *app) sidebarToggle(c *ui.Context) {
	if components.IconButton(c.Key("sidebar-toggle"), lucide.PanelLeft(), locales.ToggleSidebar(), components.IconButtonPlain).Size(28, 28).Clicked() {
		a.sidebarHidden = !a.sidebarHidden
	}
}

func (a *app) sidebarHeader(c *ui.Context) {
	left := float32(0)
	if runtime.GOOS == "darwin" {
		left = c.TitleBar().Left
	}
	ui.Row(c).Height(36).Shrink(0).Padding(0, 0, 0, left).Gap(4).AlignItems(ui.Center).Children(func() {
		a.sidebarToggle(c)
		ui.Spacer(c)
		if components.IconButton(c.Key("search"), lucide.Search(), locales.Search(), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.openPalette()
		}
		if components.IconButton(c.Key("new-session"), lucide.Plus(), locales.NewSession(), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.openNewSession()
		}
	})
}

func (a *app) sidebarFooter(c *ui.Context, p *palette) {
	ui.Row(c).Height(36).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
		add := ui.ButtonBase(c.Key("footer-new-session")).Height(28).Padding(0, 8).Gap(8).AlignItems(ui.Center).Radius(radiusSm).Label(locales.NewSession())
		if add.Hovered() {
			add.Background(p.hover)
		}
		add.Children(func() {
			ui.Icon(c, lucide.Plus()).Size(14, 14).TextColor(p.textMuted)
			ui.Text(c, locales.NewSession()).FontSize(textSize(c, 13)).TextColor(p.textMuted).SingleLine()
		})
		if add.Clicked() {
			a.openNewSession()
		}
		ui.Spacer(c)
		if components.IconButton(c.Key("settings"), lucide.Settings(), locales.Settings(), components.IconButtonPlain).Size(28, 28).AccessSelected(a.settingsOpen).Clicked() {
			a.openSettings(a.settingsPage)
		}
	})
}

// placeHeader names a place, and for a remote its account, environment label
// and connection.
func (a *app) placeHeader(c *ui.Context, p *palette, pl place) {
	row := ui.Row(c.Key("place:"+pl.key())).Height(36).Shrink(0).Padding(0, 8, 6, 8).AlignItems(ui.End)
	r := pl.remote
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Height(16).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, placeIcon(pl)).Size(12, 12).TextColor(p.textMuted).Shrink(0)
			ui.Text(c, pl.label()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textMuted).SingleLine().Ellipsis("…").Shrink(0)
			if r != nil {
				ui.Text(c, r.User+"@"+r.Host).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().Ellipsis("…").MinWidth(0)
				if r.Label != "" {
					labelChip(c, p, r.Label)
				}
			}
			ui.Spacer(c)
			a.loadMeter(c, p, pl)
			if r != nil {
				stateDot(c, statusColor(p, a.placeStatus(pl)))
			}
		})
	})
}

// loadMeter shows a place's CPU as a sparkline and its memory as a bar, and
// nothing until the place has been read.
func (a *app) loadMeter(c *ui.Context, p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil || !l.have || l.failed {
		return
	}
	ui.Row(c.Key("load:" + pl.key())).Shrink(0).Gap(6).AlignItems(ui.End).Tooltip(l.tooltip()).Children(func() {
		ui.Row(c).Gap(1).Height(12).AlignItems(ui.End).Children(func() {
			for i := range loadSamples {
				bar := ui.Box(c).Width(2).Height(2).Radius(1).Background(p.border)
				if j := i - (loadSamples - len(l.cpu)); j >= 0 {
					bar.Height(max(2, 12*float32(l.cpu[j])/100)).Background(loadColor(p, l.cpu[j], cpuWarn))
				}
			}
		})
		mem := l.memoryPercent()
		ui.Row(c).Size(24, 4).Radius(2).Background(p.border).Margin(0, 0, 4, 0).Children(func() {
			ui.Box(c).Width(24 * float32(mem) / 100).Height(4).Radius(2).Background(loadColor(p, mem, memoryWarn))
		})
	})
}

// loadColor is the colour of a meter at percent: muted, then warning from
// warn, then failed from loadDanger.
func loadColor(p *palette, percent, warn float64) ui.Color {
	switch {
	case percent >= loadDanger:
		return p.failed
	case percent >= warn:
		return p.connecting
	}
	return p.textMuted
}

// stateDot is a connection's coloured dot in the 16px slot the rows share.
func stateDot(c *ui.Context, color ui.Color) {
	ui.Row(c).Size(16, 16).Shrink(0).Center().Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(color)
	})
}

// labelChip marks a remote's environment: prod in red, others muted.
func labelChip(c *ui.Context, p *palette, label string) {
	color := p.textMuted
	if label == labelProd {
		color = p.failed
	}
	ui.Row(c).Height(16).Padding(0, 4).Radius(radiusXs).Border(1, color).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(textSize(c, 11)).TextColor(color).SingleLine()
	})
}

func (a *app) sessionRow(c *ui.Context, p *palette, s *session) {
	selected := s == a.selected && !a.settingsOpen && s.workspace == ""
	row := ui.ButtonBase(c.Key(s.id)).Height(40).Shrink(0).Padding(0, 8).Gap(10).AlignItems(ui.Center).Radius(radiusSm).Label(s.title()).AccessSelected(selected)
	switch {
	case selected:
		row.Background(p.raised)
	case row.Hovered():
		row.Background(p.hover)
	}
	if row.Clicked() {
		a.selectSession(s)
	}
	menu := func(m *ui.Menu) {
		if m.Item(locales.NewTab()).Chosen() {
			a.selectSession(s)
			a.newTab(s)
		}
		if hasWorkspaces(s.kind) && s.started && m.Item(locales.NewWorkspace()).Chosen() {
			a.newWorkspace(s)
		}
		if s.kind == kindHerdr && a.canCreateWorktree(s) && m.Item(locales.NewWorktree()).Chosen() {
			a.selectSession(s)
			a.openWorktree(s)
		}
		if hasWorkspaces(s.kind) && m.Item(muteLabel(s.muted)).Chosen() {
			a.toggleSessionMute(s)
		}
		if m.Item(locales.CloseSession()).Chosen() {
			a.requestCloseSession(s)
		}
	}
	row.PopoverMenu(menu)
	row.Children(func() {
		iconColor := p.textMuted
		weight := 400
		if selected {
			iconColor, weight = p.text, 600
		}
		ui.Icon(c, a.sessionIcon(s)).Size(16, 16).TextColor(iconColor).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, s.title()).FontSize(textSize(c, 13)).FontWeight(weight).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, a.sessionSubtitle(s)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().TruncateMiddle()
		})
		if selected {
			components.IconButton(c.Key("session-menu"), lucide.Ellipsis(), locales.More(), components.IconButtonPlain).Size(28, 28).Shrink(0).PopoverMenuButton(menu)
		}
		if s.muted {
			mutedMark(c, p)
		}
		if n := s.alerts(); n > 0 {
			label := strconv.Itoa(n)
			if n > 9 {
				label = "9+"
			}
			ui.Row(c).Height(16).MinWidth(16).Padding(0, 4).Radius(999).Background(p.badge).Center().Shrink(0).Children(func() {
				ui.Text(c, label).FontSize(textSize(c, 9)).FontWeight(700).TextColor(p.onBadge)
			})
		}
		if s.kind == kindHerdr {
			status, failed := a.herdrState(s)
			herdrStateMark(c, p, status, failed)
			return
		}
		if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && mp != nil {
			if status := coreAgentsStatus(mp, ""); status != agentIdle {
				herdrStateMark(c, p, status, false)
				return
			}
		}
		stateDot(c, statusColor(p, s.status()))
	})
}

// mutedMark shows that the notifications of a session's or tab's agents are off.
func mutedMark(c *ui.Context, p *palette) {
	ui.Icon(c, lucide.BellOff()).Size(12, 12).TextColor(p.textSubtle).Shrink(0)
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
	if s.kind == kindHerdr {
		return a.herdrSubtitle(s)
	}
	if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && mp != nil && mp.loaded {
		return locales.WorkspaceCount(len(mp.workspaces))
	}
	if n := len(s.tabs); n > 1 || isMux(s.kind) {
		return locales.SessionTerminals(a.kindName(s), n)
	}
	folder := s.folder
	if folder == "" {
		folder = homeFolder
	}
	return locales.SessionCaption(a.kindName(s), folder)
}

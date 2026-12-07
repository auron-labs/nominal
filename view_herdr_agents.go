package main

import (
	"cmp"
	"mygo-terminal/locales"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// agentListHeight is how tall the sidebar's agent list grows before it
// scrolls.
const agentListHeight = 220

// How the sidebar's agent list is ordered.
const (
	agentsGrouped = iota // needing you, then working, then idle
	agentsByPlace        // by place, as the sidebar lists them
)

// agentList lists the agents of the open herdr projects above the sidebar's
// footer, those needing the user first unless ordered by place.
func (a *app) agentList(c *ui.Context, p *palette) {
	if !a.prefs.Get().HerdrShowAttention {
		return
	}
	var agents []projectPane
	for _, pp := range a.projectPanes() {
		if pp.agent != nil {
			agents = append(agents, pp)
		}
	}
	if len(agents) == 0 {
		return
	}
	if a.agentOrder == agentsByPlace {
		places := a.allPlaceGroups()
		slices.SortStableFunc(agents, func(x, y projectPane) int {
			at := func(pp projectPane) int {
				return slices.IndexFunc(places, func(g placeGroup) bool { return g.place.key() == pp.session.place.key() })
			}
			return cmp.Compare(at(x), at(y))
		})
	} else {
		slices.SortStableFunc(agents, func(x, y projectPane) int {
			return cmp.Compare(agentRank(x.agent.AgentStatus), agentRank(y.agent.AgentStatus))
		})
	}
	orders := []string{locales.AgentsGrouped(), locales.AgentsByPlace()}
	ui.Column(c.Key("agents")).Shrink(0).Padding(4, 0, 4, 0).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		ui.Row(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.AgentsSection()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
			ui.Spacer(c)
			order := ui.ButtonBase(c.Key("agent-order")).Height(22).Padding(0, 4).Gap(4).Radius(radiusXs).AlignItems(ui.Center).Label(locales.AgentsOrder())
			if order.Hovered() {
				order.Background(p.hover)
			}
			order.Children(func() {
				ui.Text(c, orders[a.agentOrder]).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				ui.Icon(c, lucide.ChevronDown()).Size(12, 12).TextColor(p.textMuted)
			})
			order.PopoverMenuButton(func(m *ui.Menu) {
				for i, label := range orders {
					if m.Item(label).Checked(i == a.agentOrder).Chosen() {
						a.agentOrder = i
					}
				}
			})
		})
		ui.Scroll(c.Key("agent-rows")).MaxHeight(agentListHeight).Scrollbars(false).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				for _, pp := range agents {
					a.agentRow(c, p, pp)
				}
			})
		})
	})
}

// agentRow names an agent's workspace and task, the agent and its place;
// clicking it shows its pane.
func (a *app) agentRow(c *ui.Context, p *palette, pp projectPane) {
	project := pp.workspace.Label
	named := project
	// Agents of one workspace are told apart by their tabs.
	if pp.tabs > 1 {
		named = locales.SessionCaption(project, pp.title)
	}
	program := agentProgram(pp.agent)
	place := pp.session.place.label()
	unread := a.unread(pp.session, pp.pane.ID)
	detail := locales.SessionCaption(agentName(pp.agent), agentStateLabel(pp.agent.AgentStatus))
	if pp.session.place.kind != placeLocal {
		detail = locales.SessionCaption(place, detail)
	}
	label := locales.SessionCaption(named, detail)
	if unread {
		label = locales.SessionCaption(label, locales.AgentUnread())
	}
	row := ui.ButtonBase(c.Key("agent:"+pp.session.place.key()+":"+pp.pane.ID)).Height(46).Shrink(0).Padding(0, 8, 0, 4).Gap(4).
		AlignItems(ui.Start).Radius(radiusSm).Label(label)
	if row.Hovered() {
		row.Background(p.hover)
	}
	if row.Clicked() {
		a.showProjectPane(pp)
	}
	row.Children(func() {
		ui.Column(c).PaddingTop(6).Shrink(0).Children(func() {
			herdrStateMark(c, p, pp.agent.AgentStatus, false)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).PaddingTop(6).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, project).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(0).MaxWidth(140)
				ui.Text(c, pp.agent.Title).FontSize(textSize(c, 13)).TextColor(p.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if unread {
					ui.Row(c).Size(8, 8).Shrink(0).Radius(4).Background(p.badge)
				}
			})
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, agentLogo(program)).Size(11, 11).TextColor(p.textMuted).Shrink(0)
				ui.Text(c, program).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
				ui.Spacer(c)
				ui.Text(c, place).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().Ellipsis("…").Shrink(0).MaxWidth(120)
			})
		})
	})
}

// newTabButton is the tab bar's +: it opens a tab, or for a herdr session that
// asks which agent to start, a menu of what the tab can be.
func (a *app) newTabButton(c *ui.Context, s *session) {
	plus := components.IconButton(c.Key("new-tab"), lucide.Plus(), locales.NewTab(), components.IconButtonPlain).Size(28, 28).Shrink(0)
	if s.kind != kindHerdr || a.prefs.Get().HerdrDefaultAgent != agentAsk {
		if plus.Clicked() {
			a.newTab(s)
		}
		return
	}
	plus.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(locales.ViewTerminal()).Chosen() {
			a.newHerdrTab(s, "")
		}
		m.Separator()
		for _, k := range herdrAgentKinds {
			if m.Item(k.name).Chosen() {
				a.newHerdrTab(s, k.kind)
			}
		}
	})
}

// worktreeForm is the state of the New worktree sheet.
type worktreeForm struct {
	session *session
	branch  string
	err     string
}

func (a *app) openWorktree(s *session) {
	a.worktree, a.worktreeOpen = worktreeForm{session: s}, true
}

func (a *app) worktreeSheet(c *ui.Context, p *palette) {
	f := &a.worktree
	repo := ""
	if f.session != nil {
		if _, w := a.herdrView(f.session); w != nil && w.Worktree != nil {
			root := w.Worktree.RepoRoot
			repo = root[strings.LastIndexAny(root, `/\`)+1:]
		}
	}
	sheet(c, p, &a.worktreeOpen, 400, locales.NewWorktree(), func() {
		sheetHeader(c, p, locales.NewWorktree(), locales.WorktreeSubtitle(repo))
		submitted := false
		field(c, p, "branch", locales.FieldBranch(), &f.branch, func(in ui.Element) {
			in.AutoFocus().Placeholder("feat/export-guard")
			submitted = in.Submitted()
		})
		if f.err != "" {
			ui.Text(c, f.err).FontSize(textSize(c, 11)).TextColor(p.failed).Wrap().Role(ui.RoleStatus)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if primaryButton(c, "create", locales.Create(), nil).Clicked() || submitted {
				branch := strings.TrimSpace(f.branch)
				if branch == "" {
					f.err = locales.BranchRequired()
					return
				}
				a.worktreeOpen = false
				a.createWorktree(f.session, branch)
			}
			if raisedButton(c, p, "cancel", nil, locales.Cancel()).Padding(0, 16).Clicked() {
				a.worktreeOpen = false
			}
		})
	})
}

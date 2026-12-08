package main

import (
	"cmp"
	"mygo-terminal/locales"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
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
func (a *app) agentList(p *palette) {
	a.dynamic(func() {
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
		ui.Column().Key("agents").Style(style.NoShrink(true), style.Padding(4, 0, 4, 0), style.Gap(2), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Height(28), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
				ui.Text(locales.AgentsSection()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
				ui.Spacer()
				order := ui.ButtonBase().Key("agent-order").Style(style.Height(22), style.Padding(0, 4), style.Gap(4), style.Radius(radiusXs), style.Align(style.Center), style.Hover(style.Background(p.hover))).Label(locales.AgentsOrder())
				order.Children(func() {
					ui.Text(orders[a.agentOrder]).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
					ui.Icon(lucide.ChevronDown()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted))
				})
				order.PopoverMenuButton(func(m *ui.Menu) {
					for i, label := range orders {
						m.Item(label).Checked(i == a.agentOrder).OnClick(a.act(func() {
							a.agentOrder = i
						}))
					}
				})
			})
			ui.ScrollView().Key("agent-rows").TrackScroll(a.scrollFor("agent-rows")).Style(style.MaxHeight(agentListHeight)).Scrollbars(false).Children(func() {
				ui.Column().Style(style.Gap(2)).Children(func() {
					for _, pp := range agents {
						a.agentRow(p, pp)
					}
				})
			})
		})
	})
}

// agentRow names an agent's workspace and task, the agent and its place;
// clicking it shows its pane.
func (a *app) agentRow(p *palette, pp projectPane) {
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
	row := ui.ButtonBase().Key("agent:"+pp.session.place.key()+":"+pp.pane.ID).Style(style.Height(46), style.NoShrink(true), style.Padding(0, 8, 0, 4), style.Gap(4), style.Align(style.Start), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(label)
	row.OnClick(a.act(func() {
		a.showProjectPane(pp)
	}))
	row.Children(func() {
		ui.Column().Style(style.Padding(6, 0, 0, 0), style.NoShrink(true)).Children(func() {
			herdrStateMark(p, pp.agent.AgentStatus, false)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Padding(6, 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(project).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true), style.MaxWidth(140))
				ui.Text(pp.agent.Title).Style(style.FontSize(textSize(13)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if unread {
					ui.Row().Style(style.Width(8), style.Height(8), style.NoShrink(true), style.Radius(4), style.Background(p.badge))
				}
			})
			ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				ui.Icon(agentLogo(program)).Style(style.Width(11), style.Height(11), style.TextColor(p.textMuted), style.NoShrink(true))
				ui.Text(program).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				ui.Spacer()
				ui.Text(place).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true), style.MaxWidth(120))
			})
		})
	})
}

// newTabButton is the tab bar's +: it opens a tab, or for a herdr session that
// asks which agent to start, a menu of what the tab can be.
func (a *app) newTabButton(s *session) {
	plus := components.IconButton(lucide.Plus(), locales.NewTab(), components.IconButtonPlain).Key("new-tab")
	if s.kind != kindHerdr || a.prefs.Get().HerdrDefaultAgent != agentAsk {
		plus.OnClick(a.act(func() { a.newTab(s) }))
		return
	}
	plus.PopoverMenuButton(func(m *ui.Menu) {
		m.Item(locales.ViewTerminal()).OnClick(a.act(func() {
			a.newHerdrTab(s, "")
		}))
		m.Separator()
		for _, k := range herdrAgentKinds {
			m.Item(k.name).OnClick(a.act(func() {
				a.newHerdrTab(s, k.kind)
			}))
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
	a.changed()
}

func (a *app) worktreeSheet(p *palette) {
	f := &a.worktree
	create := a.act(func() {
		branch := strings.TrimSpace(f.branch)
		if branch == "" {
			f.err = locales.BranchRequired()
			return
		}
		a.worktreeOpen = false
		a.createWorktree(f.session, branch)
	})
	a.sheet(p, &a.worktreeOpen, 400, locales.NewWorktree, func() {
		repo := ""
		if f.session != nil {
			if _, w := a.herdrView(f.session); w != nil && w.Worktree != nil {
				root := w.Worktree.RepoRoot
				repo = root[strings.LastIndexAny(root, `/\`)+1:]
			}
		}
		sheetHeader(p, locales.NewWorktree(), locales.WorktreeSubtitle(repo))
		branch := field(p, "branch", locales.FieldBranch(), mirror(a, &f.branch), func(in *components.TextBoxControl) {
			in.AutoFocus().Placeholder("feat/export-guard")
			in.OnSubmit(create)
		})
		_ = branch
		a.dynamic(func() {
			if f.err != "" {
				ui.Text(f.err).Style(style.FontSize(textSize(11)), style.TextColor(p.failed)).Role(ui.RoleStatus)
			}
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			primaryButton("create", locales.Create(), nil).OnClick(create)
			raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
				a.worktreeOpen = false
			}))
		})
	})
}

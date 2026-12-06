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

// agentList lists the agents of the open herdr projects above the sidebar's
// footer, those needing the user first.
func (a *app) agentList(c *ui.Context, p *palette) {
	if !a.prefs.Get().HerdrShowAttention {
		return
	}
	var agents []projectPane
	blocked := 0
	for _, pp := range a.projectPanes() {
		if pp.agent == nil {
			continue
		}
		agents = append(agents, pp)
		if pp.blocked() {
			blocked++
		}
	}
	if len(agents) == 0 {
		return
	}
	slices.SortStableFunc(agents, func(x, y projectPane) int {
		return cmp.Compare(agentRank(x.agent.AgentStatus), agentRank(y.agent.AgentStatus))
	})
	ui.Column(c.Key("agents")).Shrink(0).Padding(4, 0, 4, 0).Gap(2).Children(func() {
		ui.Row(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.AgentsSection()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
			ui.Spacer(c)
			count := locales.AgentCount(len(agents))
			if blocked > 0 {
				count = locales.AttentionCount(blocked, len(agents))
			}
			ui.Text(c, count).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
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

// agentRow names an agent's project, the agent and its state; clicking it
// shows its pane.
func (a *app) agentRow(c *ui.Context, p *palette, pp projectPane) {
	project := pp.workspace.Label
	// Agents of one workspace are told apart by their tabs.
	if pp.tabs > 1 {
		project = locales.SessionCaption(project, pp.title)
	}
	detail := locales.SessionCaption(agentName(pp.agent), agentStateLabel(pp.agent.AgentStatus))
	if pp.session.place.kind != placeLocal {
		detail = locales.SessionCaption(pp.session.place.label(), detail)
	}
	unread := a.unread(pp.session, pp.pane.ID)
	label := locales.SessionCaption(project, detail)
	if unread {
		label = locales.SessionCaption(label, locales.AgentUnread())
	}
	row := ui.ButtonBase(c.Key("agent:"+pp.session.place.key()+":"+pp.pane.ID)).Height(42).Shrink(0).Padding(0, 8).Gap(10).
		AlignItems(ui.Center).Radius(radiusSm).Label(label)
	if row.Hovered() {
		row.Background(p.hover)
	}
	if row.Clicked() {
		a.showProjectPane(pp)
	}
	row.Children(func() {
		ui.Row(c).Size(22, 22).Shrink(0).Radius(radiusXs).Background(p.raised).Center().Children(func() {
			ui.Icon(c, lucide.Bot()).Size(14, 14).TextColor(p.textMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, project).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, detail).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
		if unread {
			ui.Row(c).Size(8, 8).Shrink(0).Radius(4).Background(p.badge)
		}
		herdrStateMark(c, p, pp.agent.AgentStatus, false)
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

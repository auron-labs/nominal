package main

import (
	"mygo-terminal/locales"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// attentionRows is how many waiting agents the sidebar lists; the header
// counts them all.
const attentionRows = 3

// needsAttention lists the agents waiting for the user in the open herdr
// projects, above the sidebar's footer.
func (a *app) needsAttention(c *ui.Context, p *palette) {
	if !a.prefs.Get().HerdrShowAttention {
		return
	}
	var blocked []projectPane
	agents := 0
	for _, pp := range a.projectPanes() {
		if pp.agent == nil {
			continue
		}
		agents++
		if pp.blocked() {
			blocked = append(blocked, pp)
		}
	}
	if len(blocked) == 0 {
		return
	}
	ui.Column(c.Key("attention")).Shrink(0).Padding(4, 0, 4, 0).Gap(2).Children(func() {
		ui.Row(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.NeedsAttention()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
			ui.Spacer(c)
			ui.Text(c, locales.AttentionCount(len(blocked), agents)).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
		})
		for _, pp := range blocked[:min(len(blocked), attentionRows)] {
			a.attentionRow(c, p, pp)
		}
	})
}

func (a *app) attentionRow(c *ui.Context, p *palette, pp projectPane) {
	title := agentTitle(pp.agent)
	row := ui.ButtonBase(c.Key("attention:"+pp.session.place.key()+":"+pp.pane.ID)).Height(42).Shrink(0).Padding(0, 8).Gap(10).
		AlignItems(ui.Center).Radius(radiusSm).Label(title)
	if row.Hovered() {
		row.Background(p.hover)
	}
	if row.Clicked() {
		a.showHerdrPane(pp.session, pp.pane.ID)
	}
	row.Children(func() {
		ui.Row(c).Size(22, 22).Shrink(0).Radius(radiusXs).Background(p.raised).Center().Children(func() {
			ui.Icon(c, lucide.Bot()).Size(14, 14).TextColor(p.textMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, locales.AgentWaiting(pp.workspace.Label, pp.session.place.label())).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
		herdrStateMark(c, p, agentBlocked, false)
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
		if _, pr := a.herdrView(f.session); pr.Main != nil && pr.Main.Worktree != nil {
			root := pr.Main.Worktree.RepoRoot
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

package main

import (
	"context"
	"log/slog"
	"nominal/locales"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// loadHerdrKeys reads the keybindings of this computer's herdr, which herdr
// also uses for its own attaches to remotes.
func (a *app) loadHerdrKeys() {
	file := a.herdrConfig
	go func() {
		keymap, err := readHerdrKeymap(file)
		a.update(func() {
			a.herdrKeymap.Store(keymap)
			a.report(err)
		})
	}()
}

// keymap is the herdr keybindings in force; it may be called off the main
// thread.
func (a *app) keymap() *herdrKeymap {
	if m := a.herdrKeymap.Load(); m != nil {
		return m
	}
	return newHerdrKeymap(nil)
}

// herdrKeyInput acts on the keybindings typed in a herdr pane.
func (a *app) herdrKeyInput(p *pane) *herdrInput {
	return &herdrInput{
		keymap:  a.keymap,
		run:     func(cmd herdrCommand) { a.update(func() { a.runHerdrKey(p, cmd) }) },
		waiting: func(on bool) { a.update(func() { p.prefixed = on }) },
	}
}

// runHerdrKey does a herdr action from the pane it was typed in. Workspaces,
// tabs and panes are herdr's; the app shows each pane as one of its tabs.
func (a *app) runHerdrKey(p *pane, cmd herdrCommand) {
	s := p.session
	snap, info := a.herdrPaneInfo(p)
	if info == nil || p.closed || a.selected != s {
		return
	}
	w := snap.workspace(info.WorkspaceID)
	if w == nil {
		return
	}
	switch cmd.action {
	case "settings":
		a.openSettings(pageHerdr)
	case "detach":
		a.closeSession(s) // herdr keeps running
	case "reload_config":
		a.loadHerdrKeys()
		a.herdrDo(s, "server", "reload-config")
	case "open_notification_target":
		for _, pp := range a.placeAgents(s) {
			if pp.blocked() {
				a.showProjectPane(pp)
				break
			}
		}
	case "workspace_picker", "goto":
		a.openPalette()
		a.command.scope = scopeHerdr
	case "toggle_sidebar":
		a.sidebarHidden = !a.sidebarHidden
	case "new_workspace":
		a.newHerdrWorkspace(s, info.Cwd)
	case "new_worktree":
		if a.canCreateWorktree(s) {
			a.openWorktree(s)
		}
	case "rename_workspace":
		a.askHerdrName(s, locales.RenameWorkspace(), snap.workspaceName(w), "workspace", "rename", w.ID)
	case "close_workspace":
		a.askHerdr(s, locales.CloseWorkspaceTitle(snap.workspaceName(w)), locales.CloseWorkspaceMessage(), "workspace", "close", w.ID)
	case "previous_workspace", "next_workspace", "switch_workspace":
		i := slices.IndexFunc(snap.Workspaces, func(x herdrWorkspace) bool { return x.ID == w.ID })
		if i = herdrStep(cmd, i, len(snap.Workspaces)); i >= 0 {
			a.showHerdrWorkspace(s, snap.Workspaces[i].ID)
		}
	case "previous_agent", "next_agent", "focus_agent":
		agents := a.placeAgents(s)
		i := slices.IndexFunc(agents, func(pp projectPane) bool { return pp.pane.ID == info.ID })
		if i = herdrStep(cmd, i, len(agents)); i >= 0 {
			a.showHerdrPane(s, agents[i].pane.ID)
		}
	case "new_tab":
		a.newHerdrTab(s, "")
	case "rename_tab":
		label := ""
		if i := slices.IndexFunc(snap.Tabs, func(t herdrTab) bool { return t.ID == info.TabID }); i >= 0 {
			label = snap.Tabs[i].Label
		}
		a.askHerdrName(s, locales.RenameTab(), label, "tab", "rename", info.TabID)
	case "previous_tab", "next_tab", "switch_tab":
		tabs := snap.tabsOf(w.ID)
		i := slices.IndexFunc(tabs, func(t herdrTab) bool { return t.ID == info.TabID })
		if i = herdrStep(cmd, i, len(tabs)); i >= 0 && tabs[i].ID != info.TabID {
			panes := snap.panesOf(w.ID)
			if j := slices.IndexFunc(panes, func(x herdrPane) bool { return x.TabID == tabs[i].ID }); j >= 0 {
				a.showHerdrPane(s, panes[j].ID)
			}
		}
	case "close_tab":
		if len(herdrTabPanes(snap, info)) == 1 {
			a.closeTab(s, s.activeTab())
			return
		}
		a.askHerdr(s, locales.CloseHerdrTabTitle(), locales.CloseHerdrTabMessage(), "tab", "close", info.TabID)
	case "rename_pane":
		a.askHerdrName(s, locales.RenamePane(), "", "pane", "rename", info.ID)
	case "close_pane":
		a.closeTab(s, s.activeTab())
	case "clear_pane":
		p.herdr.clear()
	case "focus_pane_left", "focus_pane_down", "focus_pane_up", "focus_pane_right":
		a.focusHerdrNeighbor(s, info.ID, strings.TrimPrefix(cmd.action, "focus_pane_"))
	case "swap_pane_left", "swap_pane_down", "swap_pane_up", "swap_pane_right":
		a.herdrDo(s, "pane", "swap", "--pane", info.ID, "--direction", strings.TrimPrefix(cmd.action, "swap_pane_"))
	case "cycle_pane_next", "cycle_pane_previous":
		panes := herdrTabPanes(snap, info)
		step := 1
		if cmd.action == "cycle_pane_previous" {
			step = len(panes) - 1
		}
		i := slices.IndexFunc(panes, func(x herdrPane) bool { return x.ID == info.ID })
		a.showHerdrPane(s, panes[(i+step)%len(panes)].ID)
	case "last_pane":
		a.showHerdrPane(s, s.lastPane)
	case "split_vertical":
		a.splitHerdrPane(s, info.ID, "right")
	case "split_horizontal":
		a.splitHerdrPane(s, info.ID, "down")
	}
}

// herdrStep is the index a previous, next or indexed action goes to from i of
// n, or -1 for none.
func herdrStep(cmd herdrCommand, i, n int) int {
	switch {
	case n == 0:
		return -1
	case strings.HasPrefix(cmd.action, "previous_"):
		return (max(i, 0) + n - 1) % n
	case strings.HasPrefix(cmd.action, "next_"):
		return (i + 1) % n
	case cmd.index < n:
		return cmd.index
	}
	return -1
}

// herdrTabPanes are the panes of the herdr tab info is in.
func herdrTabPanes(snap *herdrSnapshot, info *herdrPane) []herdrPane {
	return slices.DeleteFunc(snap.panesOf(info.WorkspaceID), func(p herdrPane) bool { return p.TabID != info.TabID })
}

// placeAgents are the panes with an agent at the session's place.
func (a *app) placeAgents(s *session) []projectPane {
	return slices.DeleteFunc(a.projectPanes(), func(pp projectPane) bool { return pp.agent == nil || pp.session != s })
}

// herdrDo runs a herdr command at the session's place and fetches the result.
func (a *app) herdrDo(s *session, args ...string) {
	a.herdrAsync("herdr command", s.place, func(ctx context.Context, h herdrHost) error {
		_, err := h.run(ctx, args...)
		return err
	}, func(err error) {
		a.report(err)
		a.pollHerdrNow(s.place)
	})
}

// workspaceFolder is where a workspace opened from the menus starts: the
// folder of the shown pane, else the session's.
func (a *app) workspaceFolder(s *session) string {
	if t := s.activeTab(); t != nil {
		if _, info := a.herdrPaneInfo(t.active()); info != nil && info.Cwd != "" {
			return info.Cwd
		}
		if t.active().muxID != "" {
			return t.active().dir
		}
	}
	return s.folder
}

// hasWorkspaces reports whether sessions of kind group their tabs in
// workspaces.
func hasWorkspaces(kind string) bool { return kind == kindHerdr || kind == kindHerdrCore }

// newWorkspace starts a workspace in the folder of the shown tab, and shows
// it.
func (a *app) newWorkspace(s *session) {
	a.selectSession(s)
	if s.kind == kindHerdrCore {
		a.newMuxTab(s, a.workspaceFolder(s), "")
		return
	}
	a.newHerdrWorkspace(s, a.workspaceFolder(s))
	a.changed()
}

func (a *app) newHerdrWorkspace(s *session, cwd string) {
	var id string
	a.herdrAsync("new herdr workspace", s.place, func(ctx context.Context, h herdrHost) (err error) {
		id, err = createHerdrWorkspace(ctx, h, cwd)
		return err
	}, func(err error) {
		a.report(err)
		s.pendingWorkspace = id
		a.focusTerminal = true
		a.pollHerdrNow(s.place)
	})
}

// splitHerdrPane adds a pane beside or below one, and shows it.
func (a *app) splitHerdrPane(s *session, paneID, direction string) {
	var created herdrCreated
	a.herdrAsync("split herdr pane", s.place, func(ctx context.Context, h herdrHost) (err error) {
		created, err = herdrCreate(ctx, h, "pane", "split", "--pane", paneID, "--direction", direction, "--no-focus")
		return err
	}, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		if created.Pane != nil {
			a.showCreatedPane(s, *created.Pane)
		}
		a.pollHerdrNow(s.place)
	})
}

// focusHerdrNeighbor shows the pane herdr has in a direction of paneID.
func (a *app) focusHerdrNeighbor(s *session, paneID, direction string) {
	var r struct {
		Neighbor struct {
			ID string `json:"neighbor_pane_id"`
		} `json:"neighbor"`
	}
	a.herdrAsync("focus herdr pane", s.place, func(ctx context.Context, h herdrHost) error {
		out, err := h.run(ctx, "pane", "neighbor", "--pane", paneID, "--direction", direction)
		if err != nil {
			return err
		}
		return herdrResult(out, &r)
	}, func(err error) {
		a.report(err)
		if r.Neighbor.ID != "" && a.selected == s {
			a.showHerdrPane(s, r.Neighbor.ID)
		}
	})
}

// herdrQuestion is a herdr command waiting for a name, or for the user to
// confirm it.
type herdrQuestion struct {
	session *session
	title   string
	// message asks to confirm; without one the command takes name.
	message string
	name    string
	// was is the name offered; leaving it as it is changes nothing, so a name
	// shown automatically isn't kept as the user's.
	was  string
	args []string
	// apply runs in place of a herdr command, with the name if one was asked
	// for; "" is allowed.
	apply func(name string)
}

func (a *app) askHerdrName(s *session, title, name string, args ...string) {
	a.question, a.questionOpen = herdrQuestion{session: s, title: title, name: name, was: name, args: args}, true
}

func (a *app) askHerdr(s *session, title, message string, args ...string) {
	a.question, a.questionOpen = herdrQuestion{session: s, title: title, message: message, args: args}, true
}

// answerHerdr runs the command asked about.
func (a *app) answerHerdr() {
	q := a.question
	if q.message == "" {
		slog.Debug("rename answered", "title", q.title, "args", q.args, "was", q.was, "name", q.name,
			"unchanged", strings.TrimSpace(q.name) == q.was)
	}
	if q.message == "" && strings.TrimSpace(q.name) == q.was {
		a.questionOpen, a.focusTerminal = false, true
		return
	}
	if q.apply != nil {
		a.questionOpen, a.focusTerminal = false, true
		q.apply(strings.TrimSpace(q.name))
		return
	}
	args := q.args
	if q.message == "" {
		name := strings.TrimSpace(q.name)
		if name == "" {
			return
		}
		args = append(args, name)
	}
	a.questionOpen, a.focusTerminal = false, true
	a.herdrDo(q.session, args...)
}

func (a *app) herdrQuestionSheet(p *palette) {
	a.when(func() bool { return a.questionOpen && a.question.message != "" }, func() {
		q := &a.question
		components.AlertDialog(a.openSignal(&a.questionOpen), components.AlertDialogOptions{
			Title: q.title, Message: q.message,
			ConfirmLabel: locales.Close(), CancelLabel: locales.Cancel(),
			OnResult: func(result components.DialogResult) {
				switch result {
				case components.DialogNone:
				case components.DialogConfirmed:
					a.answerHerdr()
				case components.DialogCancelled:
					a.focusTerminal = true
				}
			},
		})
	})
	a.when(func() bool { return a.questionOpen && a.question.message == "" }, func() {
		a.sheet(p, &a.questionOpen, 400, func() string { return a.question.title }, func() {
			q := &a.question
			sheetHeader(p, q.title, "")
			field(p, "herdr-name", locales.FieldName(), mirror(a, &q.name), func(in *components.TextBoxControl) {
				in.AutoFocus()
				in.OnSubmit(a.answerHerdr)
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				primaryButton("rename", locales.Save(), nil).OnClick(a.act(a.answerHerdr))
				raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
					a.questionOpen, a.focusTerminal = false, true
				}))
			})
		})
	})
}

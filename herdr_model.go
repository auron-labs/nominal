package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// agentStatus is herdr's state of an agent, workspace or tab.
type agentStatus string

const (
	agentIdle    agentStatus = "idle"
	agentWorking agentStatus = "working"
	agentBlocked agentStatus = "blocked"
	agentDone    agentStatus = "done"
	agentUnknown agentStatus = "unknown"
	// agentRunning is the app's, not herdr's: a command that reports no state
	// is in front of a herdr-core terminal's shell.
	agentRunning agentStatus = "running"
)

// The parts of `herdr api snapshot` the app uses.

type herdrSnapshot struct {
	FocusedWorkspaceID string           `json:"focused_workspace_id"`
	Workspaces         []herdrWorkspace `json:"workspaces"`
	Tabs               []herdrTab       `json:"tabs"`
	Panes              []herdrPane      `json:"panes"`
	Agents             []herdrAgent     `json:"agents"`

	// branches maps a worktree's checkout path to its branch, which herdr
	// gives only through `worktree list`. The watcher fills it.
	branches map[string]string
}

type herdrWorkspace struct {
	ID          string            `json:"workspace_id"`
	Label       string            `json:"label"`
	Number      int               `json:"number"`
	AgentStatus agentStatus       `json:"agent_status"`
	ActiveTabID string            `json:"active_tab_id"`
	Tokens      map[string]string `json:"tokens"`
	// Worktree is set for a workspace in a git repository.
	Worktree *herdrWorktree `json:"worktree"`
}

type herdrWorktree struct {
	RepoRoot         string `json:"repo_root"`
	CheckoutPath     string `json:"checkout_path"`
	IsLinkedWorktree bool   `json:"is_linked_worktree"`
}

type herdrTab struct {
	ID          string      `json:"tab_id"`
	WorkspaceID string      `json:"workspace_id"`
	Label       string      `json:"label"`
	Number      int         `json:"number"`
	AgentStatus agentStatus `json:"agent_status"`
}

type herdrPane struct {
	ID          string      `json:"pane_id"`
	TabID       string      `json:"tab_id"`
	WorkspaceID string      `json:"workspace_id"`
	TerminalID  string      `json:"terminal_id"`
	Cwd         string      `json:"cwd"`
	Title       string      `json:"terminal_title_stripped"`
	AgentStatus agentStatus `json:"agent_status"`
}

type herdrAgent struct {
	PaneID string `json:"pane_id"`
	Name   string `json:"name"`
	// Agent is the kind of agent herdr detected, such as "claude".
	Agent        string      `json:"agent"`
	DisplayAgent string      `json:"display_agent"`
	Title        string      `json:"title"`
	AgentStatus  agentStatus `json:"agent_status"`
}

// herdrResult unwraps the {"id","result":…} envelope of herdr's CLI.
func herdrResult(out []byte, into any) error {
	var env struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return fmt.Errorf("read herdr output: %w", err)
	}
	if err := json.Unmarshal(env.Result, into); err != nil {
		return fmt.Errorf("read herdr result: %w", err)
	}
	return nil
}

func parseHerdrSnapshot(out []byte) (*herdrSnapshot, error) {
	var r struct {
		Snapshot herdrSnapshot `json:"snapshot"`
	}
	if err := herdrResult(out, &r); err != nil {
		return nil, err
	}
	return &r.Snapshot, nil
}

func fetchHerdrSnapshot(ctx context.Context, h herdrHost) (*herdrSnapshot, error) {
	out, err := h.run(ctx, "api", "snapshot")
	if err != nil {
		return nil, err
	}
	return parseHerdrSnapshot(out)
}

// workspace is the workspace with id, or nil.
func (s *herdrSnapshot) workspace(id string) *herdrWorkspace {
	for i := range s.Workspaces {
		if s.Workspaces[i].ID == id {
			return &s.Workspaces[i]
		}
	}
	return nil
}

// tabsOf are a workspace's tabs in herdr's order.
func (s *herdrSnapshot) tabsOf(workspaceID string) []herdrTab {
	var tabs []herdrTab
	for _, t := range s.Tabs {
		if t.WorkspaceID == workspaceID {
			tabs = append(tabs, t)
		}
	}
	slices.SortStableFunc(tabs, func(a, b herdrTab) int { return a.Number - b.Number })
	return tabs
}

// panesOf are a workspace's panes in tab order, then herdr's order within a
// tab.
func (s *herdrSnapshot) panesOf(workspaceID string) []herdrPane {
	var panes []herdrPane
	for _, t := range s.tabsOf(workspaceID) {
		for _, p := range s.Panes {
			if p.TabID == t.ID {
				panes = append(panes, p)
			}
		}
	}
	return panes
}

// agentOf is the agent running in a pane, or nil.
func (s *herdrSnapshot) agentOf(paneID string) *herdrAgent {
	for i := range s.Agents {
		if s.Agents[i].PaneID == paneID {
			return &s.Agents[i]
		}
	}
	return nil
}

// branch is the branch checked out in a workspace's worktree, or "" when not
// known.
func (s *herdrSnapshot) branch(w *herdrWorkspace) string {
	if w.Worktree == nil {
		return ""
	}
	return s.branches[w.Worktree.CheckoutPath]
}

// workspaceName is what the sidebar calls w: its label, or the title of the
// agent in its only tab while the label is one nobody chose.
func (s *herdrSnapshot) workspaceName(w *herdrWorkspace) string {
	if len(s.tabsOf(w.ID)) != 1 {
		return w.Label
	}
	var title string
	// herdr doesn't say whether a label was typed, so one naming the folder,
	// repository or worktree branch counts as automatic.
	var automatic []string
	if wt := w.Worktree; wt != nil {
		automatic = append(automatic, folderName(wt.RepoRoot), folderName(wt.CheckoutPath))
		if wt.IsLinkedWorktree {
			automatic = append(automatic, s.branch(w))
		}
	}
	for _, p := range s.panesOf(w.ID) {
		automatic = append(automatic, folderName(p.Cwd))
		ag := s.agentOf(p.ID)
		if ag == nil || title != "" {
			continue
		}
		title = ag.Title
		// A path is what the shell titled the terminal, not the agent.
		if title == "" && !strings.HasPrefix(p.Title, "~") && !strings.HasPrefix(p.Title, "/") {
			title = p.Title
		}
	}
	if title == "" || !slices.Contains(automatic, w.Label) {
		return w.Label
	}
	return title
}

// folderName is the last part of a path of the host's, Windows or not.
func folderName(dir string) string { return path.Base(strings.ReplaceAll(dir, `\`, "/")) }

// resolveHerdrFolder makes a session's folder an absolute path on a host whose
// home is home.
func resolveHerdrFolder(folder, home string) string {
	switch {
	case folder == "" || folder == "~":
		folder = home
	case strings.HasPrefix(folder, "~/") || strings.HasPrefix(folder, `~\`):
		folder = joinHome(home, folder[2:])
	}
	if trimmed := strings.TrimRight(folder, `/\`); trimmed != "" {
		return trimmed
	}
	return folder
}

// joinHome puts rest below home, with the separators home uses: a home with a
// backslash is a Windows path.
func joinHome(home, rest string) string {
	if strings.Contains(home, `\`) {
		return strings.TrimRight(home, `\`) + `\` + strings.ReplaceAll(rest, "/", `\`)
	}
	return path.Join(home, rest)
}

// herdrCreated is what herdr returns for a created workspace, tab or
// worktree.
type herdrCreated struct {
	Workspace *herdrWorkspace `json:"workspace"`
	Tab       *herdrTab       `json:"tab"`
	RootPane  *herdrPane      `json:"root_pane"`
	Pane      *herdrPane      `json:"pane"`
	Worktree  *struct {
		Branch string `json:"branch"`
		Path   string `json:"path"`
	} `json:"worktree"`
}

func herdrCreate(ctx context.Context, h herdrHost, args ...string) (herdrCreated, error) {
	out, err := h.run(ctx, args...)
	if err != nil {
		return herdrCreated{}, err
	}
	var c herdrCreated
	err = herdrResult(out, &c)
	return c, err
}

// createHerdrWorkspace opens a workspace in folder (as the session names it)
// and returns its id.
func createHerdrWorkspace(ctx context.Context, h herdrHost, folder string) (string, error) {
	home, err := h.home(ctx)
	if err != nil {
		return "", err
	}
	abs := resolveHerdrFolder(folder, home)
	label := folderName(abs)
	c, err := herdrCreate(ctx, h, "workspace", "create", "--cwd", abs, "--label", label, "--no-focus")
	if err != nil {
		return "", err
	}
	if c.Workspace == nil {
		return "", errors.New("herdr created no workspace")
	}
	return c.Workspace.ID, nil
}

// createHerdrTab opens a tab in a workspace.
func createHerdrTab(ctx context.Context, h herdrHost, workspaceID string) (herdrCreated, error) {
	return herdrCreate(ctx, h, "tab", "create", "--workspace", workspaceID, "--no-focus")
}

// closeHerdrPane closes a pane.
func closeHerdrPane(ctx context.Context, h herdrHost, paneID string) error {
	_, err := h.run(ctx, "pane", "close", paneID)
	return err
}

// agentStartTimeout is how long herdr waits for a started agent to be ready,
// in milliseconds: inside herdrTimeout, which bounds the command.
const agentStartTimeout = "25000"

// startHerdrAgent starts an agent of kind in a pane that sits at a shell
// prompt.
func startHerdrAgent(ctx context.Context, h herdrHost, paneID, kind, name string) error {
	_, err := h.run(ctx, "agent", "start", name, "--kind", kind, "--pane", paneID, "--timeout", agentStartTimeout)
	return err
}

// createHerdrWorktree adds a git worktree of the repository at folder on
// branch, at path, and opens a workspace for it.
func createHerdrWorktree(ctx context.Context, h herdrHost, folder, branch, path, label string) (herdrCreated, error) {
	return herdrCreate(ctx, h, "worktree", "create", "--cwd", folder, "--branch", branch, "--path", path, "--label", label, "--no-focus")
}

type herdrWorktreeInfo struct {
	Branch string `json:"branch"`
	Path   string `json:"path"`
}

// listHerdrWorktrees lists the worktrees of the repository at root.
func listHerdrWorktrees(ctx context.Context, h herdrHost, root string) ([]herdrWorktreeInfo, error) {
	out, err := h.run(ctx, "worktree", "list", "--cwd", root)
	if err != nil {
		return nil, err
	}
	var r struct {
		Worktrees []herdrWorktreeInfo `json:"worktrees"`
	}
	err = herdrResult(out, &r)
	return r.Worktrees, err
}

// herdrForeground is the name of the program in the foreground of a pane, or
// "" while its shell is.
func herdrForeground(ctx context.Context, h herdrHost, paneID string) (string, error) {
	out, err := h.run(ctx, "pane", "process-info", "--pane", paneID)
	if err != nil {
		return "", err
	}
	var r struct {
		Info struct {
			Group     int `json:"foreground_process_group_id"`
			Shell     int `json:"shell_pid"`
			Processes []struct {
				PID  int    `json:"pid"`
				Name string `json:"name"`
			} `json:"foreground_processes"`
		} `json:"process_info"`
	}
	if err := herdrResult(out, &r); err != nil {
		return "", err
	}
	info := r.Info
	if info.Group == info.Shell || len(info.Processes) == 0 {
		return "", nil
	}
	// The group's leader is the command typed; the others are its children.
	for _, p := range info.Processes {
		if p.PID == info.Group {
			return p.Name, nil
		}
	}
	return info.Processes[0].Name, nil
}

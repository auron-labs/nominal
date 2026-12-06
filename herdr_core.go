package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"slices"
	"strings"
)

// herdr-core has terminals but no workspaces, so the app groups them by a
// label: a terminal without one starts a workspace that its address names,
// and the tabs opened in that workspace carry the address in the label.
const coreWorkspaceLabel = "ws"

// coreSplitLabel names the terminal whose tab a terminal is split from.
const coreSplitLabel = "split"

// muxWorkspace is a group of herdr-core terminals, named after the repository
// or folder its first terminal is in now.
type muxWorkspace struct{ id, name string }

// coreTerminal is the part of a herdr-core terminal the app reads.
type coreTerminal struct {
	Address    string            `json:"address"`
	Name       string            `json:"name"`
	Cwd        string            `json:"cwd"`
	Labels     map[string]string `json:"labels"`
	Foreground *struct {
		Name string `json:"name"`
		Cwd  string `json:"cwd"`
	} `json:"foreground"`
	Title string `json:"title"`
	// Turn goes up each time the status leaves working; Reported is set once
	// the program ever sent a status.
	Turn     uint64      `json:"turn"`
	Reported bool        `json:"reported"`
	Status   *coreStatus `json:"status"`
}

// coreStatus is the OSC 7501 report of the program in a terminal's front.
type coreStatus struct {
	State    string `json:"state"`
	Kind     string `json:"kind"`
	Msg      string `json:"msg"`
	Progress *int   `json:"progress"`
	App      string `json:"app"`
	Title    string `json:"title"`
}

// coreAgent is the agent a terminal's status reports, or nil. The core keeps a
// program's last report after it exits, so a shell in front means it is stale.
func coreAgent(t coreTerminal) *herdrAgent {
	if t.Status == nil {
		return nil
	}
	var program string
	if t.Foreground != nil {
		program = t.Foreground.Name
		if _, shell := shellNames[program]; shell {
			return nil
		}
	}
	ag := &herdrAgent{PaneID: t.Address, Name: program, Agent: cmp.Or(t.Status.App, program), Title: cmp.Or(t.Status.Title, t.Title)}
	switch t.Status.State {
	case "idle":
		ag.AgentStatus = agentIdle
	case "working":
		ag.AgentStatus = agentWorking
	case "blocked", "error":
		ag.AgentStatus = agentBlocked
	case "done":
		ag.AgentStatus = agentDone
	default:
		ag.AgentStatus = agentUnknown
	}
	return ag
}

// coreRepoScript prints, for each folder given, the git directory its
// repository shares (the main one's for a worktree), or an empty line.
const coreRepoScript = `for d; do git -C "$d" rev-parse --path-format=absolute --git-common-dir 2>/dev/null || echo; done`

// listHerdrCore lists the terminals of herdr-core and the workspaces they
// form, in herdr-core's order. Over `hc connect` the list carries what each
// terminal runs and where, which `hc ls` leaves out. repos caches the
// repository each folder is in, by folder; it belongs to the caller's
// goroutine.
func listHerdrCore(ctx context.Context, h herdrHost, home string, repos map[string]string) ([]muxItem, []muxWorkspace, error) {
	st, err := h.stream(ctx, "connect")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()
	rpc := &coreRPC{w: st, r: bufio.NewReader(st)}

	var list struct {
		Terminals []coreTerminal `json:"terminals"`
	}
	if err := rpc.call("terminal.list", struct{}{}, &list); err != nil {
		return nil, nil, err
	}
	items := make([]muxItem, 0, len(list.Terminals))
	var workspaces []muxWorkspace
	folders := map[string]string{} // workspace id → its first terminal's folder
	for _, t := range list.Terminals {
		it := muxItem{id: t.Address, title: coreTitle(t, home), dir: t.Cwd, workspace: cmp.Or(t.Labels[coreWorkspaceLabel], t.Address), split: t.Labels[coreSplitLabel], agent: coreAgent(t)}
		if t.Foreground != nil {
			it.dir = t.Foreground.Cwd
		}
		items = append(items, it)
		if _, ok := folders[it.workspace]; !ok {
			folders[it.workspace] = it.dir
			workspaces = append(workspaces, muxWorkspace{id: it.workspace})
		}
	}

	var unknown []string
	for _, dir := range folders {
		if _, ok := repos[dir]; !ok && !slices.Contains(unknown, dir) {
			unknown = append(unknown, dir)
		}
	}
	if len(unknown) > 0 {
		var out struct {
			Stdout []byte `json:"stdout"` // base64 in the JSON
		}
		if err := rpc.call("machine.exec", map[string]any{"argv": append([]string{"sh", "-c", coreRepoScript, "sh"}, unknown...)}, &out); err != nil {
			// Not worth failing the list: the workspaces take their folders' names.
			log.Printf("find the repositories of herdr-core workspaces: %v", err)
		}
		lines := strings.Split(string(out.Stdout), "\n")
		for i, dir := range unknown {
			if i < len(lines) {
				repos[dir] = repoName(lines[i])
			} else {
				repos[dir] = ""
			}
		}
	}
	for i, w := range workspaces {
		dir := folders[w.id]
		workspaces[i].name = cmp.Or(repos[dir], path.Base(abbreviateHome(dir, home)))
	}
	return items, workspaces, nil
}

// repoName is the name of the repository whose shared git directory is
// gitDir: "/src/app/.git" and "/srv/app.git" are both "app".
func repoName(gitDir string) string {
	gitDir = strings.TrimSpace(gitDir)
	if gitDir == "" {
		return ""
	}
	gitDir = path.Clean(gitDir)
	if path.Base(gitDir) == ".git" {
		return path.Base(path.Dir(gitDir))
	}
	return strings.TrimSuffix(path.Base(gitDir), ".git")
}

// coreTitle names a terminal's tab: the name it was given, else the program
// in front unless that is a shell, else the folder it is in.
func coreTitle(t coreTerminal, home string) string {
	if t.Name != "" {
		return t.Name
	}
	fg := t.Foreground
	if fg == nil {
		return abbreviateHome(t.Cwd, home)
	}
	if _, shell := shellNames[fg.Name]; !shell {
		return fg.Name
	}
	return abbreviateHome(fg.Cwd, home)
}

// coreRPC calls herdr-core's JSON-RPC API, one line each way.
type coreRPC struct {
	w  io.Writer
	r  *bufio.Reader
	id int
}

func (c *coreRPC) call(method string, params, result any) error {
	c.id++
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	if _, err := c.w.Write(append(req, '\n')); err != nil {
		return fmt.Errorf("call herdr-core: %w", err)
	}
	line, err := c.r.ReadBytes('\n')
	if len(line) == 0 && err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("herdr-core ended without answering")
		}
		return fmt.Errorf("read herdr-core: %w", err)
	}
	// A failed call, and a failure before any (as a bad setup), both carry
	// error.message.
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return fmt.Errorf("read herdr-core %s: %w", method, err)
	}
	if reply.Error != nil {
		return &herdrError{Message: reply.Error.Message}
	}
	if err := json.Unmarshal(reply.Result, result); err != nil {
		return fmt.Errorf("read herdr-core %s: %w", method, err)
	}
	return nil
}

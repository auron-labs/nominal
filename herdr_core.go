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
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"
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
	Foreground *coreForeground   `json:"foreground"`
	State      string            `json:"state"` // "live" or "finished"
	Title      string            `json:"title"`
	// Turn goes up each time the status leaves working; Reported is set once
	// the program ever sent a status.
	Turn     uint64      `json:"turn"`
	Reported bool        `json:"reported"`
	Status   *coreStatus `json:"status"`
	// Lost is set between the lost and restarted events of a kept terminal.
	Lost bool `json:"-"`
}

// coreForeground is the program in front of a terminal, and where it is.
type coreForeground struct {
	Name string `json:"name"`
	Cwd  string `json:"cwd"`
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

// streamHerdrCore subscribes to herdr-core's events and calls emit with the
// terminals, as items in herdr-core's order and the workspaces they form,
// first from its snapshot, then each time an event changes them. It returns
// when the stream ends, or when nothing arrived for silence, as herdr-core
// sends a heartbeat every 15 s; the error says why. repos caches the
// repository each folder is in, by folder; it belongs to the caller's
// goroutine.
func streamHerdrCore(ctx context.Context, h herdrHost, silence time.Duration, home string, repos map[string]string, emit func([]muxItem, []muxWorkspace)) error {
	st, err := h.stream(ctx, "connect")
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()
	var quiet atomic.Bool
	watchdog := time.AfterFunc(silence, func() { quiet.Store(true); _ = st.Close() })
	defer watchdog.Stop()
	rpc := &coreRPC{w: st, r: bufio.NewReader(st)}

	var sub struct {
		Seq       uint64         `json:"seq"`
		Terminals []coreTerminal `json:"terminals"`
	}
	if err := rpc.call("events.subscribe", struct{}{}, &sub); err != nil {
		return err
	}
	feed := coreFeed{terms: liveTerminals(sub.Terminals), seq: sub.Seq}
	var items []muxItem
	var workspaces []muxWorkspace
	for changed, sent := true, false; ; {
		if changed {
			newItems, newWorkspaces := buildHerdrCore(ctx, h, home, repos, feed.terms)
			if !sent || !reflect.DeepEqual(items, newItems) || !reflect.DeepEqual(workspaces, newWorkspaces) {
				items, workspaces, sent = newItems, newWorkspaces, true
				emit(items, workspaces)
			}
		}
		line, err := rpc.r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			if quiet.Load() {
				return errors.New("herdr-core stopped sending events")
			}
			if errors.Is(err, io.EOF) {
				return errors.New("herdr-core ended the event stream")
			}
			return fmt.Errorf("read herdr-core events: %w", err)
		}
		watchdog.Reset(silence)
		var n coreNote
		changed = json.Unmarshal(line, &n) == nil && feed.apply(n)
	}
}

// buildHerdrCore groups terminals into items and workspaces. A workspace is
// named after the repository, or else the folder, its first terminal is in.
func buildHerdrCore(ctx context.Context, h herdrHost, home string, repos map[string]string, terms []coreTerminal) ([]muxItem, []muxWorkspace) {
	items := make([]muxItem, 0, len(terms))
	var workspaces []muxWorkspace
	folders := map[string]string{} // workspace id → its first terminal's folder
	for _, t := range terms {
		it := muxItem{id: t.Address, title: coreTitle(t, home), dir: t.Cwd, workspace: cmp.Or(t.Labels[coreWorkspaceLabel], t.Address), split: t.Labels[coreSplitLabel], agent: coreAgent(t), lost: t.Lost}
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
		findCoreRepos(ctx, h, unknown, repos)
	}
	for i, w := range workspaces {
		dir := folders[w.id]
		workspaces[i].name = cmp.Or(repos[dir], path.Base(abbreviateHome(dir, home)))
	}
	return items, workspaces
}

// findCoreRepos records in repos the repository of each folder. It asks over a
// connection of its own, as the event stream's would interleave the answer
// with notifications. Not worth failing for: the workspaces then take their
// folders' names.
func findCoreRepos(ctx context.Context, h herdrHost, folders []string, repos map[string]string) {
	var out struct {
		Stdout []byte `json:"stdout"` // base64 in the JSON
	}
	if err := execCore(ctx, h, append([]string{"sh", "-c", coreRepoScript, "sh"}, folders...), &out); err != nil {
		log.Printf("find the repositories of herdr-core workspaces: %v", err)
	}
	lines := strings.Split(string(out.Stdout), "\n")
	for i, dir := range folders {
		if i < len(lines) {
			repos[dir] = repoName(lines[i])
		} else {
			repos[dir] = ""
		}
	}
}

func execCore(ctx context.Context, h herdrHost, argv []string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	st, err := h.stream(ctx, "connect")
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()
	rpc := &coreRPC{w: st, r: bufio.NewReader(st)}
	return rpc.call("machine.exec", map[string]any{"argv": argv}, out)
}

// coreFeed is the terminals of herdr-core as its events change them.
type coreFeed struct {
	terms []coreTerminal
	// seq is the last event taken; those up to it are in the terminals.
	seq uint64
}

// coreNote is a notification of herdr-core's event stream.
type coreNote struct {
	Method string `json:"method"`
	Params struct {
		Type      string          `json:"type"`
		Terminal  string          `json:"terminal"`
		Seq       uint64          `json:"seq"`
		Data      json.RawMessage `json:"data"`
		Terminals []coreTerminal  `json:"terminals"`
	} `json:"params"`
}

func liveTerminals(terms []coreTerminal) []coreTerminal {
	return slices.DeleteFunc(terms, func(t coreTerminal) bool { return t.State == "finished" })
}

// apply takes a note and reports whether it changed the terminals. A
// "missed" note carries a fresh snapshot, after which the events it already
// holds are skipped.
func (f *coreFeed) apply(n coreNote) bool {
	p := n.Params
	if n.Method == "missed" {
		f.terms, f.seq = liveTerminals(p.Terminals), p.Seq
		return true
	}
	if n.Method != "event" || p.Seq <= f.seq {
		return false
	}
	f.seq = p.Seq
	i := slices.IndexFunc(f.terms, func(t coreTerminal) bool { return t.Address == p.Terminal })
	switch {
	case p.Type == "created" && i < 0:
		var t coreTerminal
		if json.Unmarshal(p.Data, &t) != nil || t.State == "finished" {
			return false
		}
		f.terms = append(f.terms, t)
		return true
	case i < 0:
		return false
	case p.Type == "finished" || p.Type == "removed":
		f.terms = slices.Delete(f.terms, i, i+1)
		return true
	}
	t := &f.terms[i]
	switch p.Type {
	case "lost", "restarted":
		t.Lost = p.Type == "lost"
		return true
	case "status":
		var d struct {
			Reported bool        `json:"reported"`
			Status   *coreStatus `json:"status"`
		}
		err := json.Unmarshal(p.Data, &d)
		t.Reported, t.Status = d.Reported, d.Status
		return err == nil
	case "title", "labels", "turn": // the data has the terminal's own fields
		var d coreTerminal
		if json.Unmarshal(p.Data, &d) != nil {
			return false
		}
		switch p.Type {
		case "title":
			t.Title = d.Title
		case "labels":
			t.Labels = d.Labels
		default:
			t.Turn = d.Turn
		}
		return true
	case "foreground":
		t.Foreground = &coreForeground{}
		return json.Unmarshal(p.Data, t.Foreground) == nil
	}
	return false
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

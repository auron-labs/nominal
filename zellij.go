package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
)

// zellij keeps its shells' folder reports to itself, so the folder of the
// shown zellij tab is read from the session: `zellij events` (0.46.1) tells
// which pane is focused and when a folder changes, and `list-panes` where the
// panes are when the listening starts.

// zellijFollow is the pane whose session is followed, if any.
type zellijFollow struct {
	pane   *pane
	cancel context.CancelFunc
}

func (f *zellijFollow) stop() {
	if f.cancel != nil {
		f.cancel()
	}
	*f = zellijFollow{}
}

// followZellij follows the session of the shown pane when it is a zellij one.
func (a *app) followZellij() {
	pn := a.activePane()
	var mp *muxPlace
	if pn != nil && pn.session.kind == kindZellij && pn.muxID != "" {
		mp = a.mux[muxKey(pn.session)]
	}
	if mp == nil {
		pn = nil
	}
	if pn == a.zellij.pane {
		return
	}
	a.zellij.stop()
	if pn == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.zellij = zellijFollow{pane: pn, cancel: cancel}
	s, host, id := pn.session, mp.host, pn.muxID
	// Both run their work on the main thread, where a follow that was stopped
	// is dropped.
	show := func(dir string) {
		a.update(func() {
			if ctx.Err() != nil {
				return
			}
			pn.dir = dir
			if pn == a.activePane() {
				a.filesFollow(pn) //nolint:contextcheck // runs on the main thread, outside the follow
			}
		})
	}
	ended := func() {
		a.update(func() {
			if ctx.Err() == nil {
				a.pollMuxNow(s)
			}
		})
	}
	go followZellijSession(ctx, host, id, show, ended)
}

// followZellijSession calls show with the folder of the focused pane of the
// session id whenever it changes, and ended when the session says it ends or
// is renamed, until ctx ends.
func followZellijSession(ctx context.Context, h herdrHost, id string, show func(string), ended func()) {
	defer errorreport.RecoverAndRepanicWithTags("mux.follow", kindZellij)
	var shown, failure string
	showNew := func(dir string) {
		if dir != "" && dir != shown {
			shown = dir
			show(dir)
		}
	}
	for {
		streamZellij(ctx, h, id, showNew, ended)
		if ctx.Err() != nil {
			return
		}
		// The stream is gone, or this zellij has no events: the panes are
		// read instead, until a stream starts.
		panes, err := readZellijPanes(ctx, h, id)
		switch {
		case err == nil:
			failure = ""
			showNew(panes.dir())
		case ctx.Err() == nil && err.Error() != failure:
			failure = err.Error()
			log.Printf("follow zellij session %s: %v", id, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(herdrPollInterval):
		}
	}
}

// zellijPanes is the focused terminal pane of a session and the folder of each
// pane, by the ids events name them by.
type zellijPanes struct {
	focus string
	dirs  map[string]string
}

func (p zellijPanes) dir() string { return p.dirs[p.focus] }

// readZellijPanes lists the terminal panes of the session id. Its focus is the
// focused pane of the first tab, for when no client's focus is known.
func readZellijPanes(ctx context.Context, h herdrHost, id string) (zellijPanes, error) {
	ctx, cancel := context.WithTimeout(ctx, herdrTimeout)
	defer cancel()
	panes := zellijPanes{dirs: map[string]string{}}
	out, err := h.run(ctx, "--session", id, "action", "list-panes", "--json")
	if err != nil {
		return panes, err
	}
	var listed []struct {
		ID      int    `json:"id"`
		Plugin  bool   `json:"is_plugin"`
		Focused bool   `json:"is_focused"`
		Cwd     string `json:"pane_cwd"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return panes, fmt.Errorf("read zellij panes %q: %w", out, err)
	}
	for _, p := range listed {
		if p.Plugin {
			continue
		}
		pane := "terminal_" + strconv.Itoa(p.ID)
		panes.dirs[pane] = p.Cwd
		if p.Focused && panes.focus == "" {
			panes.focus = pane
		}
	}
	return panes, nil
}

// zellijEvent is what is read of a line of `zellij events`.
type zellijEvent struct {
	Event   string `json:"event"`
	PaneID  string `json:"pane_id"`
	Cwd     string `json:"cwd"`
	Clients []struct {
		PaneID string `json:"pane_id"`
	} `json:"clients"`
}

// streamZellij listens to the events of the session id until the stream ends
// or ctx does.
func streamZellij(ctx context.Context, h herdrHost, id string, show func(string), ended func()) {
	st, err := h.stream(ctx, "--session", id, "events")
	if err != nil {
		return
	}
	defer func() { _ = st.Close() }()
	defer context.AfterFunc(ctx, func() { _ = st.Close() })()

	r := bufio.NewReader(st)
	panes := zellijPanes{dirs: map[string]string{}}
	// refresh lists the panes again, keeping the focus events told of.
	refresh := func(focus string) {
		listed, err := readZellijPanes(ctx, h, id)
		if err != nil {
			log.Printf("follow zellij session %s: %v", id, err)
			panes.focus = focus
			return
		}
		panes = listed
		if focus != "" {
			panes.focus = focus
		}
	}
	for {
		line, err := r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return
		}
		var e zellijEvent
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Event {
		case "initial_state":
			// Clients are listed by id; the last is usually the one that
			// attached latest, this app's tab.
			focus := ""
			if n := len(e.Clients); n > 0 {
				focus = e.Clients[n-1].PaneID
			}
			refresh(focus)
		case "pane_focused":
			panes.focus = e.PaneID
			if panes.dir() == "" {
				refresh(e.PaneID)
			}
		case "pane_cwd_changed":
			panes.dirs[e.PaneID] = e.Cwd
		case "session_ending", "session_renamed":
			ended()
		}
		show(panes.dir())
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
)

// herdr-core has terminals but no workspaces, so the app keeps how it groups
// them in a document of the core: workspaces in order, each one's tabs in
// order, each tab's terminals (split from the first) and its shares.
const (
	coreLayoutDoc    = "nominal.layout"
	coreLayoutFormat = 1
	// coreWriteTries bounds how often a write that conflicts is made again.
	coreWriteTries = 5
)

// Earlier builds grouped terminals by labels instead: coreWorkspaceLabel names
// the workspace a terminal is in, which its first terminal's address names,
// and coreSplitLabel the terminal whose tab it is split from. They are read
// for terminals the document doesn't mention, and no longer written.
const (
	coreWorkspaceLabel = "ws"
	coreSplitLabel     = "split"
)

type coreLayout struct {
	Format     int               `json:"format"`
	Workspaces []layoutWorkspace `json:"workspaces"`
}

type layoutWorkspace struct {
	ID string `json:"id"`
	// Name is the one the user gave it; without one it is named after where
	// its first terminal is.
	Name string      `json:"name,omitempty"`
	Tabs []layoutTab `json:"tabs"`
}

// layoutTab holds one to four terminal addresses, in two halves (see
// grid.go). Split is the first half's share of the tab in percent, and Cross
// that of the first terminal of a half that holds two, each 0 until it was
// resized. Vertical puts the second half under the first. Lead is the number
// of terminals in the first half, 0 for the fewest.
type layoutTab struct {
	Panes []string `json:"panes"`
	Split int      `json:"split,omitempty"`
	Cross int      `json:"cross,omitempty"`
	Lead  int      `json:"lead,omitempty"`
	// Vertical is only meaningful with two or more panes.
	Vertical bool `json:"vertical,omitempty"`
}

// removeAt takes out the terminal at i.
func (t *layoutTab) removeAt(i int) {
	// Only three panes can have either half as the larger one.
	if len(t.Panes) == maxPanes {
		t.Lead = leaveGrid(t.Lead, len(t.Panes), i)
	} else {
		t.Lead = 0
	}
	t.Panes = slices.Delete(t.Panes, i, i+1)
}

// parseCoreLayout reads a document's value; one that is missing or of another
// format is an empty layout.
func parseCoreLayout(raw json.RawMessage) coreLayout {
	var l coreLayout
	if err := json.Unmarshal(raw, &l); err != nil || l.Format != coreLayoutFormat {
		if string(raw) != "null" {
			log.Printf("ignore the herdr-core layout document: format %d, error %v", l.Format, err)
		}
		return coreLayout{Format: coreLayoutFormat}
	}
	return l
}

// reconcile is l with the terminals gone removed, and the terminals it doesn't
// place added: by their labels when earlier builds gave them, else each starts
// a workspace. Every terminal is placed once.
func (l coreLayout) reconcile(terms []coreTerminal) coreLayout {
	live := make(map[string]bool, len(terms))
	for _, t := range terms {
		live[t.Address] = true
	}
	placed := map[string]bool{}
	out := coreLayout{Format: coreLayoutFormat}
	for _, w := range l.Workspaces {
		nw := layoutWorkspace{ID: w.ID, Name: w.Name}
		for _, tb := range w.Tabs {
			nt := tb
			nt.Panes = slices.Clone(tb.Panes)
			for i := 0; i < len(nt.Panes); {
				if addr := nt.Panes[i]; live[addr] && !placed[addr] && i < maxPanes {
					placed[addr] = true
					i++
				} else {
					nt.removeAt(i)
				}
			}
			if len(nt.Panes) > 0 {
				nw.Tabs = append(nw.Tabs, nt)
			}
		}
		if len(nw.Tabs) > 0 {
			out.Workspaces = append(out.Workspaces, nw)
		}
	}
	for _, t := range terms {
		if placed[t.Address] {
			continue
		}
		workspace := t.Labels[coreWorkspaceLabel]
		switch {
		case workspace == "":
			out.addTab(t.Address, t.Address)
		case t.Labels[coreSplitLabel] != "":
			out.addSplit(workspace, t.Labels[coreSplitLabel], t.Address, false)
		default:
			out.addTab(workspace, t.Address)
		}
		placed[t.Address] = true
	}
	return out
}

func (l coreLayout) workspace(id string) *layoutWorkspace {
	if i := slices.IndexFunc(l.Workspaces, func(w layoutWorkspace) bool { return w.ID == id }); i >= 0 {
		return &l.Workspaces[i]
	}
	return nil
}

// remove takes addr out of wherever it is, as a terminal that is placed again
// must not be in two tabs.
func (l *coreLayout) remove(addr string) {
	for i := range l.Workspaces {
		w := &l.Workspaces[i]
		for j := range w.Tabs {
			if k := slices.Index(w.Tabs[j].Panes, addr); k >= 0 {
				w.Tabs[j].removeAt(k)
			}
		}
		w.Tabs = slices.DeleteFunc(w.Tabs, func(tb layoutTab) bool { return len(tb.Panes) == 0 })
	}
	l.Workspaces = slices.DeleteFunc(l.Workspaces, func(w layoutWorkspace) bool { return len(w.Tabs) == 0 })
}

// addTab puts addr in a tab of its own at the end of the workspace, which
// starts when it isn't there.
func (l *coreLayout) addTab(workspace, addr string) {
	l.remove(addr)
	w := l.workspace(workspace)
	if w == nil {
		l.Workspaces = append(l.Workspaces, layoutWorkspace{ID: workspace})
		w = &l.Workspaces[len(l.Workspaces)-1]
	}
	w.Tabs = append(w.Tabs, layoutTab{Panes: []string{addr}})
}

// addSplit puts addr beside first, which must be alone in its tab of the
// workspace; else addr gets a tab of its own.
func (l *coreLayout) addSplit(workspace, first, addr string, vertical bool) {
	l.remove(addr)
	if w := l.workspace(workspace); w != nil {
		for i, tb := range w.Tabs {
			if len(tb.Panes) == 1 && tb.Panes[0] == first {
				w.Tabs[i].Panes = append(w.Tabs[i].Panes, addr)
				w.Tabs[i].Vertical = vertical
				return
			}
		}
	}
	l.addTab(workspace, addr)
}

// joinSplit fills out the grid of the split tab whose first terminal is first
// with addr; else addr gets a tab of its own.
func (l *coreLayout) joinSplit(workspace, first, addr string) {
	l.remove(addr)
	if w := l.workspace(workspace); w != nil {
		for i, tb := range w.Tabs {
			if len(tb.Panes) < maxPanes && tb.Panes[0] == first {
				w.Tabs[i].Panes, w.Tabs[i].Lead = joinGrid(tb.Panes, tb.Lead, addr)
				return
			}
		}
	}
	l.addTab(workspace, addr)
}

// setSplit sets the shares of the tab whose first terminal is first.
func (l *coreLayout) setSplit(first string, split, cross int) {
	for _, w := range l.Workspaces {
		for i, tb := range w.Tabs {
			if tb.Panes[0] != first {
				continue
			}
			w.Tabs[i].Split = split
			if len(tb.Panes) > 2 {
				w.Tabs[i].Cross = cross
			}
		}
	}
}

// coreDoc is the layout document as last read or written, which the event
// stream and the writes share.
type coreDoc struct {
	mu      sync.Mutex
	layout  coreLayout
	version uint64
}

func (d *coreDoc) get() coreLayout {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.layout
}

// put takes a layout of version unless an older one.
func (d *coreDoc) put(l coreLayout, version uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if version < d.version {
		return false
	}
	d.layout, d.version = l, version
	return true
}

// readCoreDoc reads the layout document and its version.
func readCoreDoc(rpc *coreRPC) (coreLayout, uint64, error) {
	var doc struct {
		Value   json.RawMessage `json:"value"`
		Version uint64          `json:"version"`
	}
	if err := rpc.call("doc.get", map[string]any{"name": coreLayoutDoc}, &doc); err != nil {
		return coreLayout{}, 0, fmt.Errorf("read the herdr-core layout: %w", err)
	}
	return parseCoreLayout(doc.Value), doc.Version, nil
}

// writeCoreLayout changes the layout document: the document as it is now, with
// the terminals gone removed and those it doesn't place added, goes through
// edit and is written. A write that conflicts with another client's starts
// again from what that client wrote.
func writeCoreLayout(ctx context.Context, h herdrHost, doc *coreDoc, edit func(*coreLayout)) error {
	return withCore(ctx, h, func(rpc *coreRPC) error {
		for range coreWriteTries {
			stored, version, err := readCoreDoc(rpc)
			if err != nil {
				return err
			}
			var list struct {
				Terminals []coreTerminal `json:"terminals"`
			}
			if err := rpc.call("terminal.list", struct{}{}, &list); err != nil {
				return fmt.Errorf("list herdr-core terminals: %w", err)
			}
			l := stored.reconcile(list.Terminals)
			edit(&l)
			var set struct {
				Version uint64 `json:"version"`
			}
			err = rpc.call("doc.set", map[string]any{"name": coreLayoutDoc, "value": l, "version": version}, &set)
			var he *herdrError
			if errors.As(err, &he) && he.Kind == "conflict" {
				continue
			}
			if err != nil {
				return fmt.Errorf("write the herdr-core layout: %w", err)
			}
			doc.put(l, set.Version)
			return nil
		}
		return errors.New("write the herdr-core layout: another client keeps changing it")
	})
}

package main

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The name log records what the sidebar and the tab bar call each session,
// workspace and tab, with what each name was made from, whenever any of it
// changes: sources that change under a name that doesn't, or sources that never
// change, tell where a rename was lost. It logs at debug, which is kept out of
// error reports, as it holds paths and titles.

// logNames logs what changed since it last ran.
func (a *app) logNames() {
	now := a.namedThings()
	for _, object := range slices.Sorted(maps.Keys(now)) {
		attrs := now[object]
		old, known := a.names[object]
		if !known {
			logName("name added", object, attrs)
			continue
		}
		if was := changedAttrs(old, attrs); len(was) > 0 {
			logName("name changed", object, append(slices.Clone(attrs), slog.Attr{Key: "was", Value: slog.GroupValue(was...)}))
		}
	}
	for _, object := range slices.Sorted(maps.Keys(a.names)) {
		if _, ok := now[object]; !ok {
			logName("name removed", object, a.names[object])
		}
	}
	a.names = now
}

func logName(message, object string, attrs []slog.Attr) {
	slog.LogAttrs(context.Background(), slog.LevelDebug, message, append([]slog.Attr{slog.String("object", object)}, attrs...)...)
}

// changedAttrs are the values old had for what differs in now.
func changedAttrs(old, now []slog.Attr) []slog.Attr {
	values := func(attrs []slog.Attr) map[string]string {
		m := make(map[string]string, len(attrs))
		for _, at := range attrs {
			m[at.Key] = at.Value.String()
		}
		return m
	}
	before, after := values(old), values(now)
	keys := maps.Clone(before)
	maps.Copy(keys, after)
	var was []slog.Attr
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if withoutSpinner(before[key]) != withoutSpinner(after[key]) {
			was = append(was, slog.String(key, before[key]))
		}
	}
	return was
}

// withoutSpinner drops the glyph a program animates in front of its title,
// which would otherwise log a change several times a second.
func withoutSpinner(title string) string {
	r, size := utf8.DecodeRuneInString(title)
	if rest, ok := strings.CutPrefix(title[size:], " "); ok && (unicode.IsSymbol(r) || r == '·' || r == '*') {
		return rest
	}
	return title
}

// nameAttrs makes attributes of key and value pairs, leaving out empty values.
func nameAttrs(pairs ...string) []slog.Attr {
	attrs := make([]slog.Attr, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			attrs = append(attrs, slog.String(pairs[i], pairs[i+1]))
		}
	}
	return attrs
}

// namedThings is every name shown now, with its sources, by object.
func (a *app) namedThings() map[string][]slog.Attr {
	things := map[string][]slog.Attr{}
	for _, s := range a.sessions {
		session := strconv.Itoa(s.id)
		dir := ""
		if !mirrored(s.kind) {
			dir = s.dir()
		}
		things["session:"+session] = nameAttrs("name", s.title(), "backend", s.kind, "place", s.place.key(),
			"folder", s.folder, "dir", dir, "workspace", s.workspace)
		for i, t := range s.tabs {
			things["tab:"+strconv.Itoa(t.id)] = a.tabNameAttrs(s, i, t.active())
		}
	}
	for key, hp := range a.herdr {
		things["herdr:"+key] = nameAttrs("loaded", strconv.FormatBool(hp.snap != nil), "error", errorText(hp.err))
		if hp.snap == nil {
			continue
		}
		for _, w := range hp.snap.Workspaces {
			var agents []string
			for _, p := range hp.snap.panesOf(w.ID) {
				if ag := hp.snap.agentOf(p.ID); ag != nil {
					agents = append(agents, withoutSpinner(agentTitle(ag)))
				}
			}
			things["workspace:"+key+":"+w.ID] = nameAttrs("name", hp.snap.workspaceName(&w), "backend", kindHerdr,
				"label", w.Label, "tabs", strconv.Itoa(len(hp.snap.tabsOf(w.ID))), "agents", strings.Join(agents, ", "),
				"branch", hp.snap.branch(&w))
		}
	}
	for key, mp := range a.mux {
		things["mux:"+key] = nameAttrs("loaded", strconv.FormatBool(mp.loaded), "error", errorText(mp.err))
		layout := mp.doc.get()
		for _, w := range mp.workspaces {
			var userName, firstDir string
			if lw := layout.workspace(w.id); lw != nil {
				userName = lw.Name
			}
			tabs := 0
			for _, it := range mp.items {
				if it.workspace != w.id {
					continue
				}
				firstDir = cmp.Or(firstDir, it.dir)
				if it.split == "" {
					tabs++
				}
			}
			things["workspace:"+key+":"+w.id] = nameAttrs("name", w.shown(), "backend", kindHerdrCore,
				"user_name", userName, "folder_name", w.name, "agent_title", w.title,
				"tabs", strconv.Itoa(tabs), "first_dir", firstDir, "branch", w.branch)
		}
	}
	return things
}

// tabNameAttrs is the name of the i-th tab of s, which p has the focus of, and
// everything a tab may be named from.
func (a *app) tabNameAttrs(s *session, i int, p *pane) []slog.Attr {
	label, _ := a.tabLabel(p)
	attrs := nameAttrs("name", label, "backend", s.kind, "place", s.place.key(), "session", strconv.Itoa(s.id),
		"index", strconv.Itoa(i), "pane", strconv.Itoa(p.id), "command", p.command.name,
		"start_dir", p.dir, "local_dir", p.localDir)
	if p.term != nil {
		attrs = append(attrs, nameAttrs("term_title", p.term.Title(), "term_dir", p.term.Dir())...)
	}
	if ag := a.paneAgent(p); ag != nil {
		attrs = append(attrs, nameAttrs("agent_title", ag.Title, "agent", ag.Agent, "agent_status", string(ag.AgentStatus))...)
	}
	if p.muxID != "" {
		attrs = append(attrs, slog.String("mux_id", p.muxID))
		if mp := a.mux[muxKey(s)]; mp != nil {
			if j := slices.IndexFunc(mp.items, func(it muxItem) bool { return it.id == p.muxID }); j >= 0 {
				it := mp.items[j]
				attrs = append(attrs, nameAttrs("mux_title", it.title, "mux_dir", it.dir, "program", it.program, "workspace", it.workspace)...)
			}
		}
	}
	if p.herdrPane != "" {
		attrs = append(attrs, slog.String("herdr_pane", p.herdrPane))
		if snap, info := a.herdrPaneInfo(p); info != nil {
			var tabLabel string
			if j := slices.IndexFunc(snap.Tabs, func(t herdrTab) bool { return t.ID == info.TabID }); j >= 0 {
				tabLabel = snap.Tabs[j].Label
			}
			attrs = append(attrs, nameAttrs("herdr_tab_label", tabLabel, "pane_title", info.Title, "cwd", info.Cwd,
				"program", a.herdr[s.place.key()].programs[info.ID], "workspace", info.WorkspaceID)...)
		}
	}
	return attrs
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

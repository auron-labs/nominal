package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

func TestListHerdrCoreGroupsWorkspaces(t *testing.T) {
	f := &fakeCore{repos: map[string]string{"/home/dev/src/app/web": "/home/dev/src/app/.git\n"}}
	root := f.add("/home/dev/src/app/web", "")
	f.add("/home/dev/src/app", root)
	f.exec("t2", "vim")
	f.add("/home/dev", "")
	f.add("/srv/site", "")
	repos := newCoreRepos()

	items, workspaces := buildHerdrCore(context.Background(), f, "/home/dev", repos, coreLayout{}, f.list())
	want := []muxWorkspace{{id: "t1", name: "app"}, {id: "t3", name: "~"}, {id: "t4", name: "site"}}
	if !slices.Equal(workspaces, want) {
		t.Fatalf("workspaces = %+v", workspaces)
	}
	if items[0].title != "~/src/app/web" || items[1].title != "vim" || items[1].workspace != "t1" {
		t.Fatalf("items = %+v", items)
	}

	// A workspace is named after the folder its first tab is in now, and only
	// the folders of workspaces that did something are looked up again.
	f.cd("t4", "/srv/other")
	if _, workspaces = buildHerdrCore(context.Background(), f, "/home/dev", repos, coreLayout{}, f.list()); workspaces[2].name != "other" {
		t.Fatalf("workspaces = %+v", workspaces)
	}
	if f.execs != 2 {
		t.Fatalf("looked up repositories %d times", f.execs)
	}
}

func TestHerdrCoreWorkspaceTitle(t *testing.T) {
	f := &fakeCore{}
	f.add("/home/dev/src/app", "")
	layout := coreLayout{Format: coreLayoutFormat}
	shown := func() string {
		t.Helper()
		_, workspaces := buildHerdrCore(context.Background(), f, "/home/dev", newCoreRepos(), layout, f.list())
		return workspaces[0].shown()
	}
	f.exec("t1", "claude")
	f.report("t1", "working")
	f.term("t1").Status.Title = "Fix login"
	if got := shown(); got != "Fix login" {
		t.Errorf("one tab: %q", got)
	}

	layout.addTab("t1", "t1")
	layout.Workspaces[0].Name = "api"
	if got := shown(); got != "api" {
		t.Errorf("named by the user: %q", got)
	}

	layout.Workspaces[0].Name = ""
	f.add("/home/dev/src/app", "t1")
	if got := shown(); got != "app" {
		t.Errorf("two tabs: %q", got)
	}

	// The status outlasts the agent, so a shell in front drops the title.
	layout = coreLayout{}
	f.exec("t1", "zsh")
	if got := shown(); got != "app" {
		t.Errorf("agent gone: %q", got)
	}
}

func TestRepoName(t *testing.T) {
	for in, want := range map[string]string{"/src/app/.git\n": "app", "/srv/app.git": "app", "": "", "/src/app/.git/": "app"} {
		if got := repoName(in); got != want {
			t.Errorf("repoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHerdrCoreWorkspaces(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{repos: map[string]string{"/home/dev/src/foo": "/home/dev/src/foo/.git"}}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/foo", "t1")
	f.add("/home/dev/src/bar", "")
	a.programHosts = func(place, string) herdrHost { return f }

	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return s.workspace == "t1" && len(s.tabs) == 2 })
	tt.Frame()
	click(t, tt, "bar")
	if s.workspace != "t3" || len(s.tabs) != 1 || s.tabs[0].panes[0].muxID != "t3" {
		t.Fatalf("showing %q with tabs %v", s.workspace, tabLabels(a, s))
	}

	// The workspace follows its first tab's folder.
	f.cd("t3", "/home/dev/src/baz")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return tt.HasText("baz") })
	if got := tabLabels(a, s); !slices.Equal(got, []string{"~/src/baz"}) {
		t.Fatalf("tabs = %v", got)
	}

	// The tab bar names the program in front, and the folder under a shell.
	tabLabel := func() string { label, _ := a.tabLabel(s.tabs[0].panes[0]); return label }
	if got := tabLabel(); got != "~/src/baz" {
		t.Fatalf("tab bar shows %q", got)
	}
	f.exec("t3", "vim")
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return tabLabel() == "vim" })
	f.cd("t3", "/home/dev/src/baz")

	// A new tab joins the shown workspace; a new workspace is shown alone.
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if run := f.lastRun(); !slices.Contains(run, "/home/dev/src/baz") || !slices.Contains(run, "--keep") || slices.Contains(run, "--label") {
		t.Fatalf("ran %v", run)
	}
	if w := f.layout().workspace("t3"); w == nil || len(w.Tabs) != 2 || w.Tabs[1].Panes[0] != "t4" {
		t.Fatalf("layout %+v", f.layout())
	}
	a.newWorkspace(s)
	waitFor(t, tt, func() bool { return s.workspace == "t5" && len(s.tabs) == 1 })
	if w := f.layout().workspace("t5"); w == nil || len(w.Tabs) != 1 {
		t.Fatalf("the new workspace's terminal joined one: %+v", f.layout())
	}
	waitFor(t, tt, func() bool { return len(a.mux[muxKey(s)].workspaces) == 3 })
	if s.workspace != "t5" || len(s.tabs) != 1 {
		t.Fatalf("showing %q with tabs %v", s.workspace, tabLabels(a, s))
	}
}

func TestHerdrCoreRenameWorkspace(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	tt.Frame()
	name := func() string { return a.mux[muxKey(s)].workspaces[0].name }
	rename := func(from, to string) {
		if err := tt.RightClick(from); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("Rename workspace"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(300 * time.Millisecond)
		fill(t, tt, "Name", to)
		if to == "" {
			tt.Key(0, ui.KeyBackspace)
		}
		click(t, tt, "Save")
	}

	rename("foo", "api")
	waitFor(t, tt, func() bool { return name() == "api" })

	// The name outlasts a change of folder and a later write of the layout.
	f.cd("t1", "/home/dev/src/baz")
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if name() != "api" || f.layout().workspace("t1").Name != "api" {
		t.Fatalf("workspace %q, layout %+v", name(), f.layout())
	}

	rename("api", "")
	waitFor(t, tt, func() bool { return name() == "baz" })

	// Saving the offered name keeps the workspace naming itself.
	if err := tt.RightClick("baz"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Rename workspace"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "Save")
	if a.questionOpen || f.layout().workspace("t1").Name != "" {
		t.Fatalf("dialog open %t, layout %+v", a.questionOpen, f.layout())
	}
}

func TestHerdrCoreWorkspaceMenu(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/bar", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(a.mux[muxKey(s)].workspaces) == 2 })
	tt.Frame()

	if err := tt.RightClick("bar"); err != nil {
		t.Fatal(err)
	}
	// The menu stays open as the app changes under it.
	for range 3 {
		a.changed()
		tt.Advance(time.Second)
		tt.Frame()
	}
	click(t, tt, "Close workspace")
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return len(f.list()) == 1 && f.list()[0].Address == "t1" })
}

func TestProjectOpensInHerdrCore(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/boat/web", "")
	a.programHosts = func(place, string) herdrHost { return f }
	local := place{kind: placeLocal}

	// With nothing open, the installed herdr-core is used.
	a.muxFound, a.muxDetecting = map[string][]string{local.key(): {kindHerdrCore}}, map[string]bool{}
	a.openProject(local, "~/src/boat")
	s := a.selected
	if s.kind != kindHerdrCore {
		t.Fatalf("opened %s", s.kind)
	}
	// A terminal inside the project's folder makes its workspace the project's.
	waitFor(t, tt, func() bool { return s.workspace == "t2" && len(s.tabs) == 1 })

	// The open session is used again, whatever is detected.
	a.muxFound[local.key()] = nil
	a.openProject(local, "~/src/foo")
	if len(a.sessions) != 1 || s.workspace != "t1" {
		t.Fatalf("%d sessions showing %q", len(a.sessions), s.workspace)
	}
	a.openProject(local, "~/src/kite")
	waitFor(t, tt, func() bool { return s.workspace == "t3" })
	if run := f.lastRun(); !slices.Contains(run, "/home/dev/src/kite") {
		t.Fatalf("ran %v", run)
	}
}

func TestLocalProjectsOpenFromSearch(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // the home folder on Windows
	for _, dir := range []string{"code/boat", "code/.hidden"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	a, tt := newTestApp(t)
	a.prefs.Update(func(p *preferences) { p.HerdrProjectsPath = "~/code" })
	a.openPalette()
	waitFor(t, tt, func() bool { return len(a.projects["local"]) > 0 })

	var titles []string
	for _, it := range a.paletteItems() {
		if it.kind == paletteProject {
			titles = append(titles, it.title)
		}
	}
	if !slices.Equal(titles, []string{"boat"}) {
		t.Fatalf("projects = %v", titles)
	}
}

func TestHerdrCoreSplits(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	tab := s.tabs[0]

	// A split is a terminal in the folder of the tab's, beside it in the
	// layout, and stays in the tab once listed.
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(tab.panes) == 2 })
	if run := f.lastRun(); !slices.Contains(run, "/home/dev/src/foo") {
		t.Fatalf("ran %v", run)
	}
	if w := f.layout().workspace("t1"); w == nil || !slices.Equal(w.Tabs[0].Panes, []string{"t1", "t2"}) {
		t.Fatalf("layout %+v", f.layout())
	}
	a.pollMuxNow(s)
	waitFor(t, tt, func() bool { return len(a.mux[muxKey(s)].items) == 2 })
	tt.Frame()
	if len(s.tabs) != 1 || len(tab.panes) != 2 || tab.panes[1].muxID != "t2" || tab.focus != 1 {
		t.Fatalf("tabs %v, panes %d, focus %d", tabLabels(a, s), len(tab.panes), tab.focus)
	}

	// Closing the split ends its terminal; closing the tab ends both.
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(f.list()) == 1 && len(a.mux[muxKey(s)].items) == 1 })
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(f.list()) == 2 && len(tab.panes) == 2 })
	a.removeTab(s, tab)
	// An empty session starts a terminal of its own again.
	waitFor(t, tt, func() bool {
		return !slices.ContainsFunc(f.list(), func(ct coreTerminal) bool { return ct.Address == "t1" || ct.Address == "t3" })
	})
}

func TestHerdrCoreMergesTabs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	f.add("/home/dev/src/foo", "t1")
	a, tt, s := layoutOf(t, f, 2)
	into := s.tabs[0]

	a.mergeTabs(s, into, s.tabs[1])
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 && len(into.panes) == 2 && into.focus == 1 })
	if w := f.layout().workspace("t1"); w == nil || !slices.Equal(w.Tabs[0].Panes, []string{"t1", "t2"}) {
		t.Fatalf("layout %+v", f.layout())
	}
	if len(f.list()) != 2 {
		t.Fatalf("terminals %+v", f.list())
	}
}

// layoutOf opens a session of the core in a new app, and waits for tabs.
func layoutOf(t *testing.T, f *fakeCore, tabs int) (*app, *ui.Tester, *session) {
	t.Helper()
	a, tt := newTestApp(t)
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == tabs })
	return a, tt, s
}

func TestHerdrCoreLayoutSurvivesAFreshSession(t *testing.T) {
	// No herdr-core to attach with: the panes' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	coreSplitDelay = 10 * time.Millisecond
	f := &fakeCore{}
	f.start("/home/dev/src/foo", nil)
	a, tt, s := layoutOf(t, f, 1)

	a.newTab(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(s.tabs[1].panes) == 2 })
	a.newWorkspace(s)
	waitFor(t, tt, func() bool { return s.workspace == "t4" && len(s.tabs) == 1 })
	a.showMuxWorkspace(s, "t1")
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })

	// A drag is written once, after it ends.
	a.selectTab(s, 1)
	s.tabs[1].split.Set(30)
	waitFor(t, tt, func() bool {
		tt.Frame()
		w := f.layout().workspace("t1")
		return w != nil && w.Tabs[1].Split == 30
	})
	want := coreLayout{Format: coreLayoutFormat, Workspaces: []layoutWorkspace{
		{ID: "t1", Tabs: []layoutTab{{Panes: []string{"t1"}}, {Panes: []string{"t2", "t3"}, Split: 30}}},
		{ID: "t4", Tabs: []layoutTab{{Panes: []string{"t4"}}}},
	}}
	if got := f.layout(); !reflect.DeepEqual(got, want) {
		t.Fatalf("layout %+v, want %+v", got, want)
	}

	a2, tt2, s2 := layoutOf(t, f, 2)
	if len(a2.mux[muxKey(s2)].workspaces) != 2 || len(s2.tabs[1].panes) != 2 || s2.tabs[1].split.Get() != 30 || s2.tabs[1].panes[1].muxID != "t3" {
		t.Fatalf("tabs %v, split %v", tabLabels(a2, s2), s2.tabs[1].split.Get())
	}
	tt2.Frame()
}

func TestHerdrCoreLayoutWriteRetriesAConflict(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	f := &fakeCore{}
	f.start("/home/dev/src/foo", nil)
	a, tt, s := layoutOf(t, f, 1)

	f.conflicts = 2
	a.newTab(s)
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if w := f.layout().workspace("t1"); w == nil || len(w.Tabs) != 2 || f.conflicts != 0 || tt.HasText("another client") {
		t.Fatalf("layout %+v, conflicts left %d", f.layout(), f.conflicts)
	}

	f.conflicts = coreWriteTries
	a.newTab(s)
	waitFor(t, tt, func() bool { return tt.HasText("another client keeps changing") })
}

func TestHerdrCoreLayoutFollowsOtherClients(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	f := &fakeCore{}
	f.start("/home/dev/src/foo", nil)
	f.start("/home/dev/src/foo", nil)
	a, tt, s := layoutOf(t, f, 1)
	mp := a.mux[muxKey(s)]

	f.setDoc(coreLayoutDoc, coreLayout{Format: coreLayoutFormat, Workspaces: []layoutWorkspace{
		{ID: "t1", Tabs: []layoutTab{{Panes: []string{"t2"}}, {Panes: []string{"t1"}, Split: 70}}},
	}})
	waitFor(t, tt, func() bool { return len(s.tabs) == 2 })
	if len(mp.workspaces) != 1 || s.tabs[0].panes[0].muxID != "t2" || s.tabs[1].panes[0].muxID != "t1" {
		t.Fatalf("tabs %v", tabLabels(a, s))
	}

	// Another client merges the tabs into one split.
	f.setDoc(coreLayoutDoc, coreLayout{Format: coreLayoutFormat, Workspaces: []layoutWorkspace{
		{ID: "t1", Tabs: []layoutTab{{Panes: []string{"t1", "t2"}, Split: 70}}},
	}})
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 && len(s.tabs[0].panes) == 2 })
	if s.tabs[0].split.Get() != 70 {
		t.Fatalf("split %v", s.tabs[0].split.Get())
	}
}

func TestHerdrCoreNewTerminalLandsBeforeTheLayoutDoes(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	f := &fakeCore{hold: make(chan struct{})}
	f.start("/home/dev/src/foo", nil)
	a, tt, s := layoutOf(t, f, 1)
	mp := a.mux[muxKey(s)]
	tab := s.tabs[0]

	// The terminal is listed, on its own, while the layout isn't written.
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(mp.items) == 2 })
	if len(tab.panes) != 1 || len(s.tabs) != 1 {
		t.Fatalf("tabs %v, panes %d", tabLabels(a, s), len(tab.panes))
	}
	close(f.hold)
	waitFor(t, tt, func() bool { return len(tab.panes) == 2 })
	waitFor(t, tt, func() bool { return len(mp.workspaces) == 1 })
	if len(s.tabs) != 1 || tab.panes[1].muxID != "t2" {
		t.Fatalf("tabs %v", tabLabels(a, s))
	}
}

func TestCoreLayoutReconcile(t *testing.T) {
	// t1 and t4 are placed; t2 is gone; t3 and t5 carry the labels of earlier
	// builds, t6 is split from t3, t7 has neither; t8 is a fifth pane, which starts a workspace of its own.
	doc := coreLayout{Format: coreLayoutFormat, Workspaces: []layoutWorkspace{
		{ID: "t1", Tabs: []layoutTab{{Panes: []string{"t2"}}, {Panes: []string{"t4", "t1", "t9", "t10", "t8"}, Split: 40}}},
	}}
	terms := []coreTerminal{
		{Address: "t1"},
		{Address: "t3", Labels: map[string]string{coreWorkspaceLabel: "t1"}},
		{Address: "t4"},
		{Address: "t5", Labels: map[string]string{coreWorkspaceLabel: "t0"}},
		{Address: "t6", Labels: map[string]string{coreWorkspaceLabel: "t1", coreSplitLabel: "t3"}},
		{Address: "t7"},
		{Address: "t8"},
		{Address: "t9"},
		{Address: "t10"},
	}
	want := coreLayout{Format: coreLayoutFormat, Workspaces: []layoutWorkspace{
		{ID: "t1", Tabs: []layoutTab{{Panes: []string{"t4", "t1", "t9", "t10"}, Split: 40}, {Panes: []string{"t3", "t6"}}}},
		{ID: "t0", Tabs: []layoutTab{{Panes: []string{"t5"}}}},
		{ID: "t7", Tabs: []layoutTab{{Panes: []string{"t7"}}}},
		{ID: "t8", Tabs: []layoutTab{{Panes: []string{"t8"}}}},
	}}
	if got := doc.reconcile(terms); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCoreSplits(t *testing.T) {
	items := []muxItem{{id: "t1"}, {id: "t2", split: "t1"}, {id: "t3", split: "t1"}, {id: "t4", split: "t9"}}
	tabs, splits := coreSplits(items)
	if len(tabs) != 2 || tabs[0].id != "t1" || tabs[1].id != "t4" || len(splits["t1"]) != 2 {
		t.Fatalf("tabs %v, splits %v", tabs, splits)
	}
}

func (f *fakeCore) list() []coreTerminal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.terms)
}

// fakeCore is a herdr-core that answers its CLI and its JSON-RPC API from
// terminals it keeps.
type fakeCore struct {
	mu    sync.Mutex
	terms []coreTerminal
	// repos is what git prints of folders: the directory, then a tab and the
	// branch.
	repos map[string]string
	execs int
	runs  [][]string
	// stale makes starts fail as a core does after its executable was replaced,
	// until it restarts, which restarts counts.
	stale    bool
	restarts int
	started  int
	// seq numbers the events, which go to subs.
	seq  uint64
	subs []*fakeCoreConn
	// docs are the documents. conflicts makes the next doc.set calls fail as
	// if another client wrote the document first.
	docs      map[string]fakeDoc
	conflicts int
	// hold, when set, holds back doc.set until it is closed.
	hold chan struct{}
}

type fakeDoc struct {
	value   json.RawMessage
	version uint64
}

// emit sends an event of terminal addr to the subscribers; the caller holds
// f.mu.
func (f *fakeCore) emit(typ, addr string, data any) {
	f.seq++
	f.notify(false, map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": typ, "terminal": addr, "seq": f.seq, "data": data}})
}

// notify sends note to the subscribers of terminals, or of documents.
func (f *fakeCore) notify(docs bool, note any) {
	line, _ := json.Marshal(note)
	for _, c := range f.subs {
		if c.docsOnly == docs {
			c.enqueue(append(line, '\n'))
		}
	}
}

// setDoc writes a document as another client does.
func (f *fakeCore) setDoc(name string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := json.Marshal(value)
	f.storeDoc(name, raw, f.docs[name].version)
}

// storeDoc keeps a document of version+1 and tells its subscribers.
func (f *fakeCore) storeDoc(name string, value json.RawMessage, version uint64) uint64 {
	if f.docs == nil {
		f.docs = map[string]fakeDoc{}
	}
	version++
	f.docs[name] = fakeDoc{value: value, version: version}
	f.seq++
	f.notify(true, map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": "doc", "seq": f.seq, "data": map[string]any{"name": name, "version": version}}})
	return version
}

// layout is the layout document as the app wrote it.
func (f *fakeCore) layout() coreLayout {
	f.mu.Lock()
	defer f.mu.Unlock()
	return parseCoreLayout(f.docs[coreLayoutDoc].value)
}

// resync tells the subscribers they missed events, with the terminals now.
func (f *fakeCore) resync() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.notify(false, map[string]any{"jsonrpc": "2.0", "method": "missed", "params": map[string]any{"seq": f.seq, "terminals": f.terms}})
}

// drop ends the subscribers' streams.
func (f *fakeCore) drop() {
	f.mu.Lock()
	subs := slices.Clone(f.subs)
	f.mu.Unlock()
	for _, c := range subs {
		_ = c.Close()
	}
}

// add starts a shell in dir, in workspace when it is not "", and returns its
// address.
func (f *fakeCore) add(dir, workspace string) string {
	labels := map[string]string{}
	if workspace != "" {
		labels[coreWorkspaceLabel] = workspace
	}
	return f.start(dir, labels)
}

func (f *fakeCore) start(dir string, labels map[string]string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	addr := "t" + strconv.Itoa(f.started)
	f.terms = append(f.terms, coreTerminal{Address: addr, Cwd: dir, Labels: labels, Foreground: &coreForeground{Name: "zsh", Cwd: dir}})
	f.emit("created", addr, f.terms[len(f.terms)-1])
	return addr
}

func (f *fakeCore) term(addr string) *coreTerminal {
	i := slices.IndexFunc(f.terms, func(ct coreTerminal) bool { return ct.Address == addr })
	return &f.terms[i]
}

// lose and recover emit the loss of the program of addr and its restart as a
// shell.
func (f *fakeCore) lose(addr string)    { f.emitLifecycle("lost", addr) }
func (f *fakeCore) recover(addr string) { f.emitLifecycle("restarted", addr) }

func (f *fakeCore) emitLifecycle(typ, addr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emit(typ, addr, map[string]any{})
}

// cd moves the shell of addr to dir.
func (f *fakeCore) cd(addr, dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Foreground = &coreForeground{Name: "zsh", Cwd: dir}
	f.emit("foreground", addr, ct.Foreground)
}

// exec runs program in the shell of addr.
func (f *fakeCore) exec(addr, program string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Foreground = &coreForeground{Name: program, Cwd: ct.Foreground.Cwd}
	f.emit("foreground", addr, ct.Foreground)
}

// report sets the status the program in front of addr reported.
func (f *fakeCore) report(addr, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ct := f.term(addr)
	ct.Reported, ct.Status = true, &coreStatus{State: state, App: "claude"}
	f.emit("status", addr, map[string]any{"reported": true, "status": ct.Status})
}

func (f *fakeCore) lastRun() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

func (f *fakeCore) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	switch args[0] {
	case "kill":
		f.terms = slices.DeleteFunc(f.terms, func(ct coreTerminal) bool { return ct.Address == args[1] })
		f.emit("removed", args[1], map[string]any{})
	case "run":
		f.runs = append(f.runs, args)
	case "server":
		f.restarts++
		f.stale = false
	}
	stale := args[0] == "run" && f.stale
	f.mu.Unlock()
	if stale {
		return nil, &herdrError{Kind: "unavailable", Message: "holder build 1 is not current for core build 2"}
	}
	if args[0] != "run" {
		return nil, nil
	}
	labels := map[string]string{}
	for i, arg := range args {
		if arg == "--label" {
			k, v, _ := strings.Cut(args[i+1], "=")
			labels[k] = v
		}
	}
	out, _ := json.Marshal(map[string]string{"address": f.start(args[slices.Index(args, "--cwd")+1], labels)})
	return out, nil
}

func (f *fakeCore) stream(_ context.Context, args ...string) (io.ReadWriteCloser, error) {
	if args[0] != "connect" {
		return nil, errors.New("unexpected " + strings.Join(args, " "))
	}
	return newFakeCoreConn(f), nil
}

func (f *fakeCore) startServer(context.Context) error    { return nil }
func (f *fakeCore) home(context.Context) (string, error) { return "/home/dev", nil }
func (f *fakeCore) release()                             {}

// fakeCoreConn answers each request line written to it with a line to read;
// once it subscribed, it reads the events too.
type fakeCoreConn struct {
	core *fakeCore
	// docsOnly is set once it subscribed to documents alone.
	docsOnly bool
	mu       sync.Mutex
	cond     *sync.Cond
	buf      bytes.Buffer
	closed   bool
}

func newFakeCoreConn(f *fakeCore) *fakeCoreConn {
	c := &fakeCoreConn{core: f}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *fakeCoreConn) enqueue(line []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf.Write(line)
	c.cond.Broadcast()
}

func (c *fakeCoreConn) Write(b []byte) (int, error) {
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Argv    []string        `json:"argv"`
			Docs    []string        `json:"docs"`
			Name    string          `json:"name"`
			Value   json.RawMessage `json:"value"`
			Version uint64          `json:"version"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b, &req); err != nil {
		return 0, fmt.Errorf("read request: %w", err)
	}
	f := c.core
	if req.Method == "doc.set" && f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	var result, failure any
	switch req.Method {
	case "terminal.list":
		result = map[string]any{"terminals": slices.Clone(f.terms)}
	case "events.subscribe":
		c.docsOnly = len(req.Params.Docs) > 0
		result = map[string]any{"seq": f.seq, "terminals": slices.Clone(f.terms)}
		if c.docsOnly {
			result = map[string]any{"seq": f.seq, "terminals": []coreTerminal{}}
		}
		f.subs = append(f.subs, c)
	case "doc.get":
		d := f.docs[req.Params.Name]
		if d.value == nil {
			d.value = json.RawMessage("null")
		}
		result = map[string]any{"value": d.value, "version": d.version}
	case "doc.set":
		d := f.docs[req.Params.Name]
		if f.conflicts > 0 {
			f.conflicts--
			f.storeDoc(req.Params.Name, d.value, d.version)
			d = f.docs[req.Params.Name]
		}
		if d.version != req.Params.Version {
			failure = map[string]any{"code": -32000, "message": "conflict", "data": map[string]any{"kind": "conflict"}}
			break
		}
		result = map[string]any{"version": f.storeDoc(req.Params.Name, req.Params.Value, d.version)}
	case "machine.exec":
		f.execs++
		var out strings.Builder
		for _, dir := range req.Params.Argv[4:] {
			out.WriteString(strings.TrimSuffix(f.repos[dir], "\n") + "\n")
		}
		result = map[string]any{"stdout": []byte(out.String())}
	}
	msg := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
	if failure != nil {
		msg = map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": failure}
	}
	reply, _ := json.Marshal(msg)
	c.enqueue(append(reply, '\n'))
	f.mu.Unlock()
	return len(b), nil
}

func (c *fakeCoreConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.buf.Len() == 0 && !c.closed {
		c.cond.Wait()
	}
	if c.buf.Len() == 0 {
		return 0, io.EOF
	}
	return c.buf.Read(b) //nolint:wrapcheck // io.Reader contract
}

func (c *fakeCoreConn) Close() error {
	c.core.mu.Lock()
	c.core.subs = slices.DeleteFunc(c.core.subs, func(x *fakeCoreConn) bool { return x == c })
	c.core.mu.Unlock()
	c.mu.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.mu.Unlock()
	return nil
}

func TestCreateMuxRestartsAStaleCoreOnce(t *testing.T) {
	f := &fakeCore{stale: true}
	id, err := createMux(context.Background(), f, kindHerdrCore, "/home/dev")
	if err != nil || id != "t1" || f.restarts != 1 || len(f.runs) != 2 {
		t.Fatalf("id %q, err %v, %d restarts, %d starts", id, err, f.restarts, len(f.runs))
	}
}

func TestCreateMuxReportsOtherRefusalsWithoutRestart(t *testing.T) {
	f := &refusingCore{fakeCore: &fakeCore{}, err: &herdrError{Kind: "spawn_failed", Message: "cannot start"}}
	if _, err := createMux(context.Background(), f, kindHerdrCore, "/home/dev"); err == nil || !strings.Contains(err.Error(), "cannot start") || f.restarts != 0 {
		t.Fatalf("err %v, %d restarts", err, f.restarts)
	}
}

// refusingCore refuses every start with err.
type refusingCore struct {
	*fakeCore
	err error
}

func (r *refusingCore) run(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == "run" {
		return nil, r.err
	}
	return r.fakeCore.run(ctx, args...)
}

func TestCoreTitleOfAgents(t *testing.T) {
	front := func(program string, status *coreStatus) coreTerminal {
		return coreTerminal{Title: "Fix the build", Status: status, Foreground: &coreForeground{Name: program, Cwd: "/home/dev/app"}}
	}
	for _, c := range []struct {
		term coreTerminal
		want string
	}{
		{front("claude", nil), "Fix the build"},
		{front("node", &coreStatus{State: "working"}), "Fix the build"},
		{front("node", &coreStatus{State: "working", Title: "Review"}), "Review"},
		{front("vim", nil), "vim"},
		{front("zsh", &coreStatus{State: "idle"}), "~/app"},
		{coreTerminal{Foreground: &coreForeground{Name: "codex"}}, "codex"},
		{coreTerminal{Foreground: &coreForeground{Name: "bun", Argv: []string{"bun", "run", "dev", "--port=34"}}}, "[bun] dev"},
		// herdr's UI names the terminals it starts "herdr-ui".
		{coreTerminal{Name: "herdr-ui", Title: "SBOM scanner", Status: &coreStatus{State: "done"}, Foreground: &coreForeground{Name: "claude"}}, "SBOM scanner"},
		{coreTerminal{Name: "api", Foreground: &coreForeground{Name: "zsh"}}, "api"},
		{coreTerminal{Name: "api", Foreground: &coreForeground{Name: "vim"}}, "api"},
	} {
		if got := coreTitle(c.term, "/home/dev"); got != c.want {
			t.Errorf("coreTitle(%s, %+v) = %q, want %q", c.term.Foreground.Name, c.term.Status, got, c.want)
		}
	}
}

func TestHerdrCoreWorkspaceShortcuts(t *testing.T) {
	// No herdr-core to attach with: the tabs' terminals fail to start.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }

	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return s.workspace == "t1" && len(s.tabs) == 1 })
	press := func(id action) {
		tt.Frame()
		tt.Key(defaultBinding(id).mods, defaultBinding(id).key)
	}

	press(actNewWorkspace)
	waitFor(t, tt, func() bool { return s.workspace == "t2" && len(s.tabs) == 1 })

	press(actCloseWorkspace)
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return s.workspace == "t1" && len(f.list()) == 1 })

	// Closing the last one leaves none rather than starting another.
	press(actCloseWorkspace)
	tt.Frame()
	click(t, tt, "Close")
	waitFor(t, tt, func() bool { return len(s.tabs) == 0 && len(f.list()) == 0 })
	if s.muxCreating != 0 || len(f.runs) != 1 {
		t.Fatalf("started %d terminals", len(f.runs))
	}
}

func TestCoreWorkspaceShowsItsBranch(t *testing.T) {
	f := &fakeCore{repos: map[string]string{"/home/dev/src/app": "/home/dev/src/app/.git\tmain"}}
	repos := newCoreRepos()
	terms := []coreTerminal{{Address: "t1", Cwd: "/home/dev/src/app"}}
	build := func() muxWorkspace {
		_, workspaces := buildHerdrCore(context.Background(), f, "/home/dev", repos, coreLayout{}, terms)
		return workspaces[0]
	}
	if w := build(); w.name != "app" || w.branch != "main" {
		t.Fatalf("workspace %+v", w)
	}
	build()
	if f.execs != 1 {
		t.Fatalf("git asked %d times with nothing happening", f.execs)
	}
	f.repos["/home/dev/src/app"] = "/home/dev/src/app/.git\tfix"
	terms[0].Title = "git switch fix"
	if w := build(); w.branch != "fix" {
		t.Fatalf("branch %q after a switch", w.branch)
	}
}

func TestCoreGridIsKeptInTheLayout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, tt := newTestApp(t)
	f := &fakeCore{}
	f.add("/home/dev/src/foo", "")
	a.programHosts = func(place, string) herdrHost { return f }
	s := a.openSession(place{kind: placeLocal}, kindHerdrCore, "~")
	waitFor(t, tt, func() bool { return len(s.tabs) == 1 })
	tab := s.tabs[0]
	a.toggleSplit()
	waitFor(t, tt, func() bool { return len(tab.panes) == 2 })
	a.splitGrid()
	waitFor(t, tt, func() bool { return len(tab.panes) == 4 })
	if w := f.layout().workspace("t1"); w == nil || !slices.Equal(w.Tabs[0].Panes, []string{"t1", "t3", "t2", "t4"}) || w.Tabs[0].Lead != 2 {
		t.Fatalf("layout %+v", f.layout())
	}

	// Closing a pane ends its terminal alone; its neighbour takes its room.
	a.removePane(s, tab, tab.panes[0])
	waitFor(t, tt, func() bool { return len(f.list()) == 3 && len(a.mux[muxKey(s)].items) == 3 })
	tt.Frame()
	ids := make([]string, 0, len(tab.panes))
	for _, p := range tab.panes {
		ids = append(ids, p.muxID)
	}
	if len(s.tabs) != 1 || s.tabs[0] != tab || tab.lead != 1 || !slices.Equal(ids, []string{"t3", "t2", "t4"}) {
		t.Fatalf("tabs %d, panes %v, lead %d", len(s.tabs), ids, tab.lead)
	}
}

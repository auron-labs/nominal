package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"math"
	"nominal/locales"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/ui"
)

// A multiplexer session shows the tmux or zellij sessions, or the herdr-core
// terminals, at its place as its tabs. Each tab attaches to one in a terminal
// of its own, where the multiplexer draws itself.
const (
	kindTmux      = "tmux"
	kindZellij    = "zellij"
	kindHerdrCore = "herdr-core"
)

// muxKinds are the multiplexers, in the order New session offers them. Each
// is also the name of its program.
var muxKinds = []string{kindTmux, kindZellij, kindHerdrCore}

func isMux(kind string) bool { return slices.Contains(muxKinds, kind) }

// mirrored reports whether a session of kind shows what a server at its place
// has (herdr's panes, a multiplexer's sessions) rather than tabs of its own.
func mirrored(kind string) bool { return kind == kindHerdr || isMux(kind) }

// canSplit reports whether a tab of a session of kind splits into two panes.
// herdr-core's terminals are split by the layout document.
func canSplit(kind string) bool { return !mirrored(kind) || kind == kindHerdrCore }

// muxItem is a tmux or zellij session, or a herdr-core terminal.
type muxItem struct {
	// id is what attaching names: a session's name or a terminal's address.
	id    string
	title string
	dir   string
	// workspace is the herdr-core workspace of a terminal, and split the
	// terminal whose tab it is split from. A split tab's first terminal also
	// carries the tab's shares and lead, as layoutTab has them.
	workspace, split string
	splitPercent     int
	crossPercent     int
	lead             int
	// vertical is set on the other terminals of a tab split top and bottom.
	vertical bool
	// agent is the agent a herdr-core terminal reports, or nil.
	agent *herdrAgent
	// lost is set while herdr-core recovers a terminal whose program was lost.
	lost bool
	// program is what runs in front of a herdr-core terminal's shell, "" while
	// the shell is.
	program string
}

func muxListArgs(kind string) []string {
	if kind == kindTmux {
		return []string{"list-sessions", "-F", "#{session_name}\t#{session_path}"}
	}
	return []string{"list-sessions", "--no-formatting"}
}

// muxAttachArgs attaches to id. A herdr-core terminal first shows history
// lines of its scrollback, so a tab attached later is not blank.
func muxAttachArgs(kind, id string, history int) []string {
	switch kind {
	case kindTmux:
		return []string{"attach-session", "-t", "=" + id}
	case kindHerdrCore:
		return []string{"attach", "--history", strconv.Itoa(history), id}
	}
	return []string{"attach", id}
}

func muxKillArgs(kind, id string) []string {
	switch kind {
	case kindTmux:
		return []string{"kill-session", "-t", "=" + id}
	case kindZellij:
		// A killed session stays, to be resurrected.
		return []string{"delete-session", "--force", id}
	}
	return []string{"kill", id}
}

// parseMuxList reads what muxListArgs printed.
func parseMuxList(kind string, out []byte) ([]muxItem, error) {
	var items []muxItem
	switch kind {
	case kindTmux:
		for line := range strings.Lines(string(out)) {
			name, dir, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
			if name != "" {
				items = append(items, muxItem{id: name, title: name, dir: dir})
			}
		}
	case kindZellij:
		// "name [Created 2m ago] (current)"; exited sessions would be
		// resurrected by attaching, so they are left out.
		for line := range strings.Lines(string(out)) {
			name, _, listed := strings.Cut(line, " [Created ")
			if !listed || strings.Contains(line, "(EXITED") {
				continue
			}
			items = append(items, muxItem{id: name, title: name})
		}
	}
	return items, nil
}

// muxNone reports whether a failed list means there is nothing to list: no
// tmux server runs yet, or zellij has no session.
func muxNone(err error) bool {
	var he *herdrError
	if !errors.As(err, &he) {
		return false
	}
	for _, s := range []string{"no server running", "error connecting to", "No active zellij sessions"} {
		if strings.Contains(he.Message, s) {
			return true
		}
	}
	return false
}

func listMux(ctx context.Context, h herdrHost, kind string) ([]muxItem, error) {
	out, err := h.run(ctx, muxListArgs(kind)...)
	if muxNone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseMuxList(kind, out)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// muxName is a name for a new zellij session in dir that is not taken.
func muxName(dir string, taken []string) string {
	base := strings.Trim(unsafeName.ReplaceAllString(path.Base(strings.ReplaceAll(dir, `\`, "/")), "-"), "-")
	if base == "" {
		base = "session"
	}
	name := base
	for n := 2; slices.Contains(taken, name); n++ {
		name = base + "-" + strconv.Itoa(n)
	}
	return name
}

// createMux starts a session, or terminal, of kind in dir without attaching
// to it, and returns its id.
func createMux(ctx context.Context, h herdrHost, kind, dir string) (string, error) {
	switch kind {
	case kindTmux:
		out, err := h.run(ctx, "new-session", "-d", "-P", "-F", "#{session_name}", "-c", dir)
		return strings.TrimSpace(string(out)), err
	case kindZellij:
		// The short list has exited sessions too, whose name would resurrect
		// them instead of starting a session.
		out, err := h.run(ctx, "list-sessions", "--short")
		if err != nil && !muxNone(err) {
			return "", err
		}
		name := muxName(dir, strings.Split(strings.ReplaceAll(string(out), "\r", ""), "\n"))
		_, err = h.run(ctx, "attach", "--create-background", name, "options", "--default-cwd", dir)
		return name, err
	}
	args := []string{"run", "--bg", "--json", "--keep", "--no-parent", "--cwd", dir}
	out, err := h.run(ctx, args...)
	if staleCore(err) {
		// Programs keep running through a planned restart.
		if _, rerr := h.run(ctx, "server", "restart", "--json"); rerr != nil {
			return "", fmt.Errorf("restart herdr-core: %w", rerr)
		}
		out, err = h.run(ctx, args...)
	}
	if err != nil {
		return "", err
	}
	var t struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(out, &t); err != nil || t.Address == "" {
		return "", fmt.Errorf("read the started herdr-core terminal %q: %w", out, err)
	}
	return t.Address, nil
}

// staleCore reports whether err is herdr-core refusing to start a terminal
// because its executable was replaced while it ran: its holder is another
// build, which only a restart of the core cures.
func staleCore(err error) bool {
	var he *herdrError
	return errors.As(err, &he) && he.Kind == "unavailable" && strings.Contains(he.Message, "holder build")
}

// muxPlace is what the app knows of a multiplexer at a place with open
// sessions of it. It is read and written on the main thread.
type muxPlace struct {
	host herdrHost
	// refs counts the open sessions watching it.
	refs   int
	cancel context.CancelFunc
	// items are the last listed; loaded is set once a list arrived. err is the
	// last list's failure, which keeps the items.
	items  []muxItem
	loaded bool
	// workspaces are herdr-core's, from the same list as items; doc is its
	// layout document.
	workspaces []muxWorkspace
	doc        coreDoc
	// commands are the commands running in herdr-core's terminals, by id.
	commands  map[string]commandRun
	err       error
	home      string
	poke      chan struct{}
	attention attentionState
}

func muxKey(s *session) string { return s.kind + "@" + s.place.key() }

// newMuxHost makes the host that runs program at pl; tests replace it.
func (a *app) newMuxHost(pl place, program string) herdrHost {
	if a.programHosts != nil {
		return a.programHosts(pl, program)
	}
	return a.programHost(pl, program)
}

// watchMux starts listing the multiplexer of s at its place, or counts
// another watcher of it.
func (a *app) watchMux(s *session) {
	key := muxKey(s)
	if mp := a.mux[key]; mp != nil {
		mp.refs++
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	mp := &muxPlace{host: a.newMuxHost(s.place, s.kind), refs: 1, cancel: cancel, poke: make(chan struct{}, 1)}
	if a.mux == nil {
		a.mux = map[string]*muxPlace{}
	}
	a.mux[key] = mp
	if s.kind == kindHerdrCore {
		first, finish := a.track(ctx, "load herdr-core")
		go a.followCore(ctx, first, finish, key, mp)
	} else {
		first, finish := a.track(ctx, "load "+s.kind)
		go a.pollMux(ctx, first, finish, key, s.kind, mp)
	}
}

// unwatchMux ends one watch; the last stops the listing and releases the host.
func (a *app) unwatchMux(s *session) {
	key := muxKey(s)
	mp := a.mux[key]
	if mp == nil {
		return
	}
	if mp.refs--; mp.refs > 0 {
		return
	}
	mp.cancel()
	go mp.host.release() // waits for a listing stuck on a silent connection
	delete(a.mux, key)
}

// pollMux lists a tmux or zellij place's sessions until ctx ends and hands
// each list to the main thread.
// The first listing runs under first, which traces it, and then calls loaded.
func (a *app) pollMux(ctx, first context.Context, loaded func(error), key, kind string, mp *muxPlace) {
	defer errorreport.RecoverAndRepanicWithTags("mux.poll", kind)
	tick := time.NewTicker(herdrPollInterval)
	defer tick.Stop()
	var home string
	for {
		parent := ctx
		if loaded != nil {
			parent = first
		}
		pollCtx, cancel := context.WithTimeout(parent, herdrTimeout)
		var (
			items []muxItem
			err   error
		)
		if home == "" {
			home, err = mp.host.home(pollCtx)
		}
		if err == nil {
			items, err = listMux(pollCtx, mp.host, kind)
		}
		cancel()
		a.muxListed(key, kind, mp, home, items, nil, err) //nolint:contextcheck // runs on the main thread, outside the poll
		if done := loaded; done != nil {
			loaded = nil
			a.update(func() { done(err) })
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-mp.poke:
		}
	}
}

// followCore keeps a subscription to the events of a herdr-core place until
// ctx ends. When it is lost the error shows and the subscription is made again
// after a pause, which a poke cuts short.
// first traces reaching the place, and loaded ends it with the first listing.
func (a *app) followCore(ctx, first context.Context, loaded func(error), key string, mp *muxPlace) {
	defer errorreport.RecoverAndRepanicWithTags("mux.follow", kindHerdrCore)
	var home string
	// shortcut: git is asked when a workspace's terminals do something, so a
	// branch switched outside them shows once they next do.
	repos := newCoreRepos()
	for {
		var err error
		if home == "" {
			parent := ctx
			if loaded != nil {
				parent = first
			}
			homeCtx, cancel := context.WithTimeout(parent, herdrTimeout)
			home, err = mp.host.home(homeCtx)
			cancel()
		}
		if err == nil {
			err = streamHerdrCore(ctx, mp.host, herdrTimeout, home, repos, &mp.doc, func(items []muxItem, workspaces []muxWorkspace) { //nolint:contextcheck // runs on the main thread, outside the stream
				a.muxListed(key, kindHerdrCore, mp, home, items, workspaces, nil)
				if done := loaded; done != nil {
					loaded = nil
					a.update(func() { done(nil) })
				}
			})
		}
		if ctx.Err() != nil {
			return
		}
		a.muxListed(key, kindHerdrCore, mp, home, nil, nil, err) //nolint:contextcheck // as above
		if done := loaded; done != nil {
			loaded = nil
			a.update(func() { done(err) })
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(herdrPollInterval):
		case <-mp.poke:
		}
	}
}

// muxListed hands the main thread what a list of the place of key found, or
// the error it failed with, which keeps the items listed before.
func (a *app) muxListed(key, kind string, mp *muxPlace, home string, items []muxItem, workspaces []muxWorkspace, err error) {
	a.update(func() {
		if a.mux[key] != mp {
			return
		}
		mp.err, mp.home = err, home
		if err == nil {
			mp.items, mp.workspaces, mp.loaded = items, workspaces, true
		}
		for _, s := range a.sessions {
			if s.started && muxKey(s) == key {
				a.syncMuxSession(s)
			}
		}
		if i := slices.IndexFunc(a.sessions, func(s *session) bool { return muxKey(s) == key }); err != nil && i >= 0 {
			a.sandboxTrouble(a.sessions[i].place.remote)
		}
		if kind == kindHerdrCore {
			a.notifyAgents(&mp.attention, func(s *session) bool { return muxKey(s) == key })
			if i := slices.IndexFunc(a.sessions, func(s *session) bool { return muxKey(s) == key }); err == nil && i >= 0 {
				a.trackCoreCommands(a.sessions[i], mp)
			}
		}
	})
}

func (a *app) pollMuxNow(s *session) {
	if mp := a.mux[muxKey(s)]; mp != nil {
		select {
		case mp.poke <- struct{}{}:
		default:
		}
	}
	a.changed()
}

// muxAsync runs work against the host of s off the main thread and calls done
// with its error on it. The work is traced as name, unless name is "".
func (a *app) muxAsync(name string, s *session, work func(ctx context.Context, mp *muxPlace) error, done func(error)) {
	mp := a.mux[muxKey(s)]
	if mp == nil {
		done(errHerdrNotWatched)
		return
	}
	parent, finish := context.Background(), func(error) {}
	if name != "" {
		parent, finish = a.track(parent, name)
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, herdrTimeout)
		defer cancel()
		err := work(ctx, mp)
		a.update(func() {
			done(err)
			finish(err)
		})
	}()
}

// syncMuxSession makes the session's tabs the listed items, keeping the tabs
// of those still there. A multiplexer with nothing to list starts one in the
// session's folder, once.
func (a *app) syncMuxSession(s *session) {
	mp := a.mux[muxKey(s)]
	if mp == nil || !mp.loaded || mp.err != nil {
		return
	}
	if s.kind == kindHerdrCore && s.pendingProject != "" {
		a.showPendingCoreProject(s, mp)
	}
	if len(mp.items) == 0 && !s.workspaceAsked {
		s.workspaceAsked = true
		a.newMuxTab(s, s.folder, "")
		return
	}
	items := mp.items
	var splits map[string][]muxItem
	if s.kind == kindHerdrCore {
		var ok bool
		if items, ok = coreWorkspaceItems(s, mp); !ok {
			return
		}
		items, splits = coreSplits(items)
	}
	var shownID string
	if t := s.activeTab(); t != nil {
		shownID = t.panes[0].muxID
	}
	old := s.tabs
	tabs := make([]*tab, 0, len(items))
	for _, it := range items {
		var t *tab
		if i := slices.IndexFunc(old, func(t *tab) bool { return t.panes[0].muxID == it.id }); i >= 0 {
			t = old[i]
			// zellij lists no folder; followZellij reads the shown tab's.
			if it.dir != "" {
				t.panes[0].dir = it.dir
			}
			syncCoreSplit(t, it.splitPercent, it.crossPercent)
			old = slices.Delete(old, i, i+1)
		} else {
			t = a.newMuxTabFor(s, it)
		}
		a.syncCoreLost(t.panes[0], it)
		a.syncCoreSplitPanes(s, t, splits[it.id])
		t.lead = it.lead
		tabs = append(tabs, t)
	}
	for _, t := range old {
		for _, p := range t.panes {
			p.close()
		}
	}
	s.tabs = tabs
	s.active = max(0, slices.IndexFunc(tabs, func(t *tab) bool { return t.panes[0].muxID == shownID }))
	if s.pendingPane != "" {
		for i, t := range tabs {
			if j := slices.IndexFunc(t.panes, func(p *pane) bool { return p.muxID == s.pendingPane }); j >= 0 {
				t.focus, s.pendingPane = j, ""
				a.selectTab(s, i)
			}
		}
	}
	if s == a.selected && (s.activeTab() == nil || s.activeTab().panes[0].muxID != shownID) {
		a.endFind()
		a.filesFollow(a.activePane())
	}
	a.changed()
}

// syncCoreSplitPanes makes the panes after the first of t those of splits,
// keeping the ones still there.
func (a *app) syncCoreSplitPanes(s *session, t *tab, splits []muxItem) {
	focused := t.active()
	panes := []*pane{t.panes[0]}
	for _, sp := range splits {
		t.vertical = sp.vertical
		i := slices.IndexFunc(t.panes, func(p *pane) bool { return p.muxID == sp.id })
		if i < 0 {
			panes = append(panes, a.newMuxPane(s, sp))
			continue
		}
		p := t.panes[i]
		p.dir = sp.dir
		a.syncCoreLost(p, sp)
		panes = append(panes, p)
	}
	for _, p := range t.panes {
		if !slices.Contains(panes, p) {
			p.close()
		}
	}
	t.panes, t.focus = panes, max(0, slices.Index(panes, focused))
}

// syncCoreLost shows a pane whose terminal's program was lost as reconnecting:
// its attach ended with the loss, and herdr-core brings the terminal back as
// a shell in place, after which the pane attaches again.
func (a *app) syncCoreLost(p *pane, it muxItem) {
	switch {
	case it.lost && !p.lost:
		p.lost, p.status = true, statusConnecting
	case !it.lost && p.lost:
		p.lost = false
		a.reconnect(p)
	}
}

// coreWorkspaceItems picks the herdr-core workspace s shows and returns its
// terminals: a created workspace once it is listed, else the one shown so far
// while it lasts, else the first. ok is false while a created workspace isn't
// listed yet, when the tabs are left as they are.
func coreWorkspaceItems(s *session, mp *muxPlace) (items []muxItem, ok bool) {
	listed := func(id string) bool {
		return slices.ContainsFunc(mp.workspaces, func(w muxWorkspace) bool { return w.id == id })
	}
	if s.pendingWorkspace != "" {
		if !listed(s.pendingWorkspace) {
			return nil, false
		}
		s.workspace, s.pendingWorkspace = s.pendingWorkspace, ""
	}
	if !listed(s.workspace) {
		s.workspace = ""
		if len(mp.workspaces) > 0 {
			s.workspace = mp.workspaces[0].id
		}
	}
	for _, it := range mp.items {
		if it.workspace == s.workspace {
			items = append(items, it)
		}
	}
	return items, true
}

// coreSplits takes out of items the terminals split from another's tab, by
// that terminal's id. One whose terminal is gone, or whose tab is full, is a
// tab of its own.
func coreSplits(items []muxItem) (tabs []muxItem, splits map[string][]muxItem) {
	listed := func(id string) bool { return slices.ContainsFunc(items, func(it muxItem) bool { return it.id == id }) }
	splits = map[string][]muxItem{}
	for _, it := range items {
		if it.split != "" && len(splits[it.split]) < maxPanes-1 && listed(it.split) {
			splits[it.split] = append(splits[it.split], it)
			continue
		}
		tabs = append(tabs, it)
	}
	return tabs, splits
}

// showMuxWorkspace shows the session with the herdr-core workspace id.
func (a *app) showMuxWorkspace(s *session, id string) {
	a.selectSession(s)
	s.workspace, s.pendingWorkspace = id, ""
	if s.started {
		a.syncMuxSession(s)
	}
	a.changed()
}

// newMuxTabFor makes the tab that attaches to it and starts its terminal.
func (a *app) newMuxTabFor(s *session, it muxItem) *tab {
	a.nextID++
	t := &tab{id: a.nextID, panes: []*pane{a.newMuxPane(s, it)}, split: ui.NewSignal(float32(50)), cross: ui.NewSignal(float32(50)), docSplit: 50, docCross: 50}
	syncCoreSplit(t, it.splitPercent, it.crossPercent)
	return t
}

// syncCoreSplit takes the shares the layout document has for a tab, unless
// the tab was resized since the document was last taken.
func syncCoreSplit(t *tab, split, cross int) {
	syncCoreShare(t.split, &t.docSplit, split)
	syncCoreShare(t.cross, &t.docCross, cross)
}

func syncCoreShare(share *ui.Signal[float32], doc *int, percent int) {
	if percent == 0 || percent == *doc {
		return
	}
	if roundPercent(share) == *doc {
		share.Set(float32(percent))
	}
	*doc = percent
}

func roundPercent(share *ui.Signal[float32]) int { return int(math.Round(float64(share.Get()))) }

func splitPercent(t *tab) int { return roundPercent(t.split) }

func crossPercent(t *tab) int { return roundPercent(t.cross) }

// coreSplitDelay is how long a split stays as it is before it is written.
var coreSplitDelay = 500 * time.Millisecond

// writeCoreSplit writes the shares of a tab of s once they were left alone for
// coreSplitDelay, so a drag is one write.
func (a *app) writeCoreSplit(s *session, t *tab) {
	shares := func() [2]int { return [2]int{splitPercent(t), crossPercent(t)} }
	// Called every frame while a share differs, so only a change restarts the
	// wait; otherwise a window that keeps redrawing would never write.
	if t.splitTimer != nil {
		if now := shares(); now != t.splitWait {
			t.splitWait = now
			t.splitTimer.Reset(coreSplitDelay)
		}
		return
	}
	t.splitWait = shares()
	t.splitTimer = time.AfterFunc(coreSplitDelay, func() {
		a.update(func() {
			t.splitTimer = nil
			now := shares()
			if now == [2]int{t.docSplit, t.docCross} || len(t.panes) < 2 || !slices.Contains(s.tabs, t) {
				return
			}
			first := t.panes[0].muxID
			a.muxAsync("resize split", s, func(ctx context.Context, mp *muxPlace) error {
				return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) { l.setSplit(first, now[0], now[1]) })
			}, func(err error) {
				if err != nil {
					// Not written again until it is dragged again.
					t.docSplit, t.docCross = now[0], now[1]
					a.report(err)
				}
			})
		})
	})
}

// newMuxPane makes the pane that attaches to it and starts its terminal.
func (a *app) newMuxPane(s *session, it muxItem) *pane {
	pn := a.newPane(s, it.dir)
	pn.muxID = it.id
	a.start(pn)
	return pn
}

// newMuxTab starts a session, or terminal, in dir and shows its tab. A
// herdr-core terminal joins workspace, or starts and shows a new one when it
// is "".
func (a *app) newMuxTab(s *session, dir, workspace string) {
	if !s.started {
		return
	}
	s.workspaceAsked = true
	s.muxCreating++
	var it muxItem
	a.muxAsync("new multiplexer tab", s, func(ctx context.Context, mp *muxPlace) error {
		home, err := mp.host.home(ctx)
		if err != nil {
			return err
		}
		it.dir = resolveHerdrFolder(dir, home)
		it.id, err = createMux(ctx, mp.host, s.kind, it.dir)
		it.title = it.id
		if err != nil || s.kind != kindHerdrCore {
			return err
		}
		return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) { l.addTab(cmp.Or(workspace, it.id), it.id) })
	}, func(err error) {
		s.muxCreating--
		a.pollMuxNow(s)
		if err != nil {
			a.report(err)
			return
		}
		if !slices.Contains(a.sessions, s) {
			return
		}
		if s.kind == kindHerdrCore && workspace == "" {
			for _, t := range s.tabs {
				for _, p := range t.panes {
					p.close()
				}
			}
			s.tabs, s.active = nil, 0
			s.workspace, s.pendingWorkspace = it.id, it.id
			// The list holding it may have come already, with none to follow.
			a.syncMuxSession(s)
		}
		i := slices.IndexFunc(s.tabs, func(t *tab) bool { return t.panes[0].muxID == it.id })
		if i < 0 && s.kind == kindHerdrCore && workspace != "" {
			// A list built before the layout was written can still come and
			// would take a tab added here away again.
			s.pendingPane = it.id
			return
		}
		if i < 0 {
			s.tabs = append(s.tabs, a.newMuxTabFor(s, it))
			i = len(s.tabs) - 1
		}
		a.selectTab(s, i)
	})
}

// splitMuxTab starts a herdr-core terminal in the folder of a tab's and shows
// it beside it.
func (a *app) splitMuxTab(s *session, t *tab) {
	first := t.panes[0]
	it := muxItem{dir: first.dir}
	workspace, vertical := s.workspace, t.vertical
	a.muxAsync("split multiplexer tab", s, func(ctx context.Context, mp *muxPlace) error {
		var err error
		it.id, err = createMux(ctx, mp.host, s.kind, it.dir)
		if err != nil {
			return err
		}
		return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) { l.addSplit(workspace, first.muxID, it.id, vertical) })
	}, func(err error) { a.focusSplit(s, t, it.id, err) })
}

// gridMuxTab starts the herdr-core terminals that fill a split tab out to a
// grid and shows them in it.
func (a *app) gridMuxTab(s *session, t *tab) {
	neighbours := t.gridNeighbours()
	dirs := make([]string, 0, len(neighbours))
	for _, p := range neighbours {
		dirs = append(dirs, p.dir)
	}
	workspace, first := s.workspace, t.panes[0].muxID
	var ids []string
	a.muxAsync("split multiplexer tab into a grid", s, func(ctx context.Context, mp *muxPlace) error {
		for _, dir := range dirs {
			id, err := createMux(ctx, mp.host, s.kind, dir)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) {
			for _, id := range ids {
				l.joinSplit(workspace, first, id)
			}
		})
	}, func(err error) {
		var id string
		if len(ids) > 0 {
			id = ids[0]
		}
		a.focusSplit(s, t, id, err)
	})
}

// mergeMuxTabs moves the terminal of p's herdr-core tab beside that of t.
func (a *app) mergeMuxTabs(s *session, t *tab, p *pane) {
	workspace, first, second := s.workspace, t.panes[0].muxID, p.muxID
	a.muxAsync("merge multiplexer tabs", s, func(ctx context.Context, mp *muxPlace) error {
		return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) { l.addSplit(workspace, first, second, false) })
	}, func(err error) { a.focusSplit(s, t, second, err) })
}

// focusSplit focuses the terminal id that was put beside that of t.
func (a *app) focusSplit(s *session, t *tab, id string, err error) {
	a.pollMuxNow(s)
	if err != nil {
		a.report(err)
		return
	}
	if !slices.Contains(a.sessions, s) || !slices.Contains(s.tabs, t) {
		return
	}
	// The layout may have placed its pane already; else it is focused
	// once it does, as a list built before can still take it away.
	if i := slices.IndexFunc(t.panes, func(p *pane) bool { return p.muxID == id }); i >= 0 {
		t.focus = i
	} else {
		s.pendingPane = id
	}
}

// renameCoreWorkspace names a herdr-core workspace; "" names it automatically
// again.
func (a *app) renameCoreWorkspace(s *session, id, name string) {
	a.muxAsync("rename workspace", s, func(ctx context.Context, mp *muxPlace) error {
		return writeCoreLayout(ctx, mp.host, &mp.doc, func(l *coreLayout) {
			w := l.workspace(id)
			if w == nil {
				slog.Debug("rename skipped: the layout has no such workspace", "workspace", id, "name", name)
				return
			}
			w.Name = name
		})
	}, func(err error) {
		slog.Debug("rename of a herdr-core workspace finished", "workspace", id, "name", name, "error", err)
		a.report(err)
		a.pollMuxNow(s)
	})
}

// askCloseCoreWorkspace asks to end the terminals of herdr-core workspace id.
func (a *app) askCloseCoreWorkspace(s *session, id string) {
	mp := a.mux[muxKey(s)]
	if mp == nil {
		return
	}
	i := slices.IndexFunc(mp.workspaces, func(w muxWorkspace) bool { return w.id == id })
	if i < 0 {
		return
	}
	w := mp.workspaces[i]
	a.question, a.questionOpen = herdrQuestion{
		title: locales.CloseWorkspaceTitle(w.shown()), message: locales.CloseWorkspaceMessage(),
		apply: func(string) {
			var panes []*pane
			for _, it := range mp.items {
				if it.workspace == w.id {
					panes = append(panes, &pane{muxID: it.id})
				}
			}
			// Closing the last workspace must not start another.
			s.workspaceAsked = true
			a.endMux(s, panes...)
		},
	}, true
}

// endMux ends the sessions, or terminals, panes attach to.
func (a *app) endMux(s *session, panes ...*pane) {
	ids := make([]string, len(panes))
	for i, p := range panes {
		ids[i] = p.muxID
	}
	a.muxAsync("end multiplexer session", s, func(ctx context.Context, mp *muxPlace) error {
		errs := make([]error, 0, len(ids))
		for _, id := range ids {
			_, err := mp.host.run(ctx, muxKillArgs(s.kind, id)...)
			errs = append(errs, err)
		}
		if s.kind == kindHerdrCore {
			// Writing the layout takes the terminals gone out of it.
			errs = append(errs, writeCoreLayout(ctx, mp.host, &mp.doc, func(*coreLayout) {}))
		}
		return errors.Join(errs...)
	}, func(err error) {
		a.report(err)
		a.pollMuxNow(s)
	})
}

// muxTitle is the listed name of what a pane attaches to, else its id.
func (a *app) muxTitle(p *pane) string {
	if mp := a.mux[muxKey(p.session)]; mp != nil {
		if i := slices.IndexFunc(mp.items, func(it muxItem) bool { return it.id == p.muxID }); i >= 0 {
			return mp.items[i].title
		}
	}
	return p.muxID
}

// muxCommand is the program and arguments that attach a pane.
// The history shown is the scrollback the terminal keeps.
func (a *app) muxCommand(p *pane) []string {
	return append([]string{p.session.kind}, muxAttachArgs(p.session.kind, p.muxID, a.prefs.Get().Scrollback)...)
}

// muxDetectScript prints the path of herdr and of each multiplexer installed.
const muxDetectScript = `for p in herdr tmux zellij herdr-core; do command -v "$p"; done; true`

// detectMux finds, once, whether herdr and which multiplexers are installed at
// pl, for New session. A prod remote is only asked once a session there was confirmed.
func (a *app) detectMux(pl place) {
	key := pl.key()
	if a.muxFound[key] != nil || a.muxDetecting[key] {
		return
	}
	if r := pl.remote; r != nil && r.Label == labelProd && a.prefs.Get().ConfirmProd &&
		!slices.ContainsFunc(a.sessions, func(s *session) bool { return s.started && s.place.key() == key }) {
		return
	}
	if a.muxDetecting == nil {
		a.muxDetecting = map[string]bool{}
	}
	a.muxDetecting[key] = true
	var h herdrHost
	if pl.kind != placeLocal {
		h = a.newMuxHost(pl, "sh")
	}
	herdrPath := a.prefs.Get().HerdrPath
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("mux.detect", "mux")
		ctx, cancel := context.WithTimeout(context.Background(), herdrTimeout)
		defer cancel()
		found, err := findMux(ctx, h, herdrPath)
		a.update(func() {
			delete(a.muxDetecting, key)
			if err != nil {
				log.Printf("find multiplexers on %s: %v", pl.label(), err)
				return
			}
			a.keepFound(key, found)
		})
	}()
}

// keepFound records what was found installed at the place of key.
func (a *app) keepFound(key string, found []string) {
	if a.muxFound == nil {
		a.muxFound = map[string][]string{}
	}
	a.setHerdrMissing(key, !slices.Contains(found, kindHerdr))
	a.muxFound[key] = slices.DeleteFunc(found, func(k string) bool { return k == kindHerdr })
}

func (a *app) setHerdrMissing(key string, missing bool) {
	if a.herdrMissing == nil {
		a.herdrMissing = map[string]bool{}
	}
	a.herdrMissing[key] = missing
}

// findMux lists herdr and the multiplexers installed: on this computer when h
// is nil, where herdrPath is the herdr chosen in Settings, else where h runs sh.
func findMux(ctx context.Context, h herdrHost, herdrPath string) ([]string, error) {
	found := []string{}
	if h == nil {
		for _, k := range muxKinds {
			if _, err := findProgram(k); err == nil {
				found = append(found, k)
			}
		}
		if _, _, err := findHerdr(herdrPath); err == nil {
			found = append(found, kindHerdr)
		}
		return found, nil
	}
	defer h.release()
	out, err := h.run(ctx, "-c", muxDetectScript)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Fields(string(out)) {
		if k := path.Base(line); (isMux(k) || k == kindHerdr) && !slices.Contains(found, k) {
			found = append(found, k)
		}
	}
	return found, nil
}

// muxOptions are the New session cards of the multiplexers found at pl.
func (a *app) muxOptions(pl place) []kindOption {
	found := a.muxFound[pl.key()]
	options := make([]kindOption, 0, len(found))
	for _, k := range found {
		icon, caption := muxIcon(k), locales.MuxCaption(pl.label())
		if k == kindHerdrCore {
			caption = locales.HerdrCoreCaption(pl.label())
		}
		options = append(options, kindOption{kind: k, icon: icon, title: k, caption: caption, action: locales.OpenMux(k, pl.label())})
	}
	return options
}

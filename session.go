package main

import (
	"cmp"
	"context"
	"nominal/locales"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/ui"
)

// What a session runs besides a local shell, whose kind is its localShell.key().
const (
	kindSSH   = "ssh"
	kindHerdr = "herdr"
)

// tab is one tab of a session: a terminal, or up to four split.
type tab struct {
	id    int
	panes []*pane
	focus int
	// split is the first half's share of a split tab, and cross the share of
	// the first pane of a half that holds two, in percent.
	split *ui.Signal[float32]
	cross *ui.Signal[float32]
	// vertical puts the second half of a split tab under the first, and lead
	// is the number of panes in the first half (see grid.go).
	vertical bool
	lead     int
	// docSplit and docCross are the shares the layout document of a herdr-core
	// tab last had; splitTimer waits to write shares that differ, and
	// splitWait is what it has waited on since they last changed.
	docSplit, docCross int
	splitTimer         *time.Timer
	splitWait          [2]int
	// alerts counts bells and notifications while the tab was out of view. A
	// herdr or herdr-core session counts them by pane, in its attentionState.
	alerts int
}

func (t *tab) active() *pane { return t.panes[t.focus] }

// session is a sidebar entry: a shell, or a herdr project, at a place, with
// its tabs, which last for the run.
type session struct {
	id     int
	place  place
	kind   string
	folder string
	tabs   []*tab
	active int
	// started is whether the tabs' terminals were started: a restored session
	// starts them when it is first shown.
	started bool
	// restored marks a session of the last run, which declining the prod
	// confirmation leaves open.
	restored bool
	// confirmed is whether the user agreed to connect to a prod remote.
	confirmed bool
	// workspace is the herdr, or herdr-core, workspace the session shows; ""
	// for a herdr project's own. workspaceAsked is set once herdr, or a multiplexer, was
	// asked to open one for the folder.
	workspace      string
	workspaceAsked bool
	// typeAhead is typed into the next terminal the session opens, once it
	// starts.
	typeAhead string
	// muxCreating counts the multiplexer sessions, or terminals, being
	// started for it.
	muxCreating int
	// pendingWorkspace is a created workspace or worktree's, shown once herdr
	// or herdr-core lists it.
	pendingWorkspace string
	// pendingPane is a herdr-core terminal the app started in a tab or split
	// of the shown workspace, shown once the layout puts it there.
	pendingPane string
	// pendingProject is a project folder whose workspace is shown once herdr
	// lists its workspaces.
	pendingProject string
	// lastPane is the herdr pane shown before the current one.
	lastPane string
	// muted is whether the session's agents send no desktop notifications,
	// and mutedPanes the herdr or herdr-core panes whose agents don't, by
	// paneKey.
	muted      bool
	mutedPanes map[string]bool
	// setup is the sandbox a kindSetup session shows being set up.
	setup *sandboxSetup
}

// paneKey is the id the pane has in herdr or herdr-core, "" for any other.
func paneKey(p *pane) string { return cmp.Or(p.herdrPane, p.muxID) }

// paneByKey is the pane of s with the herdr or herdr-core id key, and its tab.
func (s *session) paneByKey(key string) (*pane, *tab) {
	for _, t := range s.tabs {
		if i := slices.IndexFunc(t.panes, func(p *pane) bool { return paneKey(p) == key }); i >= 0 {
			return t.panes[i], t
		}
	}
	return nil, nil
}

// tabMuted is whether the agents of the tab send no notifications.
func (s *session) tabMuted(t *tab) bool { return s.mutedPanes[paneKey(t.panes[0])] }

// toggleSessionMute mutes or unmutes the notifications of the session's agents.
func (a *app) toggleSessionMute(s *session) {
	s.muted = !s.muted
	a.saveSessions()
	a.changed()
}

// toggleTabMute mutes or unmutes the notifications of a tab's agents.
func (a *app) toggleTabMute(s *session, t *tab) {
	key := paneKey(t.panes[0])
	if s.mutedPanes == nil {
		s.mutedPanes = map[string]bool{}
	}
	if s.mutedPanes[key] {
		delete(s.mutedPanes, key)
	} else {
		s.mutedPanes[key] = true
	}
	a.saveSessions()
	a.changed()
}

// activeTab is the shown tab, or nil for a herdr session that has none yet.
func (s *session) activeTab() *tab {
	if len(s.tabs) == 0 {
		return nil
	}
	return s.tabs[s.active]
}

// status is the state of the shown tab's terminal.
func (s *session) status() paneStatus {
	if t := s.activeTab(); t != nil {
		return t.active().status
	}
	return statusConnecting
}

// dir is the folder the session is named after: the one the shell of its first
// tab is in now for a shell of this computer or of WSL, else the one it was
// opened in.
func (s *session) dir() string {
	if s.place.kind == placeRemote || mirrored(s.kind) || len(s.tabs) == 0 {
		return s.folder
	}
	p := s.tabs[0].panes[0]
	// Windows has no foreground process to tell the shell's own reports from
	// another program's, so localDir stays where the shell started.
	dir := p.startDir()
	if runtime.GOOS == "windows" {
		dir = p.dirNow()
	}
	if s.place.kind == placeLocal {
		dir = abbreviateHome(dir, localHome())
	}
	return dir
}

// title is the folder's name, or ~ for the home folder. A herdr or
// multiplexer session stands for all of it at its place, so it is named after
// it.
func (s *session) title() string {
	if s.kind == kindSetup {
		if s.setup.failed() {
			return locales.SetupFailed()
		}
		return locales.SettingUp()
	}
	if mirrored(s.kind) {
		return s.kind
	}
	folder := s.dir()
	name := strings.TrimRight(folder, `/\`)
	if name == "" {
		if folder == "" {
			return "~"
		}
		return folder
	}
	return name[strings.LastIndexAny(name, `/\`)+1:]
}

func (s *session) alerts() int {
	n := 0
	for _, t := range s.tabs {
		n += t.alerts
	}
	return n
}

// kindName is what the session runs, as the sidebar names it.
func (a *app) kindName(s *session) string {
	switch s.kind {
	case kindSSH:
		return locales.KindSSH()
	case kindHerdr, kindTmux, kindZellij, kindHerdrCore:
		return s.kind
	case kindSetup:
		return locales.SetupTab()
	}
	if sh := a.shellFor(s.kind); sh != nil {
		return sh.Name
	}
	return locales.KindShell()
}

// activePane is the pane the status bar, find and files act on.
func (a *app) activePane() *pane {
	if a.selected == nil {
		return nil
	}
	if t := a.selected.activeTab(); t != nil {
		return t.active()
	}
	return nil
}

// openSession opens and shows a session of kind in folder at pl. A place has
// one herdr session, and one of each multiplexer, whatever its folder, which
// is shown when it is open.
func (a *app) openSession(pl place, kind, folder string) *session {
	key := pl.key()
	if i := slices.IndexFunc(a.sessions, func(s *session) bool {
		return mirrored(kind) && s.kind == kind && s.place.key() == key
	}); i >= 0 {
		a.selectSession(a.sessions[i])
		return a.sessions[i]
	}
	s := a.addSession(pl, kind, folder)
	if !mirrored(kind) { // herdr's panes, and a multiplexer's sessions, are its tabs
		a.addTab(s, folder)
	}
	a.selectSession(s)
	a.saveSessions()
	a.changed()
	return s
}

func (a *app) addSession(pl place, kind, folder string) *session {
	a.nextID++
	s := &session{id: a.nextID, place: pl, kind: kind, folder: folder}
	a.sessions = append(a.sessions, s)
	return s
}

// addTab opens a tab in s that starts in dir, and shows it. Its terminal
// starts with the session's.
func (a *app) addTab(s *session, dir string) {
	a.nextID++
	t := &tab{id: a.nextID, panes: []*pane{a.newPane(s, dir)}, split: ui.NewSignal(float32(50)), cross: ui.NewSignal(float32(50))}
	s.tabs = append(s.tabs, t)
	s.active = len(s.tabs) - 1
	a.focusTerminal = true
	if s.started {
		a.start(t.panes[0])
	}
}

func (a *app) newPane(s *session, dir string) *pane {
	a.nextID++
	p := &pane{id: a.nextID, session: s, dir: dir, localDir: dir, typeAhead: s.typeAhead}
	s.typeAhead = ""
	return p
}

// runInNewTab opens a tab in the shown session and runs command in its shell.
func (a *app) runInNewTab(command string) {
	s := a.shownSession()
	if s == nil {
		return
	}
	s.typeAhead = command + "\r"
	if s.kind == kindHerdr {
		a.newHerdrTab(s, "")
		return
	}
	a.newTab(s)
}

// selectSession shows s, or nothing for nil.
func (a *app) selectSession(s *session) {
	a.settingsOpen = false
	if s != nil {
		a.command.remember(sessionItemID(s))
		a.focusTerminal = true
	}
	if s == a.selected {
		return
	}
	a.endFind()
	a.selected = s
	if s != nil {
		a.ensureStarted(s)
		a.filesFollow(a.activePane())
	}
	a.changed()
}

// ensureStarted starts the terminals of a session the first time it is shown,
// after the user confirms a session on a prod remote.
func (a *app) ensureStarted(s *session) {
	if s.started {
		return
	}
	if r := s.place.remote; r != nil && r.Label == labelProd && !s.confirmed && a.prefs.Get().ConfirmProd {
		a.prodAsk, a.prodOpen = s, true
		return
	}
	s.started = true
	switch {
	case s.kind == kindHerdr:
		a.watchHerdr(s.place)
	case isMux(s.kind):
		a.watchMux(s)
	}
	for _, t := range s.tabs {
		for _, p := range t.panes {
			a.start(p)
		}
	}
}

// closeSession closes the session's terminals and forgets it, showing a
// neighbour in its place.
func (a *app) closeSession(s *session) {
	i := slices.Index(a.sessions, s)
	if i < 0 {
		return
	}
	for _, t := range s.tabs {
		for _, p := range t.panes {
			p.close()
		}
	}
	if s.started && s.kind == kindHerdr {
		a.unwatchHerdr(s.place)
	}
	if s.started && isMux(s.kind) {
		a.unwatchMux(s)
	}
	a.sessions = slices.Delete(a.sessions, i, i+1)
	if s.setup != nil {
		a.setupClosed(s.setup)
	}
	if s == a.selected {
		a.endFind()
		a.selected = nil
		if len(a.sessions) > 0 {
			a.selectSession(a.sessions[min(i, len(a.sessions)-1)])
		}
	}
	a.saveSessions()
	a.changed()
}

// newTab opens a tab in s, in the folder the shown tab is in.
func (a *app) newTab(s *session) {
	if s.kind == kindSetup {
		a.openNewSession()
		return
	}
	if s.kind == kindHerdr {
		a.newHerdrTab(s, a.defaultAgent())
		return
	}
	dir := s.folder
	if t := s.activeTab(); t != nil && t.active().startDir() != "" {
		dir = t.active().startDir()
	}
	a.ensureStarted(s)
	if isMux(s.kind) {
		a.newMuxTab(s, dir, s.workspace)
		return
	}
	a.endFind()
	a.addTab(s, dir)
	a.filesFollow(a.activePane())
	a.saveSessions()
	a.changed()
}

func (a *app) selectTab(s *session, i int) {
	if i < 0 || i >= len(s.tabs) {
		return
	}
	if s.active != i {
		a.endFind()
		if s.kind == kindHerdr && s.active < len(s.tabs) {
			s.lastPane = s.tabs[s.active].panes[0].herdrPane
		}
	}
	s.active = i
	a.focusTerminal = true
	a.command.remember(tabItemID(s.tabs[i]))
	if s == a.selected {
		a.filesFollow(a.activePane())
	}
	a.changed()
}

// closeTab closes a tab and its terminals, and the session with its last tab.
func (a *app) closeTab(s *session, t *tab) {
	i := slices.Index(s.tabs, t)
	if i < 0 {
		return
	}
	// Closing a multiplexer's tab ends its session there, with whatever runs
	// in it, which the app can't see. Unsaved files are always asked about.
	if tabUnsaved(t) > 0 || a.prefs.Get().WarnBusy && (a.tabBusy(t) || isMux(s.kind)) {
		a.closeAsk.s, a.closeAsk.t, a.closeOpen = s, t, true
		a.changed()
		return
	}
	a.removeTab(s, t)
	a.changed()
}

// requestCloseSession closes a session the user asked to close, after asking
// when tabs of it are busy.
func (a *app) requestCloseSession(s *session) {
	if sessionUnsaved(s) > 0 || a.prefs.Get().WarnBusy && a.busyTabs(s) > 0 {
		a.closeAsk.s, a.closeAsk.t, a.closeOpen = s, nil, true
		a.changed()
		return
	}
	a.closeSession(s)
	a.changed()
}

// paneBusy is whether a command runs in a pane, or an agent works or waits for
// the user in it.
func (a *app) paneBusy(p *pane) bool {
	if p.herdrPane != "" {
		return atStake(a.paneAgent(p))
	}
	return a.paneRunning(p) || atStake(a.paneAgent(p))
}

func (a *app) tabBusy(t *tab) bool { return slices.ContainsFunc(t.panes, a.paneBusy) }

// busyTabs counts the tabs of s with a busy pane.
func (a *app) busyTabs(s *session) int {
	n := 0
	for _, t := range s.tabs {
		if a.tabBusy(t) {
			n++
		}
	}
	return n
}

// removeTab closes a tab without asking.
func (a *app) removeTab(s *session, t *tab) {
	i := slices.Index(s.tabs, t)
	if i < 0 {
		return
	}
	switch {
	case s.kind == kindHerdr:
		a.closeHerdrTab(s, t)
	case isMux(s.kind):
		a.endMux(s, t.panes...)
	case len(s.tabs) == 1:
		a.closeSession(s)
		return
	}
	if i == s.active {
		a.endFind()
	}
	for _, p := range t.panes {
		p.close()
	}
	s.tabs = slices.Delete(s.tabs, i, i+1)
	if s.active >= len(s.tabs) || i < s.active {
		s.active = max(0, s.active-1)
	}
	if s == a.selected {
		a.filesFollow(a.activePane())
	}
	a.saveSessions()
}

// closePane closes one pane of a split tab, after asking when it is busy, or
// else the whole tab.
func (a *app) closePane(s *session, t *tab, p *pane) {
	if len(t.panes) < 2 {
		a.closeTab(s, t)
		return
	}
	if a.prefs.Get().WarnBusy && a.paneBusy(p) {
		a.closeAsk.s, a.closeAsk.t, a.closeAsk.p, a.closeOpen = s, t, p, true
		a.changed()
		return
	}
	a.removePane(s, t, p)
}

// removePane closes one pane of a split tab without asking.
func (a *app) removePane(s *session, t *tab, p *pane) {
	i := slices.Index(t.panes, p)
	if i < 0 || len(t.panes) < 2 {
		return
	}
	if s.kind == kindHerdrCore {
		a.endMux(s, p)
	}
	p.close()
	t.lead = leaveGrid(t.lead, len(t.panes), i)
	t.panes, t.focus = slices.Delete(t.panes, i, i+1), 0
	a.focusTerminal = true
	if s == a.selected {
		a.filesFollow(a.activePane())
	}
	a.saveSessions()
}

// splitTab splits the shown tab, side by side or top and bottom.
func (a *app) splitTab(vertical bool) {
	if a.selected == nil {
		return
	}
	if t := a.selected.activeTab(); t != nil && len(t.panes) == 1 && t.panes[0].edit == nil {
		t.vertical = vertical
		a.toggleSplit()
	}
}

// toggleSplit opens a second terminal beside the shown tab's, in the same
// folder, or closes the focused pane of a split tab.
func (a *app) toggleSplit() {
	if a.selected == nil {
		return
	}
	s := a.selected
	if !s.started || !canSplit(s.kind) {
		return
	}
	t := s.activeTab()
	if t.panes[0].edit != nil {
		return
	}
	if len(t.panes) > 1 {
		a.closePane(s, t, t.panes[t.focus])
		return
	}
	if s.kind == kindHerdrCore {
		a.splitMuxTab(s, t)
		return
	}
	p := a.newPane(s, t.panes[0].startDir())
	t.panes, t.focus, t.lead = append(t.panes, p), 1, 0
	a.start(p)
	a.saveSessions()
	a.changed()
}

// mergeable reports whether a tab of s can join another as a pane, or take one.
func mergeable(s *session, t *tab) bool {
	return s.started && canSplit(s.kind) && len(t.panes) == 1 && t.panes[0].edit == nil
}

// mergeTabs moves the terminal of from beside that of into, and shows into.
func (a *app) mergeTabs(s *session, into, from *tab) {
	if into == from || !slices.Contains(s.tabs, from) || !mergeable(s, into) || !mergeable(s, from) {
		return
	}
	a.endFind()
	a.selectTab(s, slices.Index(s.tabs, into))
	p := from.panes[0]
	if s.kind == kindHerdrCore {
		a.mergeMuxTabs(s, into, p)
		return
	}
	into.panes, into.focus, into.vertical, into.lead = append(into.panes, p), 1, false, 0
	into.split.Set(50)
	into.alerts += from.alerts
	s.tabs = slices.DeleteFunc(s.tabs, func(t *tab) bool { return t == from })
	s.active = slices.Index(s.tabs, into)
	a.filesFollow(p)
	a.saveSessions()
}

// reconnect starts a failed or ended pane again in place.
func (a *app) reconnect(p *pane) {
	if p.recon != nil {
		// The last frame stays until the new terminal replaces it.
		p.recon.stop()
	} else if p.term != nil {
		_ = p.term.Close()
		p.term = nil
	}
	p.client, p.files, p.sftp = nil, nil, nil
	a.start(p)
}

// paneOnScreen is whether p is in the shown tab of the shown session.
func (a *app) paneOnScreen(p *pane) bool {
	s := p.session
	t := s.activeTab()
	return s == a.selected && t != nil && slices.Contains(t.panes, p)
}

// alert counts a bell or notification of p, when its tab is not in view, for
// the badge of its workspace, or of its session when it has none.
func (a *app) alert(p *pane) {
	if a.paneOnScreen(p) {
		return
	}
	if st := a.attentionOf(p.session); st != nil {
		st.alert(paneKey(p))
		return
	}
	for _, t := range p.session.tabs {
		if slices.Contains(t.panes, p) {
			t.alerts++
		}
	}
}

// shownHold is how long a tab must stay in view in a focused window for what
// it alerted to count as seen.
const shownHold = time.Second

// shownTab is the tab in view in a focused window, and the timer that marks it
// seen.
type shownTab struct {
	tab   *tab
	timer *time.Timer
}

// watchShown starts the clock of a tab that came into view in a focused
// window, and drops it when the tab or the focus leaves before readHold.
func (a *app) watchShown() {
	var t *tab
	s := a.selected
	if s != nil && !a.settingsOpen && a.windowFocused() {
		t = s.activeTab()
	}
	if t == a.shown.tab {
		return
	}
	if a.shown.timer != nil {
		a.shown.timer.Stop()
	}
	a.shown = shownTab{tab: t}
	if t == nil || t.alerts == 0 && !slices.ContainsFunc(t.panes, func(p *pane) bool {
		st := a.attentionOf(s)
		return st != nil && (st.unread[paneKey(p)] || st.alerts[paneKey(p)] > 0)
	}) {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(a.readHold, func() {
		a.update(func() {
			if a.shown.timer != timer {
				return
			}
			t.alerts = 0
			if st := a.attentionOf(s); st != nil {
				for _, p := range t.panes {
					delete(st.unread, paneKey(p))
					delete(st.alerts, paneKey(p))
				}
			}
		})
	})
	a.shown.timer = timer
}

// terminalNotify handles a desktop notification a program asked for (OSC 9 or
// 777): it badges the tab, and posts it when the user is not looking at the
// pane.
func (a *app) terminalNotify(p *pane, title, body string) {
	a.alert(p)
	if a.notify == nil || p.closed || a.paneOnScreen(p) && a.windowFocused() {
		return
	}
	if title == "" {
		title = a.paneTitle(p)
	}
	a.notify(title, body, func() { a.showPane(p) })
}

// activationClick is how long a press in a terminal counts as the click that
// activates the window, when the window gains the keyboard after it.
const activationClick = 300 * time.Millisecond

// terminalPressed notes a press in a terminal.
func (a *app) terminalPressed() { a.terminalPress = time.Now() }

// windowGainedFocus puts the keyboard in the terminal when the click that
// activated the window landed in one; elsewhere it leaves the focus alone.
func (a *app) windowGainedFocus() {
	if time.Since(a.terminalPress) < activationClick {
		a.focusTerminal = true
		a.changed()
	}
}

// windowFocused is whether the window has the keyboard focus; without a
// window, as in tests, it is taken to have it.
func (a *app) windowFocused() bool {
	if a.focused != nil {
		return a.focused()
	}
	return a.win == nil || a.win.IsFocused()
}

// showPane shows the session and tab of p, with p focused.
func (a *app) showPane(p *pane) {
	if p.closed {
		return
	}
	s := p.session
	for i, t := range s.tabs {
		if j := slices.Index(t.panes, p); j >= 0 {
			a.selectSession(s)
			a.selectTab(s, i)
			t.focus = j
		}
	}
}

// placeStatus is a place's state in the sidebar and the New session dialog:
// that of its started panes, else failed after a connection failure, else
// offline.
func (a *app) placeStatus(pl place) paneStatus {
	switch a.sandboxHealthOf(pl) {
	case sandboxStarting:
		return statusConnecting
	case sandboxStopped, sandboxRemoved:
		return statusFailed
	case sandboxOK:
	}
	status := paneStatus(-1)
	for _, s := range a.sessions {
		if !s.started || s.place.key() != pl.key() {
			continue
		}
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.status == statusConnected || p.status == statusConnecting && status != statusConnected {
					status = p.status
				}
			}
		}
	}
	setup := a.setupAt(pl)
	switch {
	case status == statusConnected || status == statusConnecting:
		return status
	case setup != nil && setup.failed():
		return statusFailed
	case setup != nil && setup.cancel != nil:
		return statusConnecting
	case pl.kind == placeRemote && a.remoteErr[pl.remote.ID] != "":
		return statusFailed
	}
	return statusClosed
}

// savedSessions is what the next run restores. A remote that was removed
// takes its sessions with it.
func (a *app) savedSessions() []savedSession {
	var saved []savedSession
	for _, s := range a.sessions {
		if s.kind == kindSetup {
			continue
		}
		ss := savedSession{Place: s.place.key(), Kind: s.kind, Folder: s.folder}
		if r := s.place.remote; r != nil {
			if !slices.ContainsFunc(a.remotes, func(o remote) bool { return o.ID == r.ID }) {
				continue
			}
			ss.RemoteID = r.ID
		}
		ss.Muted = s.muted
		for key := range s.mutedPanes {
			ss.MutedPanes = append(ss.MutedPanes, key)
		}
		slices.Sort(ss.MutedPanes)
		if !mirrored(s.kind) {
			for _, t := range s.tabs {
				if t.panes[0].edit != nil {
					continue
				}
				var st savedTab
				for _, p := range t.panes {
					st.Dirs = append(st.Dirs, p.startDir())
				}
				if len(t.panes) > 1 {
					st.Vertical, st.Split = t.vertical, splitPercent(t)
				}
				if len(t.panes) > 2 {
					st.Lead, st.Cross = firstHalf(t.lead, len(t.panes)), crossPercent(t)
				}
				ss.Tabs = append(ss.Tabs, st)
			}
		}
		saved = append(saved, ss)
	}
	return saved
}

// saveSessions stores the sessions and their tabs in the background.
func (a *app) saveSessions() {
	saved := a.savedSessions()
	seq := a.nextSave()
	a.background("", func(ctx context.Context) error { return a.writeSessions(ctx, seq, saved) }, a.report)
}

// saveSessionsNow stores the sessions and waits, for when the window closes.
func (a *app) saveSessionsNow(ctx context.Context) error {
	return a.writeSessions(ctx, a.nextSave(), a.savedSessions())
}

func (a *app) nextSave() int {
	a.saveSeq++
	return a.saveSeq
}

// writeSessions stores the saved sessions unless a later save already did:
// saves run on their own goroutines and may finish out of order.
func (a *app) writeSessions(ctx context.Context, seq int, saved []savedSession) error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	if seq < a.saveWritten {
		return nil
	}
	a.saveWritten = seq
	return a.store.replaceSessions(ctx, saved)
}

// restoreSessions opens the saved sessions and shows the first. Their
// terminals start as each is shown.
func (a *app) restoreSessions(saved []savedSession) {
	for _, ss := range saved {
		pl, ok := placeFromKey(ss.Place, a.remotes)
		if !ok {
			continue
		}
		s := a.addSession(pl, ss.Kind, ss.Folder)
		s.restored = true
		s.muted = ss.Muted
		if len(ss.MutedPanes) > 0 {
			s.mutedPanes = map[string]bool{}
			for _, key := range ss.MutedPanes {
				s.mutedPanes[key] = true
			}
		}
		for _, st := range ss.Tabs {
			a.addTab(s, st.Dirs[0])
			if len(st.Dirs) > 1 {
				t := s.tabs[len(s.tabs)-1]
				for _, dir := range st.Dirs[1:] {
					t.panes = append(t.panes, a.newPane(s, dir))
				}
				t.vertical, t.lead = st.Vertical, st.Lead
				t.split.Set(float32(st.Split))
				if st.Cross > 0 {
					t.cross.Set(float32(st.Cross))
				}
			}
		}
		if len(s.tabs) == 0 && !mirrored(ss.Kind) {
			a.addTab(s, ss.Folder)
		}
		s.active = 0
	}
	if len(a.sessions) > 0 {
		a.selectSession(a.sessions[0])
	}
}

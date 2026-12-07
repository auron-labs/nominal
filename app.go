package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/framework/state"
	"github.com/auron-labs/mygo/plugins/terminal"

	"github.com/auron-labs/mygo"
)

// storeTimeout bounds a single database or credential-store operation.
const storeTimeout = 10 * time.Second

// app is the window's state. Everything here is read and written on the main
// thread; goroutines report through update.
type app struct {
	win   *mygo.Window
	store *store
	prefs *state.Cell[preferences]
	// update runs fn on the main thread and redraws. Tests replace it.
	update func(fn func())

	// sessions are the sidebar's entries in the order they were opened;
	// selected is the one shown, or nil.
	sessions []*session
	selected *session
	// focusTerminal asks the shown terminal to take the keyboard focus, which
	// it keeps asking for until it has it: a dialog closing over it takes the
	// focus first.
	focusTerminal bool
	// filter is the sidebar's segment: filterAll, filterHerdr, filterSSH or
	// filterLocal.
	filter        int
	sidebarHidden bool
	// settingsOpen shows the settings in place of the terminal.
	settingsOpen bool
	settingsPage settingsPage
	// fonts are the installed font families, loaded when settings first open.
	fonts        fontNames
	fontsLoading bool
	// themeNames are the Ghostty themes' names, loaded when settings first open.
	themeNames        []string
	themeNamesLoading bool
	// themes are the Ghostty themes in use by name; one that is nil failed to
	// load, or is still loading.
	themes map[string]*terminal.Theme
	// themePreview is the theme the open picker's highlight is on.
	themePreview themePreview
	// appliedLight and appliedDark are the colours the running terminals were
	// last given.
	appliedLight, appliedDark *terminal.Theme
	// themeQueryDark and themeQueryLight are the pickers' filters.
	themeQueryDark, themeQueryLight string
	// preview is the Appearance page's sample terminal, open while it shows.
	preview *preview
	// appliedFont and appliedCopy are what the running terminals were last given.
	appliedFont terminal.Font
	appliedCopy terminal.CopyOnSelect
	// shownTitle is the window title last set.
	shownTitle string
	newSession newSessionDialog
	// shift finds the double tap of Shift that opens the command palette.
	shift       shiftTap
	paletteOpen bool
	command     commandState
	// recording is the action whose key the Keyboard page waits for, and
	// recordError why the last key pressed was refused.
	recording      action
	recordError    string
	shortcutFilter string
	// keysOpen shows every keybinding, filtered by keysFilter.
	keysOpen   bool
	keysFilter string
	// prodAsk is the session waiting for the user to confirm connecting to its
	// prod remote while prodOpen shows the question.
	prodAsk  *session
	prodOpen bool

	shells       []localShell
	shellsLoaded bool
	// editors are the known editors found here; launchFile opens a file with
	// the command that expands to, and tests replace it.
	editors    []editor
	launchFile func(argv []string, path string) error
	// scanning is set while the shells are searched for again.
	scanning bool
	// hiddenShells are the keys of shells left out of the new session menu.
	hiddenShells map[string]bool
	remotes      []remote
	// projects are the project folders listed at each place with a projects
	// folder (by place key), and projectsLoading the places being listed.
	projects        map[string][]string
	projectsLoading map[string]bool
	// remoteErr is the last connection failure of each remote, for the sidebar.
	remoteErr map[int64]string
	// failure is an error of the last action, shown as a toast.
	failure string

	addRemote  addRemoteForm
	addOpen    bool
	removing   remote
	removeOpen bool

	finding bool
	query   string
	match   int
	// searched is the query the active terminal searches for.
	searched string
	matches  int

	filesOpen bool
	files     filesPanel

	// notify shows a desktop notification whose click calls click on the main
	// thread; nil shows none. The window sets it.
	notify func(title, body string, click func())
	// unseen counts the notifications posted since the window last had the
	// focus, for the macOS Dock badge.
	unseen int
	// closeAsk is the pane, tab or session waiting for the user to confirm
	// closing it while something runs in it, and closeOpen shows the question.
	closeAsk struct {
		s *session
		t *tab  // nil asks about the whole session
		p *pane // set asks about this pane of t alone
	}
	closeOpen    bool
	worktree     worktreeForm
	worktreeOpen bool

	// pitchfork is the pitchfork project of the shown pane's folder, and
	// pitchforkOpen shows its panel.
	pitchfork     folderWatch[pitchforkProject]
	pitchforkOpen bool
	pitchforkUI   pitchforkPanel
	// git is the git changes of the shown pane's folder, and gitOpen shows
	// them beside the terminal.
	git     folderWatch[gitChanges]
	gitOpen bool
	gitUI   gitPanel
	// agentOrder is how the sidebar orders its agents: agentsGrouped or
	// agentsByPlace.
	agentOrder int
	// portsOpen shows the ports panel.
	portsOpen bool
	ports     portsPanel
	// loads is the sampled load and ports of each place (by place key) that
	// syncLoads samples, and loadEvery how often it is read.
	loads     map[string]*placeLoad
	loadEvery time.Duration
	// forwards are the local ports that reach a remote's listening ports, and
	// openURL opens their pages. Tests replace openURL.
	forwards map[forwardKey]*forward
	openURL  func(link string) error
	// herdr is the state of each place (by place key) with open herdr sessions.
	herdr map[string]*herdrPlace
	// herdrConfig is the file herdr's keybindings are read from, and
	// herdrKeymap what was read.
	herdrConfig string
	herdrKeymap atomic.Pointer[herdrKeymap]
	// question is a herdr command waiting for the user while questionOpen
	// shows it.
	question     herdrQuestion
	questionOpen bool
	// herdrSetup is Settings → herdr; herdrHosts, when set, makes the hosts it
	// runs herdr on, which tests replace.
	herdrSetup herdrSetup
	herdrHosts func(place) herdrHost

	// mux is the state of each multiplexer (by muxKey) with open sessions;
	// programHosts, when set, makes the hosts it runs on, which tests replace.
	mux          map[string]*muxPlace
	programHosts func(pl place, program string) herdrHost
	// tools, when set, is how programs such as git run at a place in place of
	// toolsAt's; tests replace it.
	tools func(pl place) (toolRunner, bool)
	// muxFound are the multiplexers installed at each place (by place key),
	// once looked for, and muxDetecting the places being looked at.
	muxFound     map[string][]string
	muxDetecting map[string]bool
	// herdrMissing are the places herdr was looked for and not found.
	herdrMissing map[string]bool

	// about is Settings → About; updater is where updates come from.
	about   aboutState
	updater updateChecker

	// focused, when set, says whether the window has the focus; tests set it.
	focused func() bool
	// notifyHold is how long a notification waits for the agent to settle.
	notifyHold time.Duration
	// commandNotice is how long a command must run for its end to be told of.
	commandNotice time.Duration
	// readHold is how long a tab stays in view before its alerts clear; shown
	// is the tab being timed.
	readHold time.Duration
	shown    shownTab
	// retryBase is the first wait before a lost SSH connection is tried again.
	retryBase time.Duration

	nextID int
	// saveSeq numbers the session saves; saveWritten is the latest stored,
	// under saveMu.
	saveSeq     int
	saveMu      sync.Mutex
	saveWritten int
}

func newApp(st *store, prefs *state.Cell[preferences]) *app {
	return &app{store: st, prefs: prefs, updater: mygo.Updater, remoteErr: map[int64]string{}, themes: map[string]*terminal.Theme{}, loads: map[string]*placeLoad{}, forwards: map[forwardKey]*forward{}, openURL: openURL, loadEvery: loadInterval, notifyHold: notifyHold, commandNotice: commandNotice, readHold: shownHold, retryBase: retryBase, herdrConfig: herdrConfigFile(), launchFile: launchFile}
}

// load reads the saved remotes, hidden shells and sessions and finds the local
// shells, then starts the session the launch preference asks for.
func (a *app) load() {
	go func() {
		found := make(chan []localShell, 1)
		go func() { found <- detectShells() }()
		go func() {
			editors := detectEditors()
			a.update(func() { a.editors = editors })
		}()
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		remotes, remotesErr := a.store.remotes(ctx)
		hidden, hiddenErr := a.store.hiddenShells(ctx)
		saved, savedErr := a.store.sessions(ctx)
		custom, customErr := a.store.customShells(ctx)
		shells := withCustomShells(<-found, custom)
		a.update(func() {
			a.remotes, a.hiddenShells, a.shells, a.shellsLoaded = remotes, hidden, shells, true
			a.report(remotesErr)
			a.report(hiddenErr)
			a.report(savedErr)
			a.report(customErr)
			switch a.prefs.Get().Launch {
			case launchRestore:
				a.restoreSessions(saved)
			case launchNew:
				a.openNewSession()
			}
		})
	}()
}

// report logs an action's error and shows it to the user.
func (a *app) report(err error) {
	if err == nil {
		return
	}
	log.Print(err)
	errorreport.Capture(err, "app", "ui")
	a.failure = err.Error()
}

// background runs work off the main thread and done with its error on it.
func (a *app) background(work func(ctx context.Context) error, done func(err error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		err := work(ctx)
		a.update(func() { done(err) })
	}()
}

// Find goes through the active terminal's search.

func (a *app) startFind() {
	if p := a.activePane(); p != nil && p.term != nil {
		a.finding = true
	}
}

func (a *app) endFind() {
	if p := a.activePane(); p != nil && p.term != nil && a.searched != "" {
		p.term.EndSearch()
	}
	a.finding, a.searched, a.matches, a.match = false, "", 0, 0
}

// searchStatus follows the active terminal's search, from its main-thread
// callback.
func (a *app) searchStatus(p *pane, st terminal.SearchStatus) {
	if p != a.activePane() || !a.finding {
		return
	}
	a.matches = st.Total
	if st.Selected > 0 {
		a.match = st.Selected - 1
	}
	a.win.Invalidate()
}

// applyFind sends the find bar's query and moves to the terminal.
func (a *app) applyFind(previous int) {
	p := a.activePane()
	if p == nil || p.term == nil {
		return
	}
	if !a.finding {
		if a.searched != "" {
			a.endFind()
		}
		return
	}
	if a.query != a.searched {
		a.searched = a.query
		p.term.Search(a.query)
		return
	}
	if a.matches == 0 || a.match == previous {
		return
	}
	// The terminal numbers matches from the newest; the bar's next is older.
	if a.match == (previous+1)%a.matches {
		p.term.SearchNext()
	} else {
		p.term.SearchPrevious()
	}
}

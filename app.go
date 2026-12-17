package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"nominal/sandbox"
	"sync"
	"sync/atomic"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/framework/state"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/ui"
	codeedit "github.com/auron-labs/mygo/ui/editor"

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
	// dispatch runs fn on the main thread. Tests replace it with a queue
	// that the next frame drains.
	dispatch func(fn func())
	// update runs fn on the main thread and wakes the view. Tests replace
	// dispatch, not this.
	update func(fn func())
	// rev wakes the view's bindings when the state they read changed. The
	// view makes it; changed before then does nothing.
	rev *ui.Signal[int]
	// holdInteraction has the click or key being handled wait, in uireport's
	// timing, until release is called.
	holdInteraction func() (release func())
	// scrolls keeps the scroll position of each scroll view by key, so it
	// survives the view remaking it.
	scrolls map[string]*ui.ScrollState

	// sessions are the sidebar's entries in the order they were opened;
	// selected is the one shown, or nil.
	sessions []*session
	selected *session
	// focusTerminal asks the shown terminal to take the keyboard focus, which
	// it keeps asking for until it has it: a dialog closing over it takes the
	// focus first.
	focusTerminal bool
	// terminalPress is when a press last landed in a terminal: the click that
	// activates the window lands before the window has the keyboard.
	terminalPress time.Time
	// filter is the sidebar's segment: filterAll, filterHerdr, filterSSH or
	// filterLocal.
	filter        int
	sidebarHidden bool
	// settingsOpen shows the settings in place of the terminal.
	settingsOpen bool
	settingsPage settingsPage
	// folderPicks counts the folder pickers opened from the settings.
	folderPicks int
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
	themeQueryDark, themeQueryLight *ui.Signal[string]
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
	// importOpen shows the sheet of hosts found in SSH config and tailmux;
	// importing is set while they are looked for.
	importOpen     bool
	importing      bool
	importSSH      []importHost
	importTailnets []tailnetHosts

	finding *ui.Signal[bool]
	query   *ui.Signal[string]
	match   *ui.Signal[int]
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
	closeOpen bool
	// pasteAsk is the image waiting for the user to choose how a remote pane
	// gets it, and pasteOpen shows the question.
	pasteAsk struct {
		p     *pane
		term  *terminal.Terminal
		image []byte
	}
	pasteOpen bool
	// editAsk is the editor file whose unsaved changes closing it would
	// discard, while editAskOpen asks.
	editAsk     editorAsk
	editAskOpen bool
	// conflict is a save that found its file changed on disk, which
	// conflictOpen asks about and compareOpen compares.
	conflict     editorConflict
	conflictOpen bool
	compareOpen  bool
	// sudo is a save that needs root, which sudoOpen asks the password for.
	sudo     sudoSave
	sudoOpen bool
	// newFile is the name of a file to make in an editor's folder, which
	// newFileOpen asks.
	newFile     newFileForm
	newFileOpen bool
	// quitOpen asks before the window closes with unsaved files; quitting is
	// set once the user agreed.
	quitOpen, quitting bool
	// launchEdits are what `nominal edit` asked for when it started the app,
	// opened once the sessions are restored.
	launchEdits  []editRequest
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
	zellij   zellijFollow
	// retryBase is the first wait before a lost SSH connection is tried again.
	retryBase time.Duration

	// sbx is the cloud sandboxes and their providers; sandboxClients, when set,
	// makes the providers' clients, which tests replace.
	sbx            sandboxState
	sandboxClients func(provider, key string) sandbox.Client
	// sandboxPoll and sandboxRecheck are the waits between two looks at a
	// machine that is coming up, and at one that can't be reached.
	sandboxPoll, sandboxRecheck time.Duration
	// dataDir holds the key that signs in to sandboxes, which keyMu guards
	// while it is made.
	dataDir string
	keyMu   sync.Mutex

	nextID int
	// names are the names last logged, by object (see name_log.go).
	names map[string][]slog.Attr
	// saveSeq numbers the session saves; saveWritten is the latest stored,
	// under saveMu.
	saveSeq     int
	saveMu      sync.Mutex
	saveWritten int
}

func newApp(st *store, prefs *state.Cell[preferences]) *app {
	a := &app{store: st, prefs: prefs, updater: mygo.Updater, remoteErr: map[int64]string{}, themes: map[string]*terminal.Theme{}, loads: map[string]*placeLoad{}, forwards: map[forwardKey]*forward{}, openURL: openURL, loadEvery: loadInterval, notifyHold: notifyHold, commandNotice: commandNotice, readHold: shownHold, retryBase: retryBase, sandboxPoll: sandboxPoll, sandboxRecheck: sandboxRecheck, herdrConfig: herdrConfigFile(), launchFile: launchFile, scrolls: map[string]*ui.ScrollState{}, finding: ui.NewSignal(false), query: ui.NewSignal(""), match: ui.NewSignal(0), themeQueryDark: ui.NewSignal(""), themeQueryLight: ui.NewSignal("")}
	a.update = func(fn func()) { a.dispatch(func() { fn(); a.changed() }) }
	a.holdInteraction = func() func() { return func() {} }
	return a
}

// changed tells the view that state it shows changed on the main thread.
func (a *app) changed() {
	if a.rev != nil {
		a.rev.Update(func(n int) int { return n + 1 })
	}
}

// live makes fn a binding: it reads fn again whenever the app changes.
func live[T any](a *app, fn func() T) func() T {
	return func() T {
		a.rev.Get()
		return fn()
	}
}

// when shows then while cond holds, and otherwise beside it, following the
// app's changes.
func (a *app) when(cond func() bool, then func(), otherwise ...func()) {
	ui.Show(live(a, cond), then, otherwise...)
}

// everyChange runs fn now, and again whenever the app changes: for upkeep
// that ran with each frame before 1.0.
func (a *app) everyChange(fn func()) {
	fn()
	ui.Watch(func() int { return a.rev.Get() }, func(int, int) { fn() })
}

// dynamic remakes fn's elements whenever the app changes: for a part of the
// view that is plain ifs and loops over the app's state.
func (a *app) dynamic(fn func()) {
	ui.Dynamic(func() {
		a.rev.Get()
		fn()
	})
}

// keyed remakes fn's elements only when key changes, following the app's
// changes to know: for a part of the view that stays while the key holds.
func keyed[K comparable](a *app, key func() K, fn func(K)) {
	ui.DynamicOn(func() K {
		a.rev.Get()
		return key()
	}, fn)
}

// scrollFor returns the scroll state kept for key, making it first if it is
// new: a scroll view bound to it keeps its place as the view remakes it.
func (a *app) scrollFor(key string) *ui.ScrollState {
	st := a.scrolls[key]
	if st == nil {
		st = ui.NewScrollState()
		a.scrolls[key] = st
	}
	return st
}

// modalOpen reports whether a sheet or dialog holds the focus over the window.
func (a *app) modalOpen() bool {
	return a.settingsOpen || a.paletteOpen || a.keysOpen || a.prodOpen || a.addOpen || a.removeOpen ||
		a.closeOpen || a.pasteOpen || a.worktreeOpen || a.pitchforkOpen || a.portsOpen || a.questionOpen ||
		a.newSession.open || a.about.licenseOpen || a.sbx.askOpen ||
		a.editAskOpen || a.conflictOpen || a.compareOpen || a.sudoOpen || a.newFileOpen || a.quitOpen
}

// act wraps a handler so the view follows what it changed.
func (a *app) act(fn func()) func() {
	return func() {
		fn()
		a.changed()
	}
}

// prefChoice mirrors a preference choice in a signal, saving it as it changes.
func (a *app) prefChoice[T comparable](value T, set func(*preferences, T)) *ui.Signal[T] {
	sig := ui.NewSignal(value)
	saved := value
	ui.Watch(sig.Get, func(v, _ T) {
		if v != saved {
			saved = v
			a.prefs.Update(func(p *preferences) { set(p, v) })
			a.changed()
		}
	})
	return sig
}

// prefBool is prefChoice for a switch.
func (a *app) prefBool(value bool, set func(*preferences, bool)) *ui.Signal[bool] {
	return a.prefChoice(value, set)
}

// quietPref mirrors a preference edited as it is typed: it saves it, but does
// not remake the view, which would take the focus from the field.
func (a *app) quietPref[T comparable](value T, set func(*preferences, T)) *ui.Signal[T] {
	sig := ui.NewSignal(value)
	saved := value
	ui.Watch(sig.Get, func(v, _ T) {
		if v != saved {
			saved = v
			a.prefs.Update(func(p *preferences) { set(p, v) })
		}
	})
	return sig
}

// load reads the saved remotes, hidden shells and sessions and finds the local
// shells, then starts the session the launch preference asks for.
func (a *app) load() {
	traced, finish := a.track(context.Background(), "startup load")
	go func() {
		found := make(chan []localShell, 1)
		go func() { found <- detectShells() }() //nolint:contextcheck // shell detection is not traced
		go func() {
			editors := detectEditors()
			a.update(func() { a.editors = editors })
		}()
		ctx, cancel := context.WithTimeout(traced, storeTimeout)
		defer cancel()
		remotes, remotesErr := a.store.remotes(ctx)
		hidden, hiddenErr := a.store.hiddenShells(ctx)
		saved, savedErr := a.store.sessions(ctx)
		custom, customErr := a.store.customShells(ctx)
		sandboxes, sandboxErr := a.store.sandboxes(ctx)
		providers, providersErr := a.store.sandboxSettings(ctx)
		shells := withCustomShells(<-found, custom)
		a.update(func() { //nolint:contextcheck // runs on the main thread, apart from this load
			defer finish(errors.Join(remotesErr, hiddenErr, savedErr, customErr, sandboxErr, providersErr))
			a.remotes, a.hiddenShells, a.shells, a.shellsLoaded = remotes, hidden, shells, true
			a.report(remotesErr)
			a.report(hiddenErr)
			a.report(savedErr)
			a.report(customErr)
			a.report(sandboxErr)
			a.report(providersErr)
			a.sbx.list = sandboxes
			for provider, settings := range providers {
				a.sandboxAccount(provider).sandboxSettings = settings
			}
			switch a.prefs.Get().Launch {
			case launchRestore:
				a.restoreSessions(saved)
			case launchNew:
				a.openNewSession()
			}
			if len(a.launchEdits) > 0 {
				a.localEdit(0, a.launchEdits)
				a.launchEdits = nil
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

// background runs work off the main thread and done with its error on it. The
// work is traced as name, unless name is "".
func (a *app) background(name string, work func(ctx context.Context) error, done func(err error)) {
	parent, finish := context.Background(), func(error) {}
	if name != "" {
		parent, finish = a.track(parent, name)
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, storeTimeout)
		defer cancel()
		err := work(ctx)
		a.update(func() {
			done(err)
			finish(err)
		})
	}()
}

// Find goes through the active terminal's search, or the editor's.

func (a *app) startFind() {
	if p := a.activePane(); p != nil && p.edit != nil {
		if f := p.edit.activeFile(); f != nil && f.st != nil {
			f.st.Run(codeedit.Find)
		}
		return
	}
	if p := a.activePane(); p != nil && p.term != nil {
		a.finding.Set(true)
	}
}

func (a *app) endFind() {
	if p := a.activePane(); p != nil && p.term != nil && a.searched != "" {
		p.term.EndSearch()
	}
	a.finding.Set(false)
	a.searched, a.matches = "", 0
	a.match.Set(0)
}

// searchStatus follows the active terminal's search, from its main-thread
// callback.
func (a *app) searchStatus(p *pane, st terminal.SearchStatus) {
	if p != a.activePane() || !a.finding.Get() {
		return
	}
	a.matches = st.Total
	if st.Selected > 0 {
		a.match.Set(st.Selected - 1)
	}
	a.changed()
}

// findState is what the find bar shows: what a watch of it follows.
type findState struct {
	open    bool
	query   string
	match   int
	matches int
}

// followFind sends the find bar's query and moves to the terminal.
func (a *app) followFind() {
	ui.Watch(func() findState {
		a.rev.Get()
		return findState{a.finding.Get(), a.query.Get(), a.match.Get(), a.matches}
	}, func(st, prev findState) {
		a.applyFind(st, prev)
	})
}

// applyFind sends the find bar's query and moves to the terminal.
func (a *app) applyFind(st, prev findState) {
	p := a.activePane()
	if p == nil || p.term == nil {
		return
	}
	if !st.open {
		if a.searched != "" {
			a.endFind()
		}
		return
	}
	if st.query != a.searched {
		a.searched = st.query
		p.term.Search(st.query)
		return
	}
	if st.matches == 0 || st.match == prev.match {
		return
	}
	// The terminal numbers matches from the newest; the bar's next is older.
	if st.match == (prev.match+1)%st.matches {
		p.term.SearchNext()
	} else {
		p.term.SearchPrevious()
	}
}

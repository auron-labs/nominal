// Nominal is a terminal and SSH manager: sessions on this computer, in
// WSL and on saved SSH remotes, listed by place in a sidebar, each with its
// tabs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"nominal/database/migrations"
	"nominal/locales"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"github.com/auron-labs/mygo/framework/database"
	"github.com/auron-labs/mygo/framework/datadir"
	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/framework/errorreport/uireport"
	"github.com/auron-labs/mygo/framework/logging"
	secretsmygo "github.com/auron-labs/mygo/framework/secrets/mygo"
	"github.com/auron-labs/mygo/framework/settings"
	sqlitesettings "github.com/auron-labs/mygo/framework/settings/sqlite"
	"github.com/auron-labs/mygo/framework/state"

	"github.com/auron-labs/mygo"
	mygomcp "github.com/auron-labs/mygo/mygomcp"
	"github.com/auron-labs/mygo/ui"
)

const (
	// saveDelay is how long preferences must stay unchanged before they are saved.
	saveDelay = 300 * time.Millisecond
	// saveTimeout bounds how long closing waits for unsaved preferences.
	saveTimeout = 2 * time.Second
	// logDirectory is where the rotating logs live, inside an explicit data directory.
	logDirectory = "logs"
)

const (
	appName     = "Nominal"
	profileName = "nominal"
)

// savePreferences returns the autosave function for values. It reports each
// failure once.
func savePreferences(values *settings.Values) func(context.Context, preferences) error {
	return func(ctx context.Context, p preferences) error {
		if err := p.save(ctx, values); err != nil {
			err = fmt.Errorf("save preferences: %w", err)
			log.Print(err)
			errorreport.Capture(err, "preferences.save", "ui")
			return err
		}
		return nil
	}
}

// setTheme switches the running application's appearance. SetSource is not
// documented as safe from other goroutines, so it runs on the main thread.
func setTheme(name string) {
	mygo.RunOnMain(func() { mygo.Theme.SetSource(mygo.ThemeSource(name)) })
}

// openDatabase opens the SQLite database in dir, applies pending migrations,
// and binds the typed preferences to it.
func openDatabase(ctx context.Context, dir string) (*database.Database, *settings.Values, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create data directory: %w", err)
	}
	db, err := database.Open(ctx, filepath.Join(dir, "app.db"), migrations.FS())
	if err != nil {
		return nil, nil, fmt.Errorf("open database: %w", err)
	}
	prefStore, err := sqlitesettings.New(db.SQL)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("open preferences: %w", err), db.Close())
	}
	values, err := settings.New(prefStore, preferenceKeys...)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("register preferences: %w", err), db.Close())
	}
	return db, values, nil
}

func main() {
	if err := errorreport.Init(mygo.App.Version(), errorreport.Tracing(1)); err != nil {
		log.Print(err)
	}
	edits, status, handled := commandLineEdit()
	if handled {
		errorreport.Flush()
		os.Exit(status)
	}
	if err := start(edits); err != nil {
		log.Fatal(err)
	}
}

// commandLineEdit runs `nominal edit`: it hands the paths to the running app
// and reports handled with the exit status, or returns them for this launch
// to open when no app runs.
func commandLineEdit() (edits []editRequest, status int, handled bool) {
	if len(os.Args) < 2 || os.Args[1] != "edit" {
		return nil, 0, false
	}
	wd, _ := os.Getwd()
	targets, status := localEditTargets(os.Args[2:], wd, os.Stdout)
	if len(targets) == 0 {
		return nil, status, true
	}
	forwarded := forwardedEdit(os.Getenv(paneEnv), targets)
	os.Args = append(os.Args[:1], forwarded...)
	if !mygo.App.RequestSingleInstanceLock() {
		return nil, status, true
	}
	os.Args = os.Args[:1]
	_, edits, _ = parseForwardedEdit(forwarded)
	return edits, 0, false
}

func start(edits []editRequest) error {
	defer errorreport.Flush()
	defer errorreport.RecoverAndRepanic()
	mcpAddress := flag.String("mcp", "", "Serve an isolated headless UI over MCP at a loopback IP:port instead of opening a window")
	dataDir := flag.String("data-dir", "", "Directory for the database; defaults to the platform application data directory")
	flag.Parse()
	if err := registerFonts(); err != nil {
		return err
	}
	if *mcpAddress != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err := mygomcp.Run(ctx, *mcpAddress, []mygomcp.Fixture{nativeFixture()})
		stop()
		if err != nil {
			return fmt.Errorf("serve MCP: %w", err)
		}
		return nil
	}
	err := run(*dataDir, edits)
	if err != nil {
		errorreport.Capture(err, "run", "runtime")
	}
	return err
}

func run(dataDir string, edits []editRequest) (err error) {
	useDefaultDir := dataDir == ""
	if useDefaultDir {
		defaultDir, err := datadir.Default(profileName)
		if err != nil {
			return fmt.Errorf("locate data directory: %w", err)
		}
		dataDir = defaultDir
	}
	// A second launch with the same data directory would open the database
	// twice; -data-dir runs a separate instance on purpose.
	if useDefaultDir && !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	logDir := filepath.Join(dataDir, logDirectory)
	if useDefaultDir {
		defaultLogDir, err := datadir.Logs(profileName)
		if err != nil {
			return fmt.Errorf("locate log directory: %w", err)
		}
		logDir = defaultLogDir
	}
	logOptions := logging.DefaultOptions(mygo.IsDev(), logDir)
	// The name log is written at debug in packaged builds too. Debug records
	// never become error report breadcrumbs.
	logOptions.Level = slog.LevelDebug
	logger, closeLogs, err := logging.New(logOptions)
	if err != nil {
		return fmt.Errorf("open logs: %w", err)
	}
	defer func() { err = errors.Join(err, closeLogs.Close()) }()
	// The standard log package writes through the default logger, so the
	// log calls reach the rotating file.
	slog.SetDefault(logger)
	// MyGo writes crash.log, the panic that ends a packaged app, here too.
	mygo.App.SetPath(mygo.PathLogs, logDir)
	ctx := context.Background()
	db, values, err := openDatabase(ctx, dataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	prefs, err := loadPreferences(ctx, values)
	if err != nil {
		return fmt.Errorf("load preferences: %w", err)
	}
	environment := "production"
	if mygo.IsDev() {
		environment = "development"
	}
	passwords, err := secretsmygo.New(profileName, environment)
	if err != nil {
		return fmt.Errorf("open credential store: %w", err)
	}
	cell := state.NewCell(prefs)
	saver := state.Autosave(cell, saveDelay, savePreferences(values))
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		err = errors.Join(err, saver.Close(closeCtx))
	}()
	a := newApp(&store{db: db.SQL, secrets: passwords}, cell)
	a.dataDir = dataDir
	a.launchEdits = edits
	stopUpdateChecks := make(chan struct{})
	defer close(stopUpdateChecks)
	errorreport.SetEnabled(prefs.ErrorReports)
	defer state.Select(cell, func(p preferences) bool { return p.ErrorReports }).Subscribe(errorreport.SetEnabled)()
	uireport.Install(uireport.Options{})
	mygo.App.SetName(appName)
	mygo.Theme.SetSource(mygo.ThemeSource(prefs.Theme))
	defer state.Select(cell, func(p preferences) string { return p.Theme }).Subscribe(setTheme)()
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title: appName, Width: 1280, Height: 800, MinWidth: 720, MinHeight: 480, StateKey: "main",
			TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: runtime.GOOS != "darwin",
			TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
			Hidden:               true, Content: ui.View(a.view),
		})
		a.win, a.dispatch = win, win.Update
		a.notify = a.desktopNotify
		a.load()
		go a.autoCheckLoop(stopUpdateChecks)
		mygo.App.SetMenu(a.menu())
		win.OnFocus(func() {
			a.windowGainedFocus()
			if a.unseen > 0 {
				a.unseen = 0
				mygo.App.SetBadgeCount(0)
			}
		})
		win.OnMaximize(a.changed)
		win.OnUnmaximize(a.changed)
		win.OnClose(func(event *mygo.CloseEvent) {
			if !a.quitting && a.allUnsaved() > 0 {
				event.PreventDefault()
				a.quitOpen = true
				a.changed()
				return
			}
			// A failed save keeps the window open; the next change retries.
			flushCtx, cancel := context.WithTimeout(context.Background(), saveTimeout)
			defer cancel()
			if err := saver.Flush(flushCtx); err != nil {
				event.PreventDefault()
				a.failure = locales.PreferencesSaveFailed()
				a.changed()
				return
			}
			// Sessions save as they change; this catches the folders the tabs
			// moved to since.
			if err := a.saveSessionsNow(flushCtx); err != nil {
				a.report(err)
			}
		})
		win.OnClosed(func() {
			a.closeAll()
			mygo.App.Quit()
		})
		win.OnReadyToShow(func() {
			win.Show()
			errorreport.Startup(time.Now())
		})
		mygo.App.OnSecondInstance(func(args []string, _ string) {
			if paneID, edits, ok := parseForwardedEdit(args); ok {
				a.update(func() { a.localEdit(paneID, edits) })
				// From a shell of the app's own, the tab opens beside it.
				if paneID != 0 {
					return
				}
			}
			win.Restore()
			win.Show()
			win.Focus()
		})
	})
	if err := mygo.App.Run(); err != nil {
		return fmt.Errorf("run native app: %w", err)
	}
	return nil
}

// menu is the application menu: the macOS menu bar, and the menus Alt opens
// elsewhere.
func (a *app) menu() *mygo.Menu {
	// No RoleClose: its Cmd/Ctrl+W would close the window before the Close tab
	// shortcut, or the shell, saw the key.
	items := []*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: locales.FileMenu(), Submenu: []*mygo.MenuItem{
			{ID: "new-session", Label: locales.NewSession(), Click: func(*mygo.MenuItem, *mygo.Window) { a.update(a.openNewSession) }},
			{ID: "new-tab", Label: locales.NewTab(), Click: func(*mygo.MenuItem, *mygo.Window) {
				a.update(func() {
					if a.selected != nil {
						a.newTab(a.selected)
					}
				})
			}},
			{ID: "add-remote", Label: locales.AddRemote(), Click: func(*mygo.MenuItem, *mygo.Window) {
				a.update(func() {
					a.openSettings(pageConnections)
					a.openAddRemote()
				})
			}},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleEditMenu},
	}
	// Elsewhere the Window menu holds a RoleClose of its own.
	if runtime.GOOS == "darwin" {
		items = append(items, &mygo.MenuItem{Role: mygo.RoleWindowMenu})
	}
	return mygo.NewMenu(items)
}

// closeAll ends every terminal as the window closes.
func (a *app) closeAll() {
	a.stopLoads()
	a.stopForwards()
	a.closePreview()
	a.zellij.stop()
	a.stopSandboxes()
	for _, s := range a.sessions {
		for _, t := range s.tabs {
			for _, p := range t.panes {
				p.close()
			}
		}
	}
}

// desktopNotify shows a desktop notification; clicking it brings the window
// forward and calls click.
func (a *app) desktopNotify(title, body string, click func()) {
	if runtime.GOOS == "darwin" && !a.win.IsFocused() {
		a.unseen++
		mygo.App.SetBadgeCount(a.unseen)
	}
	n := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body})
	n.OnClick(func() {
		a.win.Restore()
		a.win.Focus()
		a.update(click)
		n.Close()
	})
	// Show can wait for the user's answer to a permission question.
	go func() {
		if err := n.Show(); err != nil && !errors.Is(err, mygo.ErrNotificationsDenied) {
			log.Printf("notify: %v", err)
		}
	}()
}

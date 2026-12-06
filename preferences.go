package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/auron-labs/mygo/framework/settings"
)

const (
	themeSystem = "system"
	themeLight  = "light"
	themeDark   = "dark"

	launchRestore = "restore"
	launchNew     = "new"
	launchEmpty   = "empty"

	// folderLast is the default folder that follows the last folder used.
	folderLast = "last"

	cursorBlock     = "block"
	cursorBar       = "bar"
	cursorUnderline = "underline"

	// agentAsk prompts for an agent; agentNone starts none. Any other value is
	// a herdr agent kind.
	agentAsk  = "ask"
	agentNone = "none"
)

// Defaults, shared by the keys and defaultPreferences.
const (
	defaultUIFont                      = "Inter"
	defaultTerminalFont                = "JetBrains Mono"
	defaultFontSize                    = 13
	defaultLineHeight                  = 1.5
	defaultScrollback                  = 10000
	defaultWorktreePattern             = "../{repo}.worktrees"
	defaultAgentsPerHost               = 4
	minFontSize, maxFontSize           = 8, 32
	maxScrollback                      = 1000000
	minAgentsPerHost, maxAgentsPerHost = 1, 32
)

var (
	themeKey = settings.NewKey("app.theme", themeSystem, oneOf(themeSystem, themeLight, themeDark))
	// errorReportsKey only matters to builds with a Sentry DSN.
	errorReportsKey = settings.NewKey("app.error_reports", true, nil)

	launchKey = settings.NewKey("app.launch", launchRestore, oneOf(launchRestore, launchNew, launchEmpty))
	// defaultTargetKey is "" (This PC's default shell), "local:<shell key>",
	// "local:herdr", "wsl:<distro>[:herdr]" or "remote:<id>[:herdr]".
	defaultTargetKey = settings.NewKey("session.default_target", "", nil)
	// defaultFolderKey is "" (home), "last" (the last folder used) or a path.
	defaultFolderKey  = settings.NewKey("session.default_folder", "", nil)
	lastFolderKey     = settings.NewKey("session.last_folder", "", nil)
	confirmProdKey    = settings.NewKey("safety.confirm_prod", true, nil)
	notifyCommandsKey = settings.NewKey("terminal.notify_commands", true, nil)
	warnBusyKey       = settings.NewKey("safety.warn_busy", true, nil)
	// openWithKey is "" (the first editor found), "system", "custom" or an editor's key.
	openWithKey         = settings.NewKey("files.open_with", "", nil)
	openCommandKey      = settings.NewKey("files.open_command", "", nil)
	copyOnSelectKey     = settings.NewKey("terminal.copy_on_select", false, nil)
	autoUpdateChecksKey = settings.NewKey("updates.auto_check", true, nil)
	// lastUpdateCheckKey is when an update check last succeeded, in Unix seconds.
	lastUpdateCheckKey = settings.NewKey[int64]("updates.last_check", 0, nil)

	uiFontKey           = settings.NewKey("appearance.ui_font", defaultUIFont, nonEmpty)
	uiFontSizeKey       = settings.NewKey("appearance.ui_font_size", defaultFontSize, between(minFontSize, maxFontSize))
	terminalFontKey     = settings.NewKey("appearance.terminal_font", defaultTerminalFont, nonEmpty)
	terminalFontSizeKey = settings.NewKey("appearance.terminal_font_size", defaultFontSize, between(minFontSize, maxFontSize))
	// lineHeightKey is a multiple of the font size, as in CSS.
	lineHeightKey  = settings.NewKey("appearance.line_height", defaultLineHeight, between(1.0, 2.5))
	ligaturesKey   = settings.NewKey("appearance.ligatures", true, nil)
	cursorKey      = settings.NewKey("appearance.cursor", cursorBlock, oneOf(cursorBlock, cursorBar, cursorUnderline))
	cursorBlinkKey = settings.NewKey("appearance.cursor_blink", true, nil)
	scrollbackKey  = settings.NewKey("appearance.scrollback", defaultScrollback, between(0, maxScrollback))
	// terminalTheme*Key name a Ghostty theme for the terminals of a dark or a
	// light app, "" for the app's own colours.
	terminalThemeDarkKey  = settings.NewKey("appearance.terminal_theme_dark", "", nil)
	terminalThemeLightKey = settings.NewKey("appearance.terminal_theme_light", "", nil)
	favouriteThemesKey    = settings.NewKey("appearance.favourite_themes", []string{}, nil)

	// herdrPathKey is "" to find herdr on the PATH and in its install folder.
	herdrPathKey            = settings.NewKey("herdr.path", "", nil)
	herdrProjectsPathKey    = settings.NewKey("herdr.projects_path", "", nil)
	herdrWorktreePatternKey = settings.NewKey("herdr.worktree_pattern", defaultWorktreePattern, nonEmpty)
	herdrDefaultAgentKey    = settings.NewKey("herdr.default_agent", agentAsk, nonEmpty)
	herdrNotifyKey          = settings.NewKey("herdr.notify", true, nil)
	herdrNotifyDoneKey      = settings.NewKey("herdr.notify_done", true, nil)
	herdrShowAttentionKey   = settings.NewKey("herdr.show_attention", true, nil)
	herdrAgentsPerHostKey   = settings.NewKey("herdr.agents_per_host", defaultAgentsPerHost, between(minAgentsPerHost, maxAgentsPerHost))

	// shortcutsKey holds the bindings the user changed, by action.
	shortcutsKey = settings.NewKey("keyboard.shortcuts", map[string]string{}, nil)
)

// preferenceKeys is every key openDatabase registers.
var preferenceKeys = []settings.Definition{
	themeKey, errorReportsKey, launchKey, defaultTargetKey, defaultFolderKey, lastFolderKey,
	confirmProdKey, warnBusyKey, notifyCommandsKey, copyOnSelectKey, openWithKey, openCommandKey, autoUpdateChecksKey, lastUpdateCheckKey,
	uiFontKey, uiFontSizeKey, terminalFontKey, terminalFontSizeKey, lineHeightKey, ligaturesKey,
	cursorKey, cursorBlinkKey, scrollbackKey, terminalThemeDarkKey, terminalThemeLightKey, favouriteThemesKey,
	herdrPathKey, herdrProjectsPathKey, herdrWorktreePatternKey, herdrDefaultAgentKey, herdrNotifyKey, herdrNotifyDoneKey, herdrShowAttentionKey,
	herdrAgentsPerHostKey, shortcutsKey,
}

// preferences is the typed set of values persisted by the application.
type preferences struct {
	Theme        string
	ErrorReports bool

	Launch          string
	DefaultTarget   string
	DefaultFolder   string
	LastFolder      string
	ConfirmProd     bool
	WarnBusy        bool
	NotifyCommands  bool
	CopyOnSelect    bool
	OpenWith        string
	OpenCommand     string
	AutoUpdateCheck bool
	LastUpdateCheck int64

	UIFont           string
	UIFontSize       int
	TerminalFont     string
	TerminalFontSize int
	LineHeight       float64
	Ligatures        bool
	Cursor           string
	CursorBlink      bool
	Scrollback       int

	TerminalThemeDark, TerminalThemeLight string
	FavouriteThemes                       []string

	HerdrPath            string
	HerdrProjectsPath    string
	HerdrWorktreePattern string
	HerdrDefaultAgent    string
	HerdrNotify          bool
	HerdrNotifyDone      bool
	HerdrShowAttention   bool
	HerdrAgentsPerHost   int

	Shortcuts map[string]string
}

// defaultPreferences is what a fresh install starts with.
func defaultPreferences() preferences {
	return preferences{
		Theme: themeSystem, ErrorReports: true,
		Launch: launchRestore, ConfirmProd: true, WarnBusy: true, NotifyCommands: true, AutoUpdateCheck: true,
		UIFont: defaultUIFont, UIFontSize: defaultFontSize,
		TerminalFont: defaultTerminalFont, TerminalFontSize: defaultFontSize,
		LineHeight: defaultLineHeight, Ligatures: true, Cursor: cursorBlock, CursorBlink: true,
		Scrollback:           defaultScrollback,
		FavouriteThemes:      []string{},
		HerdrWorktreePattern: defaultWorktreePattern, HerdrDefaultAgent: agentAsk,
		HerdrNotify: true, HerdrNotifyDone: true, HerdrShowAttention: true, HerdrAgentsPerHost: defaultAgentsPerHost,
		Shortcuts: map[string]string{},
	}
}

func loadPreferences(ctx context.Context, values *settings.Values) (preferences, error) {
	var p preferences
	var errs []error
	load := func(err error) { errs = append(errs, err) }
	var err error
	p.Theme, err = settings.Get(ctx, values, themeKey)
	load(err)
	p.ErrorReports, err = settings.Get(ctx, values, errorReportsKey)
	load(err)
	p.Launch, err = settings.Get(ctx, values, launchKey)
	load(err)
	p.DefaultTarget, err = settings.Get(ctx, values, defaultTargetKey)
	load(err)
	p.DefaultFolder, err = settings.Get(ctx, values, defaultFolderKey)
	load(err)
	p.LastFolder, err = settings.Get(ctx, values, lastFolderKey)
	load(err)
	p.ConfirmProd, err = settings.Get(ctx, values, confirmProdKey)
	load(err)
	p.WarnBusy, err = settings.Get(ctx, values, warnBusyKey)
	load(err)
	p.NotifyCommands, err = settings.Get(ctx, values, notifyCommandsKey)
	load(err)
	p.CopyOnSelect, err = settings.Get(ctx, values, copyOnSelectKey)
	load(err)
	p.OpenWith, err = settings.Get(ctx, values, openWithKey)
	load(err)
	p.OpenCommand, err = settings.Get(ctx, values, openCommandKey)
	load(err)
	p.AutoUpdateCheck, err = settings.Get(ctx, values, autoUpdateChecksKey)
	load(err)
	p.LastUpdateCheck, err = settings.Get(ctx, values, lastUpdateCheckKey)
	load(err)
	p.UIFont, err = settings.Get(ctx, values, uiFontKey)
	load(err)
	p.UIFontSize, err = settings.Get(ctx, values, uiFontSizeKey)
	load(err)
	p.TerminalFont, err = settings.Get(ctx, values, terminalFontKey)
	load(err)
	p.TerminalFontSize, err = settings.Get(ctx, values, terminalFontSizeKey)
	load(err)
	p.LineHeight, err = settings.Get(ctx, values, lineHeightKey)
	load(err)
	p.Ligatures, err = settings.Get(ctx, values, ligaturesKey)
	load(err)
	p.Cursor, err = settings.Get(ctx, values, cursorKey)
	load(err)
	p.CursorBlink, err = settings.Get(ctx, values, cursorBlinkKey)
	load(err)
	p.Scrollback, err = settings.Get(ctx, values, scrollbackKey)
	load(err)
	p.TerminalThemeDark, err = settings.Get(ctx, values, terminalThemeDarkKey)
	load(err)
	p.TerminalThemeLight, err = settings.Get(ctx, values, terminalThemeLightKey)
	load(err)
	p.FavouriteThemes, err = settings.Get(ctx, values, favouriteThemesKey)
	load(err)
	p.HerdrPath, err = settings.Get(ctx, values, herdrPathKey)
	load(err)
	p.HerdrProjectsPath, err = settings.Get(ctx, values, herdrProjectsPathKey)
	load(err)
	p.HerdrWorktreePattern, err = settings.Get(ctx, values, herdrWorktreePatternKey)
	load(err)
	p.HerdrDefaultAgent, err = settings.Get(ctx, values, herdrDefaultAgentKey)
	load(err)
	p.HerdrNotify, err = settings.Get(ctx, values, herdrNotifyKey)
	load(err)
	p.HerdrNotifyDone, err = settings.Get(ctx, values, herdrNotifyDoneKey)
	load(err)
	p.HerdrShowAttention, err = settings.Get(ctx, values, herdrShowAttentionKey)
	load(err)
	p.HerdrAgentsPerHost, err = settings.Get(ctx, values, herdrAgentsPerHostKey)
	load(err)
	p.Shortcuts, err = settings.Get(ctx, values, shortcutsKey)
	load(err)
	return p, errors.Join(errs...)
}

func (p preferences) save(ctx context.Context, values *settings.Values) error {
	return errors.Join(
		settings.Set(ctx, values, themeKey, p.Theme),
		settings.Set(ctx, values, errorReportsKey, p.ErrorReports),
		settings.Set(ctx, values, launchKey, p.Launch),
		settings.Set(ctx, values, defaultTargetKey, p.DefaultTarget),
		settings.Set(ctx, values, defaultFolderKey, p.DefaultFolder),
		settings.Set(ctx, values, lastFolderKey, p.LastFolder),
		settings.Set(ctx, values, confirmProdKey, p.ConfirmProd),
		settings.Set(ctx, values, warnBusyKey, p.WarnBusy),
		settings.Set(ctx, values, notifyCommandsKey, p.NotifyCommands),
		settings.Set(ctx, values, copyOnSelectKey, p.CopyOnSelect),
		settings.Set(ctx, values, openWithKey, p.OpenWith),
		settings.Set(ctx, values, openCommandKey, p.OpenCommand),
		settings.Set(ctx, values, autoUpdateChecksKey, p.AutoUpdateCheck),
		settings.Set(ctx, values, lastUpdateCheckKey, p.LastUpdateCheck),
		settings.Set(ctx, values, uiFontKey, p.UIFont),
		settings.Set(ctx, values, uiFontSizeKey, p.UIFontSize),
		settings.Set(ctx, values, terminalFontKey, p.TerminalFont),
		settings.Set(ctx, values, terminalFontSizeKey, p.TerminalFontSize),
		settings.Set(ctx, values, lineHeightKey, p.LineHeight),
		settings.Set(ctx, values, ligaturesKey, p.Ligatures),
		settings.Set(ctx, values, cursorKey, p.Cursor),
		settings.Set(ctx, values, cursorBlinkKey, p.CursorBlink),
		settings.Set(ctx, values, scrollbackKey, p.Scrollback),
		settings.Set(ctx, values, terminalThemeDarkKey, p.TerminalThemeDark),
		settings.Set(ctx, values, terminalThemeLightKey, p.TerminalThemeLight),
		settings.Set(ctx, values, favouriteThemesKey, p.FavouriteThemes),
		settings.Set(ctx, values, herdrPathKey, p.HerdrPath),
		settings.Set(ctx, values, herdrProjectsPathKey, p.HerdrProjectsPath),
		settings.Set(ctx, values, herdrWorktreePatternKey, p.HerdrWorktreePattern),
		settings.Set(ctx, values, herdrDefaultAgentKey, p.HerdrDefaultAgent),
		settings.Set(ctx, values, herdrNotifyKey, p.HerdrNotify),
		settings.Set(ctx, values, herdrNotifyDoneKey, p.HerdrNotifyDone),
		settings.Set(ctx, values, herdrShowAttentionKey, p.HerdrShowAttention),
		settings.Set(ctx, values, herdrAgentsPerHostKey, p.HerdrAgentsPerHost),
		settings.Set(ctx, values, shortcutsKey, p.Shortcuts),
	)
}

func oneOf(allowed ...string) func(string) error {
	return func(value string) error {
		if !slices.Contains(allowed, value) {
			return fmt.Errorf("%q is not one of %v", value, allowed)
		}
		return nil
	}
}

func nonEmpty(value string) error {
	if value == "" {
		return errors.New("must not be empty")
	}
	return nil
}

func between[T int | float64](lo, hi T) func(T) error {
	return func(value T) error {
		if value < lo || value > hi {
			return fmt.Errorf("%v is outside %v to %v", value, lo, hi)
		}
		return nil
	}
}

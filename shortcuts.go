package main

import (
	"fmt"
	"maps"
	"nominal/locales"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/ui"
)

// action is something a shortcut does. Its id is the key of the shortcuts
// preference.
type action string

const (
	actNewSession    action = "newSession"
	actNewTab        action = "newTab"
	actCloseTab      action = "closeTab"
	actNextTab       action = "nextTab"
	actPrevTab       action = "prevTab"
	actToggleSidebar action = "toggleSidebar"
	actSwitchView    action = "switchView"
	actFind          action = "find"
	actCopy          action = "copy"
	actPaste         action = "paste"
	actSettings      action = "settings"

	actNewWorkspace   action = "newWorkspace"
	actCloseWorkspace action = "closeWorkspace"
)

// shortcutActions are the rebindable actions in the order the Keyboard page
// lists them. run is nil for those the app does not handle itself: the
// terminal takes Copy and Paste, and Switch view has no second view yet.
var shortcutActions = []struct {
	id    action
	title func() string
	run   func(a *app)
}{
	{actNewSession, locales.NewSession, (*app).openNewSession},
	{actNewTab, locales.ShortcutNewTab, func(a *app) {
		if s := a.shownSession(); s != nil {
			a.newTab(s)
		} else {
			a.openNewSession()
		}
	}},
	{actCloseTab, locales.CloseTab, func(a *app) {
		s := a.shownSession()
		if s != nil && s.kind == kindSetup {
			a.closeSession(s)
			return
		}
		if s == nil || s.activeTab() == nil {
			return
		}
		// A split tab closes its focused pane first, as terminals do.
		t := s.activeTab()
		a.closePane(s, t, t.active())
	}},
	{actNextTab, locales.NextTab, func(a *app) { a.stepTab(1) }},
	{actPrevTab, locales.PreviousTab, func(a *app) { a.stepTab(-1) }},
	{actNewWorkspace, locales.NewWorkspace, func(a *app) {
		if s := a.shownSession(); s != nil && s.kind == kindHerdrCore && s.started {
			a.newWorkspace(s)
		}
	}},
	{actCloseWorkspace, locales.CloseWorkspace, func(a *app) {
		s := a.shownSession()
		if s == nil {
			return
		}
		switch s.kind {
		case kindHerdrCore:
			a.askCloseCoreWorkspace(s, s.workspace)
		case kindHerdr:
			if hp, w := a.herdrView(s); w != nil {
				a.askHerdr(s, locales.CloseWorkspaceTitle(hp.snap.workspaceName(w)), locales.CloseWorkspaceMessage(), "workspace", "close", w.ID)
			}
		}
	}},
	{actToggleSidebar, locales.ToggleSidebar, func(a *app) { a.sidebarHidden = !a.sidebarHidden }},
	{actSwitchView, locales.SwitchView, nil},
	{actFind, locales.FindInTerminal, func(a *app) {
		if a.shownSession() != nil {
			a.startFind()
		}
	}},
	{actCopy, locales.Copy, nil},
	{actPaste, locales.Paste, nil},
	{actSettings, locales.Settings, func(a *app) { a.openSettings(pageGeneral) }},
}

func actionTitle(id action) string {
	for _, s := range shortcutActions {
		if s.id == id {
			return s.title()
		}
	}
	return string(id)
}

// shownSession is the session whose terminal is on screen, or nil while the
// settings cover it.
func (a *app) shownSession() *session {
	if a.settingsOpen {
		return nil
	}
	return a.selected
}

func (a *app) stepTab(delta int) {
	if s := a.shownSession(); s != nil && len(s.tabs) > 0 {
		a.selectTab(s, (s.active+delta+len(s.tabs))%len(s.tabs))
	}
}

// binding is a key with exactly the modifiers held.
type binding struct {
	mods ui.Modifiers
	key  ui.Key
}

// shortcutMods are the modifiers of the app's own shortcuts: Command on
// macOS, Control+Shift elsewhere, where Control alone belongs to the shell.
func shortcutMods() ui.Modifiers {
	if ui.Cmd == ui.Super {
		return ui.Super
	}
	return ui.Ctrl | ui.Shift
}

// workspaceMods are shortcutMods with one more modifier, as N and W alone are
// New session and Close tab.
func workspaceMods() ui.Modifiers {
	if ui.Cmd == ui.Super {
		return ui.Super | ui.Shift
	}
	return ui.Ctrl | ui.Alt | ui.Shift
}

var defaultKeys = map[action]ui.Key{
	actNewSession: ui.KeyN, actNewTab: ui.KeyT, actCloseTab: ui.KeyW,
	actToggleSidebar: ui.KeyB, actSwitchView: ui.KeyJ, actFind: ui.KeyF,
	actCopy: ui.KeyC, actPaste: ui.KeyV,
}

// otherDefaults are the defaults that do not use the app's modifiers.
var otherDefaults = map[action]binding{
	actNextTab:  {ui.Ctrl, ui.KeyTab},
	actPrevTab:  {ui.Ctrl | ui.Shift, ui.KeyTab},
	actSettings: {ui.Cmd, ui.KeyComma},

	actNewWorkspace:   {workspaceMods(), ui.KeyN},
	actCloseWorkspace: {workspaceMods(), ui.KeyW},
}

func defaultBinding(id action) binding {
	if b, ok := otherDefaults[id]; ok {
		return b
	}
	return binding{shortcutMods(), defaultKeys[id]}
}

// binding is the key of an action: the user's, or the default when none is
// kept or the kept one is not valid.
func (a *app) binding(id action) binding {
	if b, ok := parseBinding(a.prefs.Get().Shortcuts[string(id)]); ok {
		return b
	}
	return defaultBinding(id)
}

// bindingOwner is the action other than except that uses b.
func (a *app) bindingOwner(b binding, except action) (action, bool) {
	for _, s := range shortcutActions {
		if s.id != except && a.binding(s.id) == b {
			return s.id, true
		}
	}
	return "", false
}

// setBinding keeps b for id, or the default when b is it.
func (a *app) setBinding(id action, b binding) {
	a.prefs.Update(func(p *preferences) {
		p.Shortcuts = maps.Clone(p.Shortcuts)
		if b == defaultBinding(id) {
			delete(p.Shortcuts, string(id))
		} else {
			p.Shortcuts[string(id)] = b.String()
		}
	})
}

// terminalKeybinds make the terminals copy and paste on the user's keys. The
// plugin takes them when a terminal starts, so new terminals follow a change.
func (a *app) terminalKeybinds() []terminal.Keybind {
	var binds []terminal.Keybind
	for _, e := range []struct {
		id  action
		act terminal.Action
	}{{actCopy, terminal.ActionCopy}, {actPaste, terminal.ActionPaste}} {
		b, d := a.binding(e.id), defaultBinding(e.id)
		if b != d {
			binds = append(binds,
				terminal.Keybind{Mods: d.mods, Key: d.key, Action: terminal.ActionNone},
				terminal.Keybind{Mods: b.mods, Key: b.key, Action: e.act})
		}
	}
	return binds
}

// Key names of the preference, apart from letters, digits and F1 to F12.
var keyNames = map[ui.Key]struct{ name, label string }{
	ui.KeyEnter: {"enter", "Enter"}, ui.KeyEscape: {"escape", "Esc"}, ui.KeyBackspace: {"backspace", "Backspace"},
	ui.KeyTab: {"tab", "Tab"}, ui.KeySpace: {"space", "Space"}, ui.KeyDelete: {"delete", "Del"},
	ui.KeyInsert: {"insert", "Ins"}, ui.KeyHome: {"home", "Home"}, ui.KeyEnd: {"end", "End"},
	ui.KeyPageUp: {"pageup", "PgUp"}, ui.KeyPageDown: {"pagedown", "PgDn"},
	ui.KeyLeft: {"left", "←"}, ui.KeyRight: {"right", "→"}, ui.KeyUp: {"up", "↑"}, ui.KeyDown: {"down", "↓"},
	ui.KeyMinus: {"minus", "-"}, ui.KeyEqual: {"equal", "="}, ui.KeyComma: {"comma", ","},
	ui.KeyPeriod: {"period", "."}, ui.KeySlash: {"slash", "/"}, ui.KeySemicolon: {"semicolon", ";"},
	ui.KeyQuote: {"quote", "'"}, ui.KeyBracketLeft: {"bracketleft", "["}, ui.KeyBracketRight: {"bracketright", "]"},
	ui.KeyBackslash: {"backslash", "\\"}, ui.KeyBackquote: {"backquote", "`"},
}

// keyName is the preference's name of a key and the label of its key cap, or
// "" for a key a binding cannot use.
func keyName(k ui.Key) (name, label string) {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('a' + k - ui.KeyA)), string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0)), string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		label = "F" + strconv.Itoa(int(k-ui.KeyF1)+1)
		return strings.ToLower(label), label
	}
	n := keyNames[k]
	return n.name, n.label
}

// namedKeys is the keys a binding can use, by their names.
var namedKeys = func() map[string]ui.Key {
	keys := map[string]ui.Key{}
	add := func(from, to ui.Key) {
		for k := from; k <= to; k++ {
			name, _ := keyName(k)
			keys[name] = k
		}
	}
	add(ui.KeyA, ui.KeyZ)
	add(ui.Key0, ui.Key9)
	add(ui.KeyF1, ui.KeyF12)
	for k, n := range keyNames {
		keys[n.name] = k
	}
	return keys
}()

type modName struct {
	mod  ui.Modifiers
	name string
}

var modNames = []modName{{ui.Ctrl, "ctrl"}, {ui.Alt, "alt"}, {ui.Shift, "shift"}, {ui.Super, "super"}}

// String writes b as "ctrl+shift+t".
func (b binding) String() string {
	var parts []string
	for _, m := range modNames {
		if b.mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	name, _ := keyName(b.key)
	return strings.Join(append(parts, name), "+")
}

// parseBinding reads what String writes, and "cmd" for super. A binding needs
// a known key and a modifier beside Shift, which letters are typed with.
func parseBinding(s string) (binding, bool) {
	parts := strings.Split(strings.ToLower(s), "+")
	var b binding
	for _, part := range parts[:len(parts)-1] {
		if part == "cmd" {
			part = "super"
		}
		i := slices.IndexFunc(modNames, func(m modName) bool { return m.name == part })
		if i < 0 {
			return binding{}, false
		}
		b.mods |= modNames[i].mod
	}
	b.key = namedKeys[parts[len(parts)-1]]
	return b, b.key != ui.KeyUnknown && b.mods&^ui.Shift != 0
}

// caps are the labels of the key caps that show b.
func (b binding) caps() []string {
	mac := ui.Cmd == ui.Super
	var caps []string
	for _, m := range []struct {
		mod        ui.Modifiers
		name, mark string
	}{{ui.Ctrl, "Ctrl", "⌃"}, {ui.Alt, "Alt", "⌥"}, {ui.Shift, "Shift", "⇧"}, {ui.Super, "Win", "⌘"}} {
		if b.mods&m.mod == 0 {
			continue
		}
		if mac {
			caps = append(caps, m.mark)
		} else {
			caps = append(caps, m.name)
		}
	}
	_, label := keyName(b.key)
	return append(caps, label)
}

// shiftWindow is how long a Shift tap, and the gap between two, may last.
const shiftWindow = 300 * time.Millisecond

// shiftTap finds two quick taps of Shift on their own. It is fed the state
// each frame: whether Shift is down and whether anything else is (another
// key or modifier). A Shift pressed with, or held while, anything else is not
// a tap, nor is one held longer than the window.
type shiftTap struct {
	down, spoiled bool
	pressed, last time.Time
	taps          int
}

// update takes the state at now and reports that the second tap just ended.
func (s *shiftTap) update(now time.Time, shift, other bool) bool {
	if other {
		s.taps, s.spoiled = 0, s.down
	}
	switch {
	case shift && !s.down:
		s.down, s.pressed, s.spoiled = true, now, other
	case !shift && s.down:
		s.down = false
		switch {
		case s.spoiled || now.Sub(s.pressed) > shiftWindow:
			s.taps = 0
		case s.taps == 1 && now.Sub(s.last) <= shiftWindow:
			s.taps = 0
			return true
		default:
			s.taps, s.last = 1, now
		}
	}
	return false
}

// shortcuts runs the app's shortcuts and watches for two taps of Shift. It
// stays out of the way while the Keyboard page records a key.
func (a *app) shortcuts() {
	c := ui.Current()
	// The modifiers are a binding: it runs as they change, as a frame did
	// before 1.0, which is how two taps of Shift are told.
	ui.Watch(func() ui.Modifiers { return c.Modifiers() }, func(mods, _ ui.Modifiers) {
		if a.shift.update(c.Now(), mods&ui.Shift != 0, mods&^ui.Shift != 0 || len(c.KeysDown()) > 0) {
			a.openPalette()
		}
	})
	if a.recording != "" && (!a.settingsOpen || a.settingsPage != pageKeyboard) {
		a.recording = ""
	}
	if a.recording != "" {
		return
	}
	// The shortcuts follow the keymap: a change of it remakes them.
	keyed(a, func() string { return fmt.Sprint(a.prefs.Get().Shortcuts) }, func(_ string) {
		for _, act := range shortcutActions {
			if act.run == nil {
				continue
			}
			b := a.binding(act.id)
			run := act.run
			ui.Shortcut(b.mods, b.key, func() {
				if a.recording != "" {
					return
				}
				run(a)
				a.changed()
			})
		}
	})
}

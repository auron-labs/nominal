package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// herdr's TUI acts on its keybindings, which the app doesn't run: each pane is
// its own terminal stream. So the app reads herdr's [keys] and acts on them
// itself.

// The modifiers of a key, as the bits of xterm's modifier parameter less one.
const (
	keyShift = 1 << iota
	keyAlt
	keyCtrl
)

// herdrKey is a key as a terminal tells keys apart: name is the character
// typed, or "enter", "tab", "esc", an arrow and so on.
type herdrKey struct {
	mods int
	name string
}

// herdrCommand is a bound action, by its name in herdr's [keys]; index is the
// number, from 0, of an indexed one such as switch_tab.
type herdrCommand struct {
	action string
	index  int
}

type herdrKeymap struct {
	prefix map[herdrKey]bool
	// prefixed are the keys that follow the prefix, direct those that act on
	// their own.
	prefixed, direct map[herdrKey]herdrCommand
	// listed are the bindings as the config writes them, in the order of
	// herdrDefaultKeys, and prefixLabel the first prefix, for the list of
	// keybindings.
	listed      []herdrBinding
	prefixLabel string
}

type herdrBinding struct{ action, keys string }

// herdrDefaultKeys are herdr's defaults for the actions the app has.
var herdrDefaultKeys = []struct {
	action string
	keys   []string
}{
	{"settings", []string{"prefix+s"}},
	{"detach", []string{"prefix+q"}},
	{"reload_config", []string{"prefix+shift+r"}},
	{"open_notification_target", []string{"prefix+o"}},
	{"workspace_picker", []string{"prefix+w"}},
	{"goto", []string{"prefix+g"}},
	{"new_workspace", []string{"prefix+shift+n"}},
	{"new_worktree", []string{"prefix+shift+g"}},
	{"rename_workspace", []string{"prefix+shift+w"}},
	{"close_workspace", []string{"prefix+shift+d"}},
	{"previous_workspace", nil},
	{"next_workspace", nil},
	{"switch_workspace", nil},
	{"previous_agent", nil},
	{"next_agent", nil},
	{"focus_agent", nil},
	{"new_tab", []string{"prefix+c"}},
	{"rename_tab", []string{"prefix+shift+t"}},
	{"previous_tab", []string{"prefix+p"}},
	{"next_tab", []string{"prefix+n"}},
	{"switch_tab", []string{"prefix+1..9"}},
	{"close_tab", []string{"prefix+shift+x"}},
	{"rename_pane", []string{"prefix+shift+p"}},
	{"clear_pane", nil},
	{"focus_pane_left", []string{"prefix+h"}},
	{"focus_pane_down", []string{"prefix+j"}},
	{"focus_pane_up", []string{"prefix+k"}},
	{"focus_pane_right", []string{"prefix+l"}},
	{"swap_pane_left", []string{"prefix+shift+h"}},
	{"swap_pane_down", []string{"prefix+shift+j"}},
	{"swap_pane_up", []string{"prefix+shift+k"}},
	{"swap_pane_right", []string{"prefix+shift+l"}},
	{"cycle_pane_next", []string{"prefix+tab"}},
	{"cycle_pane_previous", []string{"prefix+shift+tab"}},
	{"last_pane", nil},
	{"split_vertical", []string{"prefix+v"}},
	{"split_horizontal", []string{"prefix+minus"}},
	{"close_pane", []string{"prefix+x"}},
	{"toggle_sidebar", []string{"prefix+b"}},
}

const herdrDefaultPrefix = "ctrl+b"

// newHerdrKeymap is herdr's defaults overridden by the [keys] of a config,
// whose values are a binding or a list of them. A key the user binds wins over
// a default on it.
func newHerdrKeymap(user map[string]any) *herdrKeymap {
	m := &herdrKeymap{prefix: map[herdrKey]bool{}, prefixed: map[herdrKey]herdrCommand{}, direct: map[herdrKey]herdrCommand{}}
	bindings := func(value any) []string {
		switch v := value.(type) {
		case string:
			return []string{v}
		case []any:
			var out []string
			for _, item := range v {
				if s, ok := item.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
		return nil
	}
	prefixes := bindings(user["prefix"])
	if len(prefixes) == 0 {
		prefixes = []string{herdrDefaultPrefix}
	}
	m.prefixLabel = prefixes[0]
	written := map[string][]string{}
	for _, s := range prefixes {
		if key, prefixed, ok := parseHerdrBinding(s); ok && !prefixed {
			m.prefix[key] = true
		}
	}
	bind := func(action string, keys []string) {
		written[action] = keys
		for _, s := range keys {
			indexes := []string{s}
			if strings.Contains(s, "1..9") {
				indexes = indexes[:0]
				for n := 1; n <= 9; n++ {
					indexes = append(indexes, strings.Replace(s, "1..9", strconv.Itoa(n), 1))
				}
			}
			for i, one := range indexes {
				key, prefixed, ok := parseHerdrBinding(one)
				switch {
				case !ok:
				case prefixed:
					m.prefixed[key] = herdrCommand{action: action, index: i}
				// A plain character on its own would take the typing.
				case key.mods&(keyCtrl|keyAlt) != 0 || utf8.RuneCountInString(key.name) > 1:
					m.direct[key] = herdrCommand{action: action, index: i}
				}
			}
		}
	}
	for _, d := range herdrDefaultKeys {
		if _, set := user[d.action]; !set {
			bind(d.action, d.keys)
		}
	}
	for _, d := range herdrDefaultKeys {
		if value, set := user[d.action]; set {
			bind(d.action, bindings(value))
		}
	}
	for _, d := range herdrDefaultKeys {
		for _, keys := range written[d.action] {
			m.listed = append(m.listed, herdrBinding{d.action, keys})
		}
	}
	return m
}

// herdrCaps are the key caps of a binding as herdr writes it, with the
// prefix's keys in place of "prefix".
func herdrCaps(binding, prefix string) []string {
	var caps []string
	for _, part := range strings.Split(strings.TrimSpace(binding), "+") {
		if strings.EqualFold(part, "prefix") {
			caps = append(caps, herdrCaps(prefix, "")...)
			continue
		}
		if name := herdrKeyNames[strings.ToLower(part)]; utf8.RuneCountInString(name) == 1 {
			part = name
		}
		if part != "" {
			caps = append(caps, strings.ToUpper(part[:1])+part[1:])
		}
	}
	return caps
}

var herdrKeyNames = map[string]string{
	"enter": "enter", "return": "enter", "tab": "tab", "esc": "esc", "escape": "esc",
	"left": "left", "right": "right", "up": "up", "down": "down", "space": "space", "backspace": "backspace",
	"delete": "delete", "insert": "insert", "home": "home", "end": "end", "pageup": "pageup", "pagedown": "pagedown",
	"f1": "f1", "f2": "f2", "f3": "f3", "f4": "f4", "f5": "f5", "f6": "f6",
	"f7": "f7", "f8": "f8", "f9": "f9", "f10": "f10", "f11": "f11", "f12": "f12",
	"minus": "-", "comma": ",", "ampersand": "&", "plus": "+", "backtick": "`", "period": ".", "slash": "/",
	"semicolon": ";", "quote": "'", "backslash": "\\", "equal": "=", "question": "?",
}

// parseHerdrBinding reads a binding such as "prefix+shift+n". It refuses
// Command bindings, which no terminal sends.
func parseHerdrBinding(s string) (key herdrKey, prefixed, ok bool) {
	parts := strings.Split(strings.TrimSpace(s), "+")
	for _, part := range parts[:len(parts)-1] {
		switch strings.ToLower(part) {
		case "prefix":
			prefixed = true
		case "ctrl", "control":
			key.mods |= keyCtrl
		case "shift":
			key.mods |= keyShift
		case "alt", "option", "meta":
			key.mods |= keyAlt
		default:
			return herdrKey{}, false, false
		}
	}
	key.name = parts[len(parts)-1]
	if utf8.RuneCountInString(key.name) != 1 {
		if key.name, ok = herdrKeyNames[strings.ToLower(key.name)]; !ok {
			return herdrKey{}, false, false
		}
	}
	return normalizeHerdrKey(key), prefixed, true
}

// shiftedKeys are what Shift types on the digits and punctuation of a US
// keyboard.
var shiftedKeys = func() map[string]string {
	m := map[string]string{}
	plain, shifted := "1234567890-=[]\\;',./`", "!@#$%^&*()_+{}|:\"<>?~"
	for i := range plain {
		m[plain[i:i+1]] = shifted[i : i+1]
	}
	return m
}()

// normalizeHerdrKey writes a key as a terminal sends it: Shift on a character
// is the character it types, and Control ignores a letter's case.
func normalizeHerdrKey(k herdrKey) herdrKey {
	if utf8.RuneCountInString(k.name) != 1 {
		return k
	}
	switch {
	case k.mods&keyCtrl != 0:
		k.name = strings.ToLower(k.name)
	case k.mods&keyShift != 0:
		if s, ok := shiftedKeys[k.name]; ok {
			k.name = s
		} else {
			k.name = strings.ToUpper(k.name)
		}
		k.mods &^= keyShift
	}
	return k
}

// The final bytes and the numbers of the keys' escape sequences.
var (
	csiKeys   = map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left", 'H': "home", 'F': "end", 'P': "f1", 'Q': "f2", 'R': "f3", 'S': "f4"}
	tildeKeys = map[int]string{1: "home", 2: "insert", 3: "delete", 4: "end", 5: "pageup", 6: "pagedown", 11: "f1", 12: "f2", 13: "f3", 14: "f4", 15: "f5", 17: "f6", 18: "f7", 19: "f8", 20: "f9", 21: "f10", 23: "f11", 24: "f12"}
)

// decodeHerdrKey reads the first key of terminal input and how many bytes it
// takes; b is not empty. An unknown sequence is a key without a name that takes
// all of b.
func decodeHerdrKey(b []byte) (herdrKey, int) {
	switch c := b[0]; {
	case c == 0x1b:
		return decodeEscape(b)
	case c == '\r':
		return herdrKey{name: "enter"}, 1
	case c == '\t':
		return herdrKey{name: "tab"}, 1
	case c == 0x7f:
		return herdrKey{name: "backspace"}, 1
	case c == 0:
		return herdrKey{keyCtrl, "space"}, 1
	case c <= 26:
		return herdrKey{keyCtrl, string(rune('a' + c - 1))}, 1
	case c < 0x20:
		return herdrKey{keyCtrl, string(rune(`\]^_`[c-0x1c]))}, 1
	case c == ' ':
		return herdrKey{name: "space"}, 1
	}
	r, size := utf8.DecodeRune(b)
	return herdrKey{name: string(r)}, size
}

func decodeEscape(b []byte) (herdrKey, int) {
	switch {
	case len(b) == 1:
		return herdrKey{name: "esc"}, 1
	case b[1] == 'O' && len(b) > 2 && csiKeys[b[2]] != "":
		return herdrKey{name: csiKeys[b[2]]}, 3
	case b[1] != '[' || len(b) == 2: // Alt before another key
		k, n := decodeHerdrKey(b[1:])
		k.mods |= keyAlt
		return k, n + 1
	}
	end := 2
	for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
		end++
	}
	if end == len(b) {
		return herdrKey{}, len(b)
	}
	var params []int
	for _, p := range strings.Split(string(b[2:end]), ";") {
		n, _ := strconv.Atoi(p) // an absent parameter is 0
		params = append(params, n)
	}
	mods := 0
	if len(params) > 1 && params[1] > 0 {
		mods = (params[1] - 1) & (keyShift | keyAlt | keyCtrl)
	}
	coded := func(code, m int) (herdrKey, int) {
		name := map[int]string{9: "tab", 13: "enter", 27: "esc", 32: "space", 127: "backspace"}[code]
		if name == "" && code >= 0 && code <= unicode.MaxRune && unicode.IsPrint(rune(code)) {
			name = string(rune(code))
		}
		return normalizeHerdrKey(herdrKey{m, name}), end + 1
	}
	switch final := b[end]; {
	case final == 'Z':
		return herdrKey{keyShift, "tab"}, end + 1
	case final == 'u':
		return coded(params[0], mods)
	case final == '~' && len(params) == 3 && params[0] == 27:
		return coded(params[2], mods)
	case final == '~' && tildeKeys[params[0]] != "":
		return herdrKey{mods, tildeKeys[params[0]]}, end + 1
	case csiKeys[final] != "":
		return herdrKey{mods, csiKeys[final]}, end + 1
	}
	return herdrKey{}, len(b)
}

// herdrInput takes the keybindings out of what a herdr pane's terminal sends.
// It is used by the terminal's writer goroutine only.
type herdrInput struct {
	keymap func() *herdrKeymap
	run    func(herdrCommand)
	// waiting tells whether the prefix waits for its key.
	waiting func(bool)
	pending bool
}

// filter returns what of b goes to the pane. A binding is only looked for at
// the start of b, so that a paste goes through whole.
func (h *herdrInput) filter(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	m := h.keymap()
	key, n := decodeHerdrKey(b)
	if h.pending {
		h.pending = false
		h.waiting(false)
		var out []byte
		if m.prefix[key] { // the prefix twice types it
			out = b[:n:n]
		} else if cmd, ok := m.prefixed[key]; ok {
			h.run(cmd)
		}
		// Any other key, Esc among them, only leaves the prefix.
		return append(out, h.filter(b[n:])...)
	}
	whole := n == len(b)
	if m.prefix[key] && (whole || b[0] < 0x20) {
		h.pending = true
		h.waiting(true)
		return h.filter(b[n:])
	}
	if cmd, ok := m.direct[key]; ok && whole {
		h.run(cmd)
		return nil
	}
	return b
}

// herdrConfigFile is where herdr on this computer keeps its config.
func herdrConfigFile() string {
	if path := os.Getenv("HERDR_CONFIG_PATH"); path != "" {
		return path
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("APPDATA"), "herdr", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "herdr", "config.toml")
}

// readHerdrKeymap is the keymap of the config at path, the defaults when there
// is none.
func readHerdrKeymap(path string) (*herdrKeymap, error) {
	var config struct {
		Keys map[string]any `toml:"keys"`
	}
	if path != "" {
		if _, err := toml.DecodeFile(path, &config); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return newHerdrKeymap(nil), fmt.Errorf("read herdr keybindings: %w", err)
		}
	}
	return newHerdrKeymap(config.Keys), nil
}

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// keyRun feeds chunks of terminal input to the keybindings of config, and
// returns what reaches the pane and the actions run.
func keyRun(t *testing.T, config string, chunks ...string) (string, []herdrCommand) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(file, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	keymap, err := readHerdrKeymap(file)
	if err != nil {
		t.Fatal(err)
	}
	passed := make([]byte, 0, 64)
	var ran []herdrCommand
	h := &herdrInput{
		keymap:  func() *herdrKeymap { return keymap },
		run:     func(cmd herdrCommand) { ran = append(ran, cmd) },
		waiting: func(bool) {},
	}
	for _, chunk := range chunks {
		passed = append(passed, h.filter([]byte(chunk))...)
	}
	return string(passed), ran
}

func TestHerdrKeys(t *testing.T) {
	custom := `
[keys]
prefix = "ctrl+a"
new_tab = ["prefix+t", "ctrl+alt+n"]
next_tab = ""
previous_tab = "alt+left"
detach = "prefix+n"
close_pane = "x"
[ui]
unrelated = true
`
	for _, test := range []struct {
		name, config string
		in           []string
		passed       string
		ran          []herdrCommand
	}{
		{"typing", "", []string{"l", "s", "\r"}, "ls\r", nil},
		{"prefix then key", "", []string{"\x02", "c", "a"}, "a", []herdrCommand{{action: "new_tab"}}},
		{"in one write", "", []string{"\x02c"}, "", []herdrCommand{{action: "new_tab"}}},
		{"shifted letter", "", []string{"\x02", "N"}, "", []herdrCommand{{action: "new_workspace"}}},
		{"indexed", "", []string{"\x02", "3"}, "", []herdrCommand{{action: "switch_tab", index: 2}}},
		{"named punctuation and shift+tab", "", []string{"\x02", "-", "\x02", "\x1b[Z"}, "", []herdrCommand{{action: "split_horizontal"}, {action: "cycle_pane_previous"}}},
		{"prefix twice types it", "", []string{"\x02", "\x02"}, "\x02", nil},
		{"unbound and escape are dropped", "", []string{"\x02", "y", "\x02", "\x1b", "c"}, "c", nil},
		{"a paste is left alone", "", []string{"echo \x02c"}, "echo \x02c", nil},
		{"own prefix", custom, []string{"\x02", "\x01", "t"}, "\x02", []herdrCommand{{action: "new_tab"}}},
		{"direct chords", custom, []string{"\x1b\x0e", "\x1b[110;7u", "\x1b[1;3D"}, "", []herdrCommand{{action: "new_tab"}, {action: "new_tab"}, {action: "previous_tab"}}},
		{"own key wins over a default, unset stays unbound", custom, []string{"\x01", "n"}, "", []herdrCommand{{action: "detach"}}},
		{"a bare character never acts alone", custom, []string{"x"}, "x", nil},
	} {
		passed, ran := keyRun(t, test.config, test.in...)
		if passed != test.passed || !slices.Equal(ran, test.ran) {
			t.Errorf("%s: passed %q ran %v, want %q %v", test.name, passed, ran, test.passed, test.ran)
		}
	}
}

func TestBrokenHerdrConfigKeepsTheDefaults(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(file, []byte("[keys\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keymap, err := readHerdrKeymap(file)
	if err == nil || !keymap.prefix[herdrKey{keyCtrl, "b"}] {
		t.Fatalf("err %v, prefix %v", err, keymap.prefix)
	}
}

func TestHerdrCapsSpellOutThePrefix(t *testing.T) {
	if got := herdrCaps("prefix+shift+n", "ctrl+b"); !slices.Equal(got, []string{"Ctrl", "B", "Shift", "N"}) {
		t.Fatalf("caps = %v", got)
	}
	if got := herdrCaps("prefix+minus", "ctrl+b"); !slices.Equal(got, []string{"Ctrl", "B", "-"}) {
		t.Fatalf("caps = %v", got)
	}
}

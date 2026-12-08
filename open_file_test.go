package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/auron-labs/mygo/ui"
)

func TestResolveLink(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "ada")
	dir := filepath.Join(home, "src")
	local := place{kind: placeLocal}
	wsl := place{kind: placeWSL, distro: "Ubuntu"}
	abs := filepath.Join(string(filepath.Separator), "etc", "hosts")
	tests := []struct {
		name, link, dir string
		pl              place
		want            fileTarget
	}{
		{"relative to the folder", "main.go:12:3", dir, local, fileTarget{filepath.Join(dir, "main.go"), 12, 3}},
		{"line only", "pkg/a.go:7", dir, local, fileTarget{filepath.Join(dir, "pkg", "a.go"), 7, 0}},
		{"absolute", abs, dir, local, fileTarget{abs, 0, 0}},
		{"home", "~/notes.md:4", dir, local, fileTarget{filepath.Join(home, "notes.md"), 4, 0}},
		{"unknown folder is home", "a.txt", "", local, fileTarget{filepath.Join(home, "a.txt"), 0, 0}},
		{"home folder", "a.txt", "~/src", local, fileTarget{filepath.Join(home, "src", "a.txt"), 0, 0}},
		{"wsl relative", "main.go:2", "/home/ada/src", wsl, fileTarget{`\\wsl.localhost\Ubuntu\home\ada\src\main.go`, 2, 0}},
		{"wsl home", "~/x.py:9:1", "/tmp", wsl, fileTarget{`\\wsl.localhost\Ubuntu\home\ada\x.py`, 9, 1}},
		{"wsl absolute", "/etc/hosts", "/tmp", wsl, fileTarget{`\\wsl.localhost\Ubuntu\etc\hosts`, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := home
			if tt.pl.kind == placeWSL {
				h = "/home/ada"
			}
			if got := resolveLink(tt.link, tt.dir, h, tt.pl); got != tt.want {
				t.Fatalf("resolveLink = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestExpandCommand(t *testing.T) {
	words := splitCommand(`my-editor --at "{file}" +{line} 'col {column}'`)
	got, err := expandCommand(words, fileTarget{path: `/a dir/f.go`, line: 12, col: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"my-editor", "--at", "/a dir/f.go", "+12", "col 3"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	got, _ = expandCommand(splitCommand("ed {file}:{line}:{column}"), fileTarget{path: "/f"})
	if !slices.Equal(got, []string{"ed", "/f:1:1"}) {
		t.Fatalf("a link without a place opens at 1:1, got %q", got)
	}
	if _, err := expandCommand(splitCommand("  "), fileTarget{}); err == nil {
		t.Fatal("an empty command expanded")
	}
}

type launched struct {
	argv []string
	path string
}

// failures are the errors shown, which the view clears as it draws them.
var failures []string

// linkPane is a pane of a session at pl whose launches are recorded.
func linkPane(t *testing.T, pl place) (*app, *ui.Tester, *pane, *[]launched) {
	t.Helper()
	a, tt := newTestApp(t)
	update := a.update
	a.update = func(fn func()) {
		update(func() {
			fn()
			if a.failure != "" {
				failures = append(failures, a.failure)
			}
		})
	}
	var opened []launched
	a.launchFile = func(argv []string, path string) error {
		// Launches run in the background; the record is kept on the main thread.
		a.update(func() { opened = append(opened, launched{argv, path}) })
		return nil
	}
	a.editors = []editor{{key: "code", name: "VS Code", program: "/bin/code", args: []string{"--goto", "{file}:{line}:{column}"}}}
	s := &session{place: pl}
	return a, tt, &pane{session: s, dir: t.TempDir()}, &opened
}

func TestOpenLinkLeavesURLsAndRemotePaths(t *testing.T) {
	a, _, p, opened := linkPane(t, place{kind: placeLocal})
	for _, link := range []string{"https://example.com/a", "mailto:a@b.c", "file:///tmp/x", "vscode://file/x"} {
		if a.openLink(p, link) {
			t.Errorf("openLink took %s", link)
		}
	}
	remote := &pane{session: &session{place: place{kind: placeRemote, remote: &remote{ID: 1}}}}
	if a.openLink(remote, "/etc/hosts:3") {
		t.Error("openLink took a path of a remote")
	}
	if len(*opened) != 0 {
		t.Fatalf("launched %v", *opened)
	}
}

func TestOpenLinkOpensFileInEditor(t *testing.T) {
	a, tt, p, opened := linkPane(t, place{kind: placeLocal})
	file := filepath.Join(p.dir, "main.go")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.openLink(p, "main.go:5:2") {
		t.Fatal("openLink left a path")
	}
	waitFor(t, tt, func() bool { return len(*opened) > 0 })
	want := []string{"/bin/code", "--goto", file + ":5:2"}
	if got := (*opened)[0]; !slices.Equal(got.argv, want) || got.path != file {
		t.Fatalf("launched %+v, want %q", got, want)
	}
}

// A shell that doesn't report its folder leaves the one the pane started in,
// which may name the home folder, or none.
func TestOpenLinkResolvesFromTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, file := range map[string]string{"": "a.txt", "~": "a.txt", "~/src": filepath.Join("src", "a.txt")} {
		a, tt, p, opened := linkPane(t, place{kind: placeLocal})
		p.dir = dir
		want := filepath.Join(home, file)
		if err := os.WriteFile(want, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		a.openLink(p, "a.txt")
		waitFor(t, tt, func() bool { return len(*opened) > 0 })
		if got := (*opened)[0].path; got != want {
			t.Errorf("from %q opened %s, want %s", dir, got, want)
		}
	}
}

func TestOpenLinkReportsMissingFile(t *testing.T) {
	failures = nil
	a, tt, p, opened := linkPane(t, place{kind: placeLocal})
	if !a.openLink(p, "gone.go:1") {
		t.Fatal("openLink left a path")
	}
	waitFor(t, tt, func() bool { return len(failures) > 0 })
	if !strings.Contains(failures[0], filepath.Join(p.dir, "gone.go")) || len(*opened) != 0 {
		t.Fatalf("failure %q, launched %v", failures[0], *opened)
	}
}

func TestOpenLinkReportsLaunchFailure(t *testing.T) {
	failures = nil
	a, tt, p, _ := linkPane(t, place{kind: placeLocal})
	a.launchFile = func([]string, string) error { return errors.New("no such program") }
	file := filepath.Join(p.dir, "a.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a.openLink(p, "a.txt")
	waitFor(t, tt, func() bool { return len(failures) > 0 })
	if !strings.Contains(failures[0], file) {
		t.Fatalf("failure %q does not name the file", failures[0])
	}
}

func TestOpenWithDefaults(t *testing.T) {
	a := &app{}
	if got := a.openWithChoice(preferences{}); got != openSystem {
		t.Fatalf("no editors: %q", got)
	}
	a.editors = []editor{{key: "zed"}, {key: "code"}}
	if got := a.openWithChoice(preferences{}); got != "zed" {
		t.Fatalf("first editor: %q", got)
	}
	if got := a.openWithChoice(preferences{OpenWith: openSystem}); got != openSystem {
		t.Fatalf("chosen: %q", got)
	}
}

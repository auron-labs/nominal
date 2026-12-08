package main

import (
	"mygo-terminal/locales"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	argv := append([]string{"git", "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)
	if out, err := runLocalTool(t.Context(), dir, argv...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestGitChangesOfTheShownFolder(t *testing.T) {
	if _, err := findProgram("git"); err != nil {
		t.Skip("git is not installed")
	}
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("src/app.go", "one\ntwo\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "first")
	write("src/app.go", "one\n2\nthree\n")
	write("notes new.md", "a\nb\nc\n")

	a, tt := newTestApp(t)
	a.openSession(place{kind: placeLocal}, "", repo)
	waitFor(t, tt, func() bool { return a.git.ok })
	g := a.git.data
	want := []gitFile{{path: "src/app.go", status: 'M', added: 2, deleted: 1}, {path: "notes new.md", status: 'U', added: 3}}
	for _, w := range want {
		if !slices.Contains(g.files, w) {
			t.Fatalf("files %+v, want %+v", g.files, want)
		}
	}
	if g.branch != "main" {
		t.Errorf("branch %q", g.branch)
	}

	click(t, tt, locales.GitChanges())
	click(t, tt, "src/app.go")
	waitFor(t, tt, func() bool { return a.gitUI.diffOf == "src/app.go" })
	if !slices.ContainsFunc(a.gitUI.diff, func(l diffLine) bool { return l.kind == '+' && l.text == "three" && l.line == 3 }) {
		t.Fatalf("diff %+v", a.gitUI.diff)
	}
	if _, ok := tt.AccessNamed(locales.GitFileCount(2)); !ok {
		t.Error("the panel does not count the files")
	}
}

func TestFeaturesHideWhereTheirProgramsAreMissing(t *testing.T) {
	a, tt := newTestApp(t)
	f := &fakeTools{}
	withTools(a, f)
	a.openSession(place{kind: placeLocal}, "", t.TempDir())
	waitFor(t, tt, func() bool {
		return !a.git.at.IsZero() && !a.pitchfork.at.IsZero() && a.loads["local"] != nil
	})
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	for _, label := range []string{locales.GitChanges(), locales.Pitchfork(), locales.Ports()} {
		if _, ok := tt.AccessNamed(label); ok {
			t.Errorf("%s shows without its program", label)
		}
	}
}

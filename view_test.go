package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"io"
	"log"
	"nominal/locales"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/framework/secrets"
	"github.com/auron-labs/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// TestMain silences the app's log, which background work against fake hosts
// fills with expected failures, unless the tests run with -v.
func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Verbose() {
		log.SetOutput(io.Discard)
	}
	os.Exit(m.Run())
}

// newTestApp runs the app's view in a Tester over a throwaway database.
func newTestApp(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a, view, cleanup, err := headlessApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	a.load()
	tt := ui.NewTester(view, 1280, 800)
	tt.SetDark(true)
	waitFor(t, tt, func() bool { return a.shellsLoaded })
	return a, tt
}

// waitFor draws frames, which run the app's pending updates, until cond
// holds. Background work (SQLite, SSH on loopback) finishes on its own; the
// deadline only turns a hang into a failure.
func waitFor(t *testing.T, tt *ui.Tester, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
}

// fill types text into the text field named label.
func fill(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no %q field", label)
	}
	tt.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(text)
}

func TestAddConnectAndRemoveRemote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "hunter2")
	a, tt := newTestApp(t)

	click(t, tt, "Settings")
	click(t, tt, "Connections")
	click(t, tt, "Add remote")
	fill(t, tt, "Name", "staging-eu")
	fill(t, tt, "Host", "127.0.0.1")
	fill(t, tt, "Port", strconv.Itoa(server.addr.Port))
	fill(t, tt, "User", "deploy")
	click(t, tt, "Password")
	fill(t, tt, "Password", "hunter2")

	click(t, tt, "Test connection")
	waitFor(t, tt, func() bool { return !a.addRemote.busy })
	if !a.addRemote.ok || !strings.Contains(a.addRemote.result, "ed25519 SHA256:") {
		t.Fatalf("test result = %q", a.addRemote.result)
	}

	add, ok := tt.AccessByRole(ui.RoleButton, "Add remote")
	if !ok {
		t.Fatal("no Add remote button")
	}
	tt.ClickAt(ui.Point{X: add.Bounds.X + add.Bounds.W/2, Y: add.Bounds.Y + add.Bounds.H/2})
	waitFor(t, tt, func() bool { return !a.addOpen })
	if len(a.remotes) != 1 || a.remotes[0].HostKey == "" {
		t.Fatalf("remotes = %+v", a.remotes)
	}
	saved := a.remotes[0]
	if pw, err := a.store.password(context.Background(), saved.ID); err != nil || pw != "hunter2" {
		t.Fatalf("saved password = %q, %v", pw, err)
	}

	click(t, tt, "New session")
	click(t, tt, "staging-eu")
	click(t, tt, "Open SSH shell on staging-eu")
	pn := a.activePane()
	waitFor(t, tt, func() bool { return pn.status != statusConnecting })
	if pn.status != statusConnected {
		t.Fatalf("status = %v: %s", pn.status, pn.failure)
	}
	waitFor(t, tt, func() bool { return strings.Contains(pn.term.Text(), "welcome to the test server") })
	if status := a.placeStatus(place{kind: placeRemote, remote: &saved}); status != statusConnected {
		t.Fatalf("the sidebar shows %v", status)
	}

	click(t, tt, "Settings")
	click(t, tt, "Remove staging-eu")
	click(t, tt, "Remove")
	waitFor(t, tt, func() bool { return len(a.remotes) == 0 })
	if _, err := a.store.password(context.Background(), saved.ID); !errors.Is(err, secrets.ErrNotFound) {
		t.Fatalf("password after removal: %v", err)
	}
	if pn.status != statusConnected {
		t.Fatal("removing the remote closed its open tab")
	}
}

// addSavedRemote saves a password remote that points at server, with the
// key the server presents pinned, or pinned when pinned is set.
func addSavedRemote(t *testing.T, a *app, server sshServer, pinned string) remote {
	t.Helper()
	r := remote{Name: "api-01", Host: "127.0.0.1", Port: server.addr.Port, User: "deploy", Auth: authPassword}
	if pinned == "" {
		d, err := dialRemote(context.Background(), r, sshCredentials{password: "hunter2"}) // betterleaks:allow the in-process test server's password
		if err != nil {
			t.Fatal(err)
		}
		_ = d.client.Close()
		pinned = d.hostKey
	}
	r.HostKey = pinned
	r, err := a.store.addRemote(context.Background(), r, "hunter2")
	if err != nil {
		t.Fatal(err)
	}
	a.remotes = append(a.remotes, r)
	return r
}

func TestEditRemoteKeepsPinnedKeyAndPassword(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "hunter2")
	a, tt := newTestApp(t)
	r := addSavedRemote(t, a, server, "")
	s := a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, "~")
	a.openSettings(pageConnections)
	tt.Frame()

	click(t, tt, "Edit api-01")
	click(t, tt, "prod")
	fill(t, tt, "Name", "api-prod")
	click(t, tt, "Save")
	waitFor(t, tt, func() bool { return !a.addOpen })

	saved, err := a.store.remotes(context.Background())
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved remotes: %+v, %v", saved, err)
	}
	if got := saved[0]; got.Name != "api-prod" || got.Label != labelProd || got.HostKey != r.HostKey {
		t.Fatalf("saved %+v", got)
	}
	if pw, err := a.store.password(context.Background(), r.ID); err != nil || pw != "hunter2" {
		t.Fatalf("password after editing = %q, %v", pw, err)
	}
	if s.place.remote.Name != "api-prod" || s.place.remote.Label != labelProd {
		t.Fatalf("the open session still shows %+v", s.place.remote)
	}
	a.closeAll()
}

func TestEditRemoteRejectsChangedHostKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "hunter2")
	a, tt := newTestApp(t)
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(other)
	if err != nil {
		t.Fatal(err)
	}
	wrong := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	addSavedRemote(t, a, server, wrong)
	a.openSettings(pageConnections)
	tt.Frame()

	click(t, tt, "Edit api-01")
	click(t, tt, "prod")
	click(t, tt, "Save")
	waitFor(t, tt, func() bool { return !a.addRemote.busy })
	saved, err := a.store.remotes(context.Background())
	if err != nil || !a.addOpen || a.addRemote.result != "Host key changed" || saved[0].Label != "" {
		t.Fatalf("a changed host key was accepted: open %v, %q, %+v, %v", a.addOpen, a.addRemote.result, saved, err)
	}
}

func TestToggleHerdrSavesRemote(t *testing.T) {
	a, tt := newTestApp(t)
	r, err := a.store.addRemote(context.Background(), remote{Name: "api-01", Host: "10.0.0.1", Port: 22, User: "deploy", Auth: authKey}, "")
	if err != nil {
		t.Fatal(err)
	}
	a.remotes = append(a.remotes, r)
	a.openSettings(pageConnections)
	tt.Frame()

	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "herdr on api-01")
	if !ok {
		t.Fatal("no herdr switch")
	}
	tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
	waitFor(t, tt, func() bool { return a.remotes[0].Herdr })
	saved, err := a.store.remotes(context.Background())
	if err != nil || len(saved) != 1 || !saved[0].Herdr {
		t.Fatalf("saved remotes after the herdr switch: %+v, %v", saved, err)
	}
}

// uniqueShell is a shell no other shares its name with, so its card can be told
// apart: macOS has both its own and Homebrew's zsh.
func uniqueShell(t *testing.T, a *app) localShell {
	t.Helper()
	for _, sh := range a.shells {
		if sh.distro() == "" && !slices.ContainsFunc(a.shells, func(o localShell) bool { return o.Name == sh.Name && o.key() != sh.key() }) {
			return sh
		}
	}
	t.Skip("no uniquely named shell installed")
	return localShell{}
}

func TestHidingShellRemovesItFromNewSession(t *testing.T) {
	a, tt := newTestApp(t)
	sh := uniqueShell(t, a)
	a.openSettings(pageConnections)
	tt.Frame()

	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "Show "+sh.Name)
	if !ok {
		t.Fatalf("no switch for %q", sh.Name)
	}
	tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
	waitFor(t, tt, func() bool { return a.hiddenShells[sh.key()] })
	if hidden, err := a.store.hiddenShells(context.Background()); err != nil || !hidden[sh.key()] {
		t.Fatalf("saved hidden shells: %v, %v", hidden, err)
	}
	a.openNewSession()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, sh.Name); ok {
		t.Fatalf("hidden shell %q is offered", sh.Name)
	}
}

func TestCustomShellIsAddedOfferedAndRemoved(t *testing.T) {
	a, tt := newTestApp(t)
	path := filepath.Join(t.TempDir(), "mysh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // an executable test shell
		t.Fatal(err)
	}
	plain := filepath.Join(filepath.Dir(path), "missing")
	if checkShellProgram(plain) == nil {
		t.Fatal("a missing program was accepted")
	}

	a.addCustomShell(path)
	waitFor(t, tt, func() bool { return a.shellFor(path).Path == path })
	if saved, err := a.store.customShells(context.Background()); err != nil || !slices.Equal(saved, []string{path}) {
		t.Fatalf("saved shells = %v, %v", saved, err)
	}
	a.openNewSession()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, "mysh"); !ok {
		t.Fatal("the added shell is not offered")
	}
	a.newSession.open = false

	a.openSettings(pageConnections)
	tt.Frame()
	a.removeCustomShell(path)
	waitFor(t, tt, func() bool { return !slices.ContainsFunc(a.shells, func(s localShell) bool { return s.Custom }) })
	if saved, err := a.store.customShells(context.Background()); err != nil || len(saved) != 0 {
		t.Fatalf("saved shells after removing = %v, %v", saved, err)
	}
}

func TestProdRemoteAsksBeforeConnecting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "hunter2")
	a, tt := newTestApp(t)
	r, err := a.store.addRemote(context.Background(), remote{Name: "api-01", Host: "127.0.0.1", Port: server.addr.Port, User: "deploy", Auth: authPassword, Label: labelProd}, "hunter2")
	if err != nil {
		t.Fatal(err)
	}
	a.remotes = append(a.remotes, r)

	open := func() {
		click(t, tt, "New session")
		click(t, tt, "api-01")
		click(t, tt, "Open SSH shell on api-01")
	}
	open()
	if !a.prodOpen || len(a.sessions) != 1 || a.sessions[0].started {
		t.Fatalf("opening a prod session did not ask first: asking %v, sessions %d", a.prodOpen, len(a.sessions))
	}
	click(t, tt, "Cancel")
	if len(a.sessions) != 0 {
		t.Fatal("declining kept the new session")
	}

	open()
	click(t, tt, "Connect")
	pn := a.activePane()
	waitFor(t, tt, func() bool { return pn.status != statusConnecting })
	if a.prodOpen || pn.status != statusConnected {
		t.Fatalf("status = %v: %s", pn.status, pn.failure)
	}
}

// skipDetection keeps New session from looking for what this computer has
// installed, which would hide the herdr card without herdr.
func skipDetection(a *app) { a.muxFound = map[string][]string{"local": {}} }

func TestNewSessionHidesHiddenShells(t *testing.T) {
	a, tt := newTestApp(t)
	hidden := uniqueShell(t, a)
	a.hiddenShells = map[string]bool{hidden.key(): true}
	skipDetection(a)
	a.openNewSession()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, hidden.Name); ok {
		t.Fatalf("hidden shell %q is offered", hidden.Name)
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, kindHerdr); !ok {
		t.Fatal("no herdr card")
	}
}

func TestNewSessionEnterOpensAndEscapeCloses(t *testing.T) {
	a, tt := newTestApp(t)
	skipDetection(a)
	a.openNewSession()
	tt.Frame()
	click(t, tt, "herdr")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(a.sessions) != 1 || a.sessions[0].kind != kindHerdr || a.newSession.open {
		t.Fatalf("Enter opened %d sessions", len(a.sessions))
	}
	a.openNewSession()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.newSession.open || len(a.sessions) != 1 {
		t.Fatal("Escape did not close the dialog")
	}
	a.closeAll()
}

func TestAddRemoteValidates(t *testing.T) {
	a, tt := newTestApp(t)
	a.openAddRemote()
	tt.Frame()
	fill(t, tt, "Name", "api")
	click(t, tt, "Test connection")
	if a.addRemote.result == "" || a.addRemote.ok {
		t.Fatalf("an empty host passed: %q", a.addRemote.result)
	}
	fill(t, tt, "Host", "example.com")
	fill(t, tt, "Port", "70000")
	click(t, tt, "Test connection")
	if !strings.Contains(a.addRemote.result, "65535") {
		t.Fatalf("an out-of-range port passed: %q", a.addRemote.result)
	}
}

func TestSessionsAndTabs(t *testing.T) {
	a, tt := newTestApp(t)
	local := place{kind: placeLocal}

	first := a.openSession(local, "", "~/src/api")
	second := a.openSession(local, "", "~")
	if a.selected != second || len(a.sessions) != 2 {
		t.Fatalf("sessions = %d, shown %v", len(a.sessions), a.selected == second)
	}
	if again := a.openSession(local, "", "~/src/api"); again == first || a.selected != again || len(a.sessions) != 3 {
		t.Fatal("opening a session like an open one did not open another")
	}
	a.closeSession(a.selected)
	a.selectSession(first)
	if first.title() != "api" || second.title() != "~" {
		t.Fatalf("titles %q, %q", first.title(), second.title())
	}

	a.newTab(first)
	if len(first.tabs) != 2 || first.active != 1 || first.activeTab().active().dir != "~/src/api" {
		t.Fatalf("tabs = %d, active %d", len(first.tabs), first.active)
	}
	bell := first.tabs[0].active()
	a.alert(bell)
	if first.alerts() != 1 {
		t.Fatalf("a bell in a background tab counts %d", first.alerts())
	}
	a.readHold = 20 * time.Millisecond
	a.selectTab(first, 0)
	tt.Frame()
	if first.alerts() != 1 {
		t.Fatal("showing the tab cleared its alert at once")
	}
	time.Sleep(5 * a.readHold)
	tt.Frame()
	if first.alerts() != 0 {
		t.Fatal("showing the tab kept its alert")
	}

	a.toggleSplit()
	if len(first.tabs[0].panes) != 2 {
		t.Fatal("split did not open a second pane")
	}
	a.closeTab(first, first.tabs[0])
	if len(first.tabs) != 1 || !bell.closed {
		t.Fatalf("closing a tab left %d tabs, closed %v", len(first.tabs), bell.closed)
	}

	last := first.tabs[0].active()
	a.closeSession(first)
	if len(a.sessions) != 1 || a.selected != second || !last.closed {
		t.Fatalf("closing a session left %d, shown %v, closed %v", len(a.sessions), a.selected == second, last.closed)
	}
	a.closeTab(second, second.activeTab())
	if len(a.sessions) != 0 || a.selected != nil {
		t.Fatal("closing the last tab kept the session")
	}
}

func TestSessionsRestore(t *testing.T) {
	a, tt := newTestApp(t)
	local := place{kind: placeLocal}
	first := a.openSession(local, "", "~/src/api")
	a.newTab(first)
	second := a.openSession(local, "", "~")
	a.newTab(second)
	a.saveSessions()
	waitFor(t, tt, func() bool {
		saved, err := a.store.sessions(context.Background())
		return err == nil && len(saved) == 2 && len(saved[0].Tabs) == 2 && len(saved[1].Tabs) == 2
	})

	b := newApp(a.store, a.prefs)
	q := &updateQueue{}
	b.update = q.add
	b.load()
	waitFor(t, tt, func() bool { q.run(); return b.shellsLoaded })
	if len(b.sessions) != 2 || b.selected != b.sessions[0] {
		t.Fatalf("restored %d sessions", len(b.sessions))
	}
	r := b.sessions[0]
	if r.folder != "~/src/api" || len(r.tabs) != 2 || r.tabs[1].active().dir != "~/src/api" {
		t.Fatalf("restored %q with %d tabs", r.folder, len(r.tabs))
	}
	if b.sessions[1].started {
		t.Fatal("a session that was not shown started")
	}
	b.selectSession(b.sessions[1])
	if !b.sessions[1].started {
		t.Fatal("showing a session did not start it")
	}
}

func TestSettingsChangePreferencesAndReturnToTerminal(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~/src/api")
	tt.Frame()

	click(t, tt, "Settings")
	if !a.settingsOpen {
		t.Fatal("the gear did not open the settings")
	}
	click(t, tt, "Appearance")
	if a.settingsPage != pageAppearance {
		t.Fatalf("page = %v", a.settingsPage)
	}
	want := a.prefs.Get()
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "Ligatures")
	if !ok {
		t.Fatal("no Ligatures switch")
	}
	tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "Underline")
	got := a.prefs.Get()
	if got.Ligatures == want.Ligatures || got.Cursor != cursorUnderline {
		t.Fatalf("ligatures %v, cursor %q", got.Ligatures, got.Cursor)
	}
	if a.preview == nil {
		t.Fatal("the appearance page showed no preview")
	}

	click(t, tt, "api")
	if a.settingsOpen || a.selected != s {
		t.Fatal("choosing a session did not return to the terminal")
	}
	tt.Frame()
	if a.preview != nil {
		t.Fatal("the preview outlived the settings")
	}
}

func TestAbbreviateHome(t *testing.T) {
	for _, tc := range []struct{ path, home, want string }{
		{"/home/dev/src/app", "/home/dev", "~/src/app"},
		{"/home/dev", "/home/dev/", "~"},
		{"/home/developer/src", "/home/dev", "/home/developer/src"},
		{`C:\Users\sam\src`, `C:\Users\sam`, `~\src`},
		{"/srv/app", "", "/srv/app"},
	} {
		if got := abbreviateHome(tc.path, tc.home); got != tc.want {
			t.Errorf("abbreviateHome(%q, %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}

// waitForTerminalFocus draws frames until the shown terminal has the keyboard
// focus.
func waitForTerminalFocus(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitFor(t, tt, func() bool { return tt.Focused("Terminal") })
}

func TestClickingTheTerminalActivatesIntoIt(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSession(place{kind: placeLocal}, a.shells[0].key(), "~")
	tt.Frame()
	waitForTerminalFocus(t, tt)
	if err := tt.Focus("New tab"); err != nil {
		t.Fatal(err)
	}
	r, _ := tt.Find("Terminal")
	inTerminal := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	inSidebar := ui.Point{X: 20, Y: r.Y + r.H/2}

	for _, tc := range []struct {
		name string
		at   ui.Point
		want bool
	}{
		{"sidebar", inSidebar, false},
		{"terminal", inTerminal, true},
	} {
		tt.SetFocused(false)
		tt.ClickAt(tc.at)
		tt.SetFocused(true)
		a.windowGainedFocus()
		tt.Frame()
		if got := tt.Focused("Terminal"); got != tc.want {
			t.Errorf("activated by a click in the %s: terminal focused = %v, want %v", tc.name, got, tc.want)
		}
		if err := tt.Focus("New tab"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTabBarFollowsSelectedSession(t *testing.T) {
	a, tt := newTestApp(t)
	first := a.openSession(place{kind: placeLocal}, a.shells[0].key(), "~")
	tt.Frame()
	second := a.openSession(place{kind: placeLocal}, a.shells[0].key(), "~")
	tt.Frame()

	click(t, tt, "New tab")
	if len(first.tabs) != 1 || len(second.tabs) != 2 {
		t.Fatalf("tabs: first %d, second %d", len(first.tabs), len(second.tabs))
	}
}

func TestNewSessionFocusesTerminal(t *testing.T) {
	a, tt := newTestApp(t)
	a.openNewSession()
	tt.Frame()
	click(t, tt, a.kindOptions(a.newSession.place)[0].action)
	waitForTerminalFocus(t, tt)
}

func TestClosingAnEarlierTabKeepsTheOthers(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.newTab(s)
	kept := s.tabs[1]
	tt.Frame()
	click(t, tt, "Close tab")
	tt.Frame()
	if len(s.tabs) != 1 || s.tabs[0] != kept {
		t.Fatalf("%d tabs", len(s.tabs))
	}
}

func TestNewTabFocusesTerminal(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	waitFor(t, tt, func() bool { return s.tabs[0].active().term != nil })
	click(t, tt, "New tab")
	waitForTerminalFocus(t, tt)
	if len(s.tabs) != 2 {
		t.Fatalf("%d tabs", len(s.tabs))
	}
}

func TestMiddleClickClosesATab(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.newTab(s)
	kept := s.tabs[1]
	tt.Frame()
	// The first tab's close button is at the tab's right edge; a point left of
	// it is on the tab itself.
	closeBtn, ok := tt.Find("Close tab")
	if !ok {
		t.Fatal("no tab shown")
	}
	tt.PressButton(ui.Point{X: closeBtn.X - 30, Y: closeBtn.Y + closeBtn.H/2}, 2, 1)
	tt.ReleaseButton(ui.Point{X: closeBtn.X - 30, Y: closeBtn.Y + closeBtn.H/2}, 2)
	tt.Frame()
	if len(s.tabs) != 1 || s.tabs[0] != kept {
		t.Fatalf("%d tabs", len(s.tabs))
	}
}

func TestTabClicksSurviveChangesWhilePressed(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.newTab(s)
	tt.Frame()
	closeBtn, ok := tt.Find("Close tab")
	if !ok {
		t.Fatal("no tab shown")
	}
	// clickThroughChange clicks at, with the app changing while the button is
	// held, as terminal output makes it.
	clickThroughChange := func(at ui.Point) {
		tt.Press(at, 0)
		a.changed()
		tt.Frame()
		tt.Release(at)
		tt.Frame()
	}

	clickThroughChange(ui.Point{X: closeBtn.X - 30, Y: closeBtn.Y + closeBtn.H/2})
	if s.active != 0 {
		t.Fatalf("active = %d after clicking the first tab", s.active)
	}
	a.selectTab(s, 1)
	tt.Frame()

	s.tabs[0].active().command.step(true, "sleep", time.Now())
	clickThroughChange(ui.Point{X: closeBtn.X + closeBtn.W/2, Y: closeBtn.Y + closeBtn.H/2})
	if _, ok := tt.Find("Cancel"); !ok {
		t.Fatal("closing a busy background tab did not ask")
	}
}

func TestDoubleClickingTheDividerEvensTheSplit(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.toggleSplit()
	tab := s.tabs[0]
	tab.split.Set(30)
	tt.Frame()
	div, ok := tt.AccessNamed("Divider")
	if !ok {
		t.Fatal("no divider")
	}
	at := ui.Point{X: div.Bounds.X + div.Bounds.W/2, Y: div.Bounds.Y + div.Bounds.H/2}
	tt.PressButton(at, 0, 2)
	tt.ReleaseButton(at, 0)
	if tab.split.Get() != 50 {
		t.Fatalf("split = %v after a double click", tab.split.Get())
	}
}

func TestLocalCommandFinishes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows consoles have no foreground process")
	}
	a, tt := newTestApp(t)
	a.commandNotice = 0
	var notes []string
	a.notify = func(title, _ string, _ func()) { notes = append(notes, title) }
	a.shells = []localShell{{Name: "sh", Path: "/bin/sh", Default: true}}
	s := a.openSession(place{kind: placeLocal}, a.shells[0].key(), "~")
	p := a.activePane()
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	t.Cleanup(a.closeAll)
	a.newTab(s)

	p.term.Send([]byte("sleep 2\r"))
	waitFor(t, tt, func() bool { return p.command.running() })
	if label, _ := a.tabLabel(p); p.command.name != "[sleep] 2" || label != p.command.name || !a.paneBusy(p) {
		t.Fatalf("running %+v, tab %q", p.command, label)
	}
	waitFor(t, tt, func() bool { return !p.command.running() })
	if !slices.Equal(notes, []string{"[sleep] 2"}) {
		t.Fatalf("notes %q", notes)
	}
}

func TestSplitMenuSplitsTopAndBottom(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	tt.Frame()
	click(t, tt, "Split pane")
	tt.Frame()
	click(t, tt, "Split vertical")
	if tab := s.activeTab(); len(tab.panes) != 2 || !tab.vertical {
		t.Fatalf("%d panes, vertical %v", len(tab.panes), tab.vertical)
	}
	a.closeAll()
}

func TestDraggingATabOntoAnotherMakesPanes(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.newTab(s)
	tt.Frame()
	first, second := s.tabs[0], s.tabs[1]
	moved := first.panes[0]
	var tabs []ui.Point
	for _, n := range tt.Access().Nodes {
		if n.Role == ui.RoleTab {
			tabs = append(tabs, ui.Point{X: float32(n.Bounds.X + n.Bounds.W/3), Y: float32(n.Bounds.Y + n.Bounds.H/2)})
		}
	}
	if len(tabs) != 2 {
		t.Fatalf("%d tabs shown", len(tabs))
	}
	tt.Drag(tabs[0], tabs[1])
	tt.Frame()
	if len(s.tabs) != 1 || s.activeTab() != second || !slices.Equal(second.panes, []*pane{second.panes[0], moved}) {
		t.Fatalf("%d tabs, %d panes", len(s.tabs), len(second.panes))
	}
	if second.active() != moved || moved.closed {
		t.Fatalf("focus %d, closed %v", second.focus, moved.closed)
	}
	a.closeAll()
}

func TestSplitTabsAreRestored(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.newTab(s)
	s.tabs[0].panes[0].localDir, s.tabs[1].panes[0].localDir = "/one", "/two"
	a.mergeTabs(s, s.tabs[1], s.tabs[0])
	s.tabs[0].split.Set(30)
	s.tabs[0].vertical = true
	saved := a.savedSessions()
	a.closeAll()

	b, _ := newTestApp(t)
	b.restoreSessions(saved)
	tt.Frame()
	got := b.sessions[0].tabs
	if len(got) != 1 || len(got[0].panes) != 2 || !got[0].vertical || got[0].split.Get() != 30 {
		t.Fatalf("restored %+v from %+v", got, saved)
	}
	if dirs := []string{got[0].panes[0].dir, got[0].panes[1].dir}; !slices.Equal(dirs, []string{"/two", "/one"}) {
		t.Fatalf("restored folders %v", dirs)
	}
	b.closeAll()
}

func TestChoiceRowsShowInSettings(t *testing.T) {
	a, tt := newTestApp(t)
	for page, names := range map[settingsPage][]string{pageGeneral: {"Open files with"}, pageHerdr: {"Worktree folder", "Default agent command"}} {
		a.openSettings(page)
		tt.Frame()
		for _, name := range names {
			if _, ok := tt.AccessNamed(name); !ok {
				t.Errorf("no %q", name)
			}
		}
	}
}

func TestToolbarMenuStaysOpenThroughChanges(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSession(place{kind: placeLocal}, "", "~")
	tt.Frame()
	click(t, tt, "Split pane")
	a.changed()
	tt.Frame()
	if _, ok := tt.AccessNamed("Split vertical"); !ok {
		t.Fatal("the split menu closed")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	// "More" also names the sidebar rows' buttons, so the toolbar's is found by
	// its place in the title bar.
	all := tt.AccessAll()
	i := slices.IndexFunc(all, func(in ui.AccessInfo) bool { return in.Name == "More" && in.Bounds.Y < 40 })
	if i < 0 {
		t.Fatal("no More button in the title bar")
	}
	more := all[i].Bounds
	tt.ClickAt(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
	a.changed()
	tt.Frame()
	if _, ok := tt.AccessNamed("Find"); !ok {
		t.Fatal("the More menu closed")
	}
	a.closeAll()
}

func TestCoreLayoutKeepsASplitsDirection(t *testing.T) {
	var l coreLayout
	l.addTab("w", "t1")
	l.addSplit("w", "t1", "t2", true)
	got := l.reconcile([]coreTerminal{{Address: "t1"}, {Address: "t2"}})
	if len(got.Workspaces) != 1 || len(got.Workspaces[0].Tabs) != 1 || !got.Workspaces[0].Tabs[0].Vertical {
		t.Fatalf("layout %+v", got)
	}
}

func TestPaneFocusFollowsClicksAndBlinksTheCursor(t *testing.T) {
	a, tt := newTestApp(t)
	s := a.openSession(place{kind: placeLocal}, "", "~")
	a.splitTab(false)
	tab := s.activeTab()
	waitFor(t, tt, func() bool { return tab.panes[0].term != nil && tab.panes[1].term != nil })
	tt.Frame()
	for pane, x := range []float32{500, 1100} {
		tt.ClickAt(ui.Point{X: x, Y: 400})
		tt.Frame()
		if tab.focus != pane {
			t.Fatalf("focus %d after a click in pane %d", tab.focus, pane)
		}
	}
	// Let the shells finish drawing their prompts.
	for range 100 {
		time.Sleep(10 * time.Millisecond)
		tt.Advance(10 * time.Millisecond)
	}
	// The right pane alone changes as its cursor blinks, which it does only
	// while the terminal knows it has the focus.
	frames := map[string]bool{}
	for range 8 {
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		var pix []byte
		for y := 120; y < 700; y++ {
			pix = append(pix, img.Pix[img.PixOffset(800, y):img.PixOffset(1240, y)]...)
		}
		frames[string(pix)] = true
	}
	if len(frames) != 2 {
		t.Fatalf("the pane drew %d different frames, not a blinking cursor's 2", len(frames))
	}
	a.closeAll()
}

func TestSettingsControlSavesGoingBack(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSettings(pageGeneral)
	tt.Frame()
	want := a.prefs.Get().CopyOnSelect
	for i := range 2 {
		toggle, ok := tt.AccessByRole(ui.RoleSwitch, locales.CopyOnSelect())
		if !ok {
			t.Fatal("no copy on select switch")
		}
		tt.ClickAt(ui.Point{X: toggle.Bounds.X + toggle.Bounds.W/2, Y: toggle.Bounds.Y + toggle.Bounds.H/2})
		tt.Advance(300 * time.Millisecond)
		if got := a.prefs.Get().CopyOnSelect; got == (i == 0 == want) {
			t.Fatalf("toggle %d left copy on select %v", i+1, got)
		}
	}
}

func TestDefaultFolderRowFollowsThePreference(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSettings(pageGeneral)
	tt.Frame()
	// As after the folder picker returns.
	a.update(func() { a.prefs.Update(func(p *preferences) { p.DefaultFolder = "/srv/picked" }) })
	tt.Frame()
	click(t, tt, "/srv/picked")
	click(t, tt, locales.FolderHome())
	if got := a.prefs.Get().DefaultFolder; got != "" {
		t.Fatalf("default folder = %q after choosing home", got)
	}
}

package main

import (
	"mygo-terminal/locales"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

// remoteSSHPane opens an SSH session on a new server that retries a lost
// connection every retry.
func remoteSSHPane(t *testing.T, retry time.Duration) (*ui.Tester, sshServer, *pane) {
	t.Helper()
	a, tt := newTestApp(t)
	a.retryBase = retry
	server := startSSHServer(t, "hunter2")
	r := addSavedRemote(t, a, server, "")
	a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, "~")
	p := a.activePane()
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	waitFor(t, tt, func() bool { return strings.Contains(p.term.Text(), "welcome to the test server") })
	t.Cleanup(a.closeAll)
	return tt, server, p
}

func TestDroppedConnectionKeepsTheFrameAndRetriesByItself(t *testing.T) {
	tt, server, p := remoteSSHPane(t, 200*time.Millisecond)
	old := p.term
	server.drop()
	waitFor(t, tt, func() bool { return p.recon != nil })
	tt.Frame()
	if p.term != old || !strings.Contains(old.Text(), "welcome to the test server") {
		t.Fatal("the last frame is gone")
	}
	if p.failure != locales.ConnectionDropped() || !hasButton(tt, locales.ReconnectNow()) {
		t.Fatalf("no card for the drop: %q", p.failure)
	}
	waitFor(t, tt, func() bool { return p.recon == nil && p.status == statusConnected })
	if p.term == old || hasButton(tt, locales.ReconnectNow()) {
		t.Fatal("the pane did not start over")
	}
}

func TestKeysWhileDisconnectedAreNotSent(t *testing.T) {
	tt, server, p := remoteSSHPane(t, time.Hour)
	server.drop()
	waitFor(t, tt, func() bool { return p.recon != nil })
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText(locales.KeysNotSent()) {
		t.Fatal("no toast for keys while disconnected")
	}
	// Once the toast is gone, further keys do not bring it back.
	tt.Advance(10 * time.Second)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if tt.HasText(locales.KeysNotSent()) {
		t.Fatal("told again for the next key")
	}

	click(t, tt, locales.ReconnectNow())
	waitFor(t, tt, func() bool { return p.recon == nil && p.status == statusConnected })
	if _, got := server.stats(); got != "" {
		t.Fatalf("keys reached the server: %q", got)
	}
}

func TestCmdLeftRightGoToLineStartAndEnd(t *testing.T) {
	tt, server, _ := remoteSSHPane(t, time.Hour)
	tt.Key(ui.Super, ui.KeyLeft)
	tt.Key(ui.Super, ui.KeyRight)
	waitFor(t, tt, func() bool {
		_, got := server.stats()
		return strings.Contains(got, "\x1b[H\x1b[F")
	})
}

func TestChangedHostKeyWaitsForTheUser(t *testing.T) {
	tt, server, p := remoteSSHPane(t, 100*time.Millisecond)
	p.remote().HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server.drop()
	waitFor(t, tt, func() bool { return p.recon != nil && p.failure == locales.HostKeyChanged() })
	tt.Frame()
	if !p.recon.at.IsZero() || !hasButton(tt, locales.ReconnectNow()) {
		t.Fatal("a changed host key is retried or has no card")
	}
	tried, _ := server.stats()
	time.Sleep(500 * time.Millisecond)
	tt.Frame()
	if again, _ := server.stats(); again != tried || p.failure != locales.HostKeyChanged() {
		t.Fatalf("tried again: %d connections, was %d", again, tried)
	}
}

func TestExitedShellShowsNoCard(t *testing.T) {
	tt, _, p := remoteSSHPane(t, 100*time.Millisecond)
	p.term.Send([]byte("exit\r"))
	waitFor(t, tt, func() bool { return p.status == statusClosed })
	time.Sleep(300 * time.Millisecond)
	tt.Frame()
	if p.recon != nil || hasButton(tt, locales.ReconnectNow()) {
		t.Fatal("a shell that exited was shown as reconnecting")
	}
}

package main

import (
	"io"
	"mygo-terminal/locales"
	"net"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestParseSSListeners(t *testing.T) {
	out := `user deploy
LISTEN 0      4096       127.0.0.1:3000       0.0.0.0:*    users:(("node",pid=812,fd=19))
LISTEN 0      511                *:3000             *:*    users:(("node",pid=812,fd=20))
LISTEN 0      128          0.0.0.0:22         0.0.0.0:*
LISTEN 0      4096            [::]:5432          [::]:*
LISTEN 0      4096       127.0.0.1:8080       0.0.0.0:*    users:(("my app",pid=900,fd=3))
`
	want := []listener{{3000, "node"}, {8080, "my app"}}
	if got := parseListeners(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("listeners = %v, want %v", got, want)
	}
}

func TestParseLsofListenersKeepTheUsersOwn(t *testing.T) {
	out := `user deploy
COMMAND   PID   USER   FD   TYPE             DEVICE SIZE/OFF NODE NAME
node      812 deploy   19u  IPv4 0x1234567890      0t0  TCP *:3000 (LISTEN)
node      812 deploy   20u  IPv6 0x1234567891      0t0  TCP [::1]:3000 (LISTEN)
rapportd  400  other    8u  IPv4 0x1234567892      0t0  TCP *:49152 (LISTEN)
python    950 deploy    5u  IPv4 0x1234567893      0t0  TCP 127.0.0.1:8000 (LISTEN)
`
	want := []listener{{3000, "node"}, {8000, "python"}}
	if got := parseListeners(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("listeners = %v, want %v", got, want)
	}
}

// echoListener is a program on the "remote" side that sends back what it gets.
func echoListener(t *testing.T) int {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(conn, conn); _ = conn.Close() }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func (s sshServer) listen(ports string) {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	s.state.portsOut = ports
}

func ssLine(port int) string {
	return "LISTEN 0 128 127.0.0.1:" + strconv.Itoa(port) + " 0.0.0.0:* users:((\"echo\",pid=7,fd=3))\n"
}

func TestListeningPortForwardsToTheBrowserUntilTheConnectionDrops(t *testing.T) {
	a, tt, server, pl := remoteLoadApp(t)
	var opened []string
	a.openURL = func(link string) error { opened = append(opened, link); return nil }
	port := echoListener(t)
	server.listen(ssLine(port))
	chip := ":" + strconv.Itoa(port)
	waitFor(t, tt, func() bool { _, ok := tt.Access(chip); return ok })

	click(t, tt, chip)
	f := a.forwards[forwardKey{pl.key(), port}]
	if f == nil || len(opened) != 1 || opened[0] != "http://localhost:"+strconv.Itoa(f.local) {
		t.Fatalf("forward %v, opened %v", f, opened)
	}
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", "127.0.0.1:"+strconv.Itoa(f.local))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 4)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "ping" {
		t.Fatalf("through the forward: %q, %v", got, err)
	}

	// The test's own listener holds the port here, so the forward is on another.
	tt.Frame()
	click(t, tt, locales.PortForwarded(port, f.local))
	if len(opened) != 2 || opened[1] != opened[0] || len(a.forwards) != 1 {
		t.Fatalf("a second click: opened %v, %d forwards", opened, len(a.forwards))
	}

	server.drop()
	waitFor(t, tt, func() bool { return len(a.forwards) == 0 })
	waitFor(t, tt, func() bool {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", "127.0.0.1:"+strconv.Itoa(f.local))
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
}

func TestForwardEndsWhenItsPortStopsListening(t *testing.T) {
	a, tt, server, pl := remoteLoadApp(t)
	a.openURL = func(string) error { return nil }
	port := echoListener(t)
	server.listen(ssLine(port))
	chip := ":" + strconv.Itoa(port)
	waitFor(t, tt, func() bool { _, ok := tt.Access(chip); return ok })
	click(t, tt, chip)
	if a.forwards[forwardKey{pl.key(), port}] == nil {
		t.Fatal("no forward")
	}
	server.listen("")
	waitFor(t, tt, func() bool { return len(a.forwards) == 0 })
	if _, ok := tt.Access(chip); ok {
		t.Error("a port nothing listens on is still shown")
	}
}

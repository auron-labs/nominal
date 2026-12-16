package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"io"
	"net"
	"nominal/locales"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sshServer is an SSH server on loopback that signs users in with a
// password and runs an echoing shell that greets them.
type sshServer struct {
	addr  *net.TCPAddr
	state *sshState
	// hostKey is the server's ed25519 key in authorized_keys form.
	hostKey string
}

// sshState is what the server saw: its connections, so that a test can drop
// them, and what the shells were sent.
type sshState struct {
	mu       sync.Mutex
	conns    []net.Conn
	accepted int
	received strings.Builder
	// execs counts the commands run with exec, which print execOut.
	execs   int
	execOut string
	// authorized is the public key that signs in besides the password, in
	// authorized_keys form.
	authorized string
	// installOut and installStatus are what herdr-core's installer prints and
	// exits with.
	installOut    string
	installStatus uint32
	// portsOut is what the command that lists listening ports prints.
	portsOut string
	// files is the filesystem SFTP serves, in memory, and modes the
	// permissions set there.
	files sftp.Handlers
	modes []os.FileMode
}

// chmodFiles records the chmods the in-memory filesystem refuses.
type chmodFiles struct {
	sftp.FileCmder
	state *sshState
}

func (c chmodFiles) Filecmd(r *sftp.Request) error {
	if r.Method != "Setstat" {
		return c.FileCmder.Filecmd(r) //nolint:wrapcheck // the SFTP status goes to the client as it is
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.modes = append(c.state.modes, r.Attributes().FileMode().Perm())
	return nil
}

// drop closes every connection, as a network failure does.
func (s sshServer) drop() {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	for _, c := range s.state.conns {
		_ = c.Close()
	}
}

func (s sshServer) execs() int {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return s.state.execs
}

func (s sshServer) stats() (accepted int, received string) {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return s.state.accepted, s.state.received.String()
}

func startSSHServer(t *testing.T, password string, extraKeys ...ssh.Signer) sshServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	state := &sshState{execOut: linuxLoad, files: sftp.InMemHandler()}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if string(pw) != password {
			return nil, io.EOF
		}
		return nil, nil //nolint:nilnil // nil permissions grant the session
	}, PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		state.mu.Lock()
		defer state.mu.Unlock()
		if strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) != state.authorized {
			return nil, io.EOF
		}
		return nil, nil //nolint:nilnil // as above
	}}
	config.AddHostKey(signer)
	for _, extra := range extraKeys {
		config.AddHostKey(extra)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	state.files.FileCmd = chmodFiles{state.files.FileCmd, state}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			state.mu.Lock()
			state.conns = append(state.conns, conn)
			state.accepted++
			state.mu.Unlock()
			go serveSSH(conn, config, state)
		}
	}()
	return sshServer{addr: ln.Addr().(*net.TCPAddr), state: state, hostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))}
}

func serveSSH(conn net.Conn, config *ssh.ServerConfig, state *sshState) {
	_, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go func() {
		for req := range reqs {
			_ = req.Reply(req.Type == "keepalive@openssh.com", nil)
		}
	}()
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" {
			go forwardTCP(nc)
			continue
		}
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range chReqs {
				_ = req.Reply(true, nil)
				if req.Type == "subsystem" {
					go func() {
						_ = sftp.NewRequestServer(ch, state.files).Serve()
						_ = ch.Close()
					}()
				}
				// A terminal starts in a shell, through the start command.
				if req.Type == "exec" && strings.Contains(string(req.Payload), "exec sh -c") {
					req.Type = "shell"
				}
				if req.Type == "exec" {
					state.mu.Lock()
					state.execs++
					out := state.execOut
					if strings.Contains(string(req.Payload), "ss -Hltnp") {
						out = state.portsOut
					}
					status := uint32(0)
					if strings.Contains(string(req.Payload), "herdr.dev") {
						out, status = state.installOut, state.installStatus
					}
					state.mu.Unlock()
					_, _ = io.WriteString(ch, out)
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
					_ = ch.Close()
				}
				if req.Type == "shell" {
					go func() {
						_, _ = io.WriteString(ch, "welcome to the test server\r\n$ ")
						echoShell(ch, state)
					}()
				}
			}
		}()
	}
}

// forwardTCP serves a direct-tcpip channel by connecting to the address it
// names, as sshd does.
func forwardTCP(nc ssh.NewChannel) {
	var req struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &req); err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	target, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", net.JoinHostPort(req.Host, strconv.Itoa(int(req.Port))))
	if err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, _, err := nc.Accept()
	if err != nil {
		_ = target.Close()
		return
	}
	go func() { _, _ = io.Copy(target, ch); _ = target.Close() }()
	_, _ = io.Copy(ch, target)
	_ = ch.Close()
}

// echoShell echoes what it reads, and ends with exit status 0 on "exit".
func echoShell(ch ssh.Channel, state *sshState) {
	buf := make([]byte, 256)
	for {
		n, err := ch.Read(buf)
		state.mu.Lock()
		state.received.Write(buf[:n])
		state.mu.Unlock()
		if bytes.Contains(buf[:n], []byte("exit\r")) {
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			_ = ch.Close()
			return
		}
		_, _ = ch.Write(buf[:n])
		if err != nil {
			return
		}
	}
}

func (s sshServer) remote() remote {
	return remote{Name: "test", Host: "127.0.0.1", Port: s.addr.Port, User: "deploy", Auth: authPassword}
}

// stallable puts a proxy in front of the server. stall makes it stop passing
// data on without closing anything, as a network that goes silent does, and
// cut closes its connections.
func (s sshServer) stallable(t *testing.T) (proxied sshServer, stall, cut func()) {
	t.Helper()
	target := s.addr.String()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		stalled atomic.Bool
		mu      sync.Mutex
		conns   []net.Conn
	)
	pipe := func(dst, src net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if !stalled.Load() {
				_, _ = dst.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			server, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", target)
			if err != nil {
				_ = client.Close()
				return
			}
			mu.Lock()
			conns = append(conns, client, server)
			mu.Unlock()
			go pipe(server, client)
			go pipe(client, server)
		}
	}()
	cut = func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	}
	t.Cleanup(func() { _ = ln.Close(); cut() })
	s.addr = ln.Addr().(*net.TCPAddr)
	return s, func() { stalled.Store(true) }, cut
}

// returnsPromptly fails the test when fn waits on the stalled connection,
// after cut lets it finish.
func returnsPromptly(t *testing.T, cut, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		cut()
		<-done
		t.Fatal("blocked on the silent connection")
	}
}

func TestClosingASessionWithFilesDoesNotWaitForASilentServer(t *testing.T) {
	a, tt := newTestApp(t)
	server, stall, cut := startSSHServer(t, "hunter2").stallable(t)
	r := addSavedRemote(t, a, server, "")
	s := a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, "~")
	p := a.activePane()
	t.Cleanup(a.closeAll)
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	a.toggleFiles()
	waitFor(t, tt, func() bool { return p.sftp != nil && !a.files.loading })

	stall()
	returnsPromptly(t, cut, func() { a.closeSession(s) })
}

func TestClosingAMirroredSessionDoesNotWaitForASilentServer(t *testing.T) {
	for _, kind := range []string{kindHerdr, kindTmux} {
		t.Run(kind, func(t *testing.T) {
			a, tt := newTestApp(t)
			server, stall, cut := startSSHServer(t, "hunter2").stallable(t)
			r := addSavedRemote(t, a, server, "")
			pl := place{kind: placeRemote, remote: &r}
			s := a.openSession(pl, kind, "~")
			t.Cleanup(a.closeAll)
			var host herdrHost
			if kind == kindHerdr {
				host = a.herdr[pl.key()].host
			} else {
				host = a.mux[muxKey(s)].host
			}
			h := host.(*sshHerdr)
			waitFor(t, tt, func() bool { return h.live.Load() != nil })

			// The next poll opens a session on the connection and holds the
			// host while it waits for an answer.
			stall()
			waitFor(t, tt, func() bool {
				if h.mu.TryLock() {
					h.mu.Unlock()
					return false
				}
				return true
			})
			returnsPromptly(t, cut, func() { a.closeSession(s) })
		})
	}
}

func TestDialRemotePinsTheHostKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "secret")
	r := server.remote()
	d, err := dialRemote(context.Background(), r, sshCredentials{password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	_ = d.client.Close()
	if d.hostKey == "" || d.hostKeyType != "ed25519" || d.authLabel != "password" {
		t.Fatalf("dialed = %+v", d)
	}

	r.HostKey = d.hostKey
	again, err := dialRemote(context.Background(), r, sshCredentials{password: "secret"})
	if err != nil {
		t.Fatalf("dial with the pinned key: %v", err)
	}
	_ = again.client.Close()

	// Another server on the remote's address presents another key.
	other := startSSHServer(t, "secret")
	r.Port = other.addr.Port
	if _, err := dialRemote(context.Background(), r, sshCredentials{password: "secret"}); connectError(err) != locales.HostKeyChanged() {
		t.Fatalf("dial a changed host key: %v", err)
	}
}

func TestDialRemoteUsesTheKeyTypeInKnownHosts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecSigner, err := ssh.NewSignerFromKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	server := startSSHServer(t, "secret", ecSigner)
	r := server.remote()

	known, _, _, _, err := ssh.ParseAuthorizedKey([]byte(server.hostKey))
	if err != nil {
		t.Fatal(err)
	}
	writeKnownHosts := func(key ssh.PublicKey) {
		t.Helper()
		line := knownhosts.Line([]string{knownhosts.Normalize(hostPort(r.Host, r.Port))}, key)
		if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// known_hosts holds the server's ed25519 key although it offers ecdsa too.
	writeKnownHosts(known)
	d, err := dialRemote(context.Background(), r, sshCredentials{password: "secret"})
	if err != nil {
		t.Fatalf("dial a host known by its ed25519 key: %v", err)
	}
	_ = d.client.Close()
	if d.hostKey != server.hostKey {
		t.Fatalf("host key = %q, want %q", d.hostKey, server.hostKey)
	}

	// A different key of the same type is still refused.
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ssh.NewPublicKey(otherPub)
	if err != nil {
		t.Fatal(err)
	}
	writeKnownHosts(other)
	if _, err := dialRemote(context.Background(), r, sshCredentials{password: "secret"}); connectError(err) != locales.HostKeyChanged() {
		t.Fatalf("dial a host with another key: %v", err)
	}
}

func TestDialRemoteReportsFailures(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := startSSHServer(t, "secret")
	if _, err := dialRemote(context.Background(), server.remote(), sshCredentials{password: "wrong"}); connectError(err) != locales.AuthFailed() {
		t.Fatalf("wrong password: %v", err)
	}

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := sshServer{addr: ln.Addr().(*net.TCPAddr)}
	_ = ln.Close()
	if _, err := dialRemote(context.Background(), closed.remote(), sshCredentials{password: "secret"}); connectError(err) != locales.ConnectionRefused() {
		t.Fatalf("closed port: %v", err)
	}

	keyRemote := server.remote()
	keyRemote.Auth = authKey
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err := dialRemote(context.Background(), keyRemote, sshCredentials{}); connectError(err) != locales.NoKeys() {
		t.Fatalf("no keys: %v", err)
	}
}

func TestShortFingerprint(t *testing.T) {
	got := shortFingerprint("SHA256:q4ZtAbCdEfGhIjKlMnOpQrStUvWxYz0123456789mWk8mWk")
	if got != "SHA256:q4Zt…8mWk" {
		t.Fatalf("shortFingerprint = %q", got)
	}
}

func TestRemoteStartCommand(t *testing.T) {
	// pwd prints the resolved path, and macOS's temporary folder is a link.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The login shell the command starts prints where it started, and the
	// nominal command it finds.
	login := filepath.Join(home, "login")
	if err := os.WriteFile(login, []byte("#!/bin/sh\npwd\ncommand -v nominal\n"), 0o700); err != nil { //nolint:gosec // a script the test runs
		t.Fatal(err)
	}
	odd := filepath.Join(home, `it's \ $x`)
	if err := os.MkdirAll(filepath.Join(home, "my app"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(odd, 0o750); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(home, ".local", "bin", "nominal")
	for _, shell := range remoteShells(t) {
		for dir, want := range map[string]string{"": home, "~": home, "~/my app": filepath.Join(home, "my app"), odd: odd, "/nowhere": home} {
			cmd := exec.Command(shell, "-c", remoteStartCommand(dir, editHelperScript("box"))) //nolint:gosec,noctx // the test's own shell
			cmd.Dir, cmd.Env = home, append(os.Environ(), "HOME="+home, "SHELL="+login)
			out, err := cmd.Output()
			if got := strings.TrimSpace(string(out)); err != nil || got != want+"\n"+helper {
				t.Errorf("%s in %q: printed %q, %v; want %q and the helper", shell, dir, got, err, want)
			}
		}
	}
	// A nominal of the user's own stays.
	if err := os.WriteFile(helper, []byte("#!/bin/sh\necho mine\n"), 0o700); err != nil { //nolint:gosec // a script the test runs
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", remoteStartCommand("", editHelperScript("box"))) //nolint:gosec,noctx // the test's own shell
	cmd.Dir, cmd.Env = home, append(os.Environ(), "HOME="+home, "SHELL="+login)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(helper); string(b) != "#!/bin/sh\necho mine\n" {
		t.Errorf("replaced the user's own nominal with %q", b)
	}
}

func TestSSHHostTerminalsShareItsConnection(t *testing.T) {
	server := startSSHServer(t, "secret")
	h := &sshHerdr{remote: server.remote(), credentials: func(context.Context) (sshCredentials, error) {
		return sshCredentials{password: "secret"}, nil
	}}
	defer h.release()
	first, d1, err := h.pty(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	second, d2, err := h.pty(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	if d1.client != d2.client || d1.authLabel != "password" {
		t.Fatalf("terminals got clients %p and %p, signed in by %q", d1.client, d2.client, d1.authLabel)
	}
	// Closing one terminal leaves the connection to the others.
	_ = first.Close()
	s, err := d2.client.NewSession()
	if err != nil {
		t.Fatalf("the connection closed with a terminal: %v", err)
	}
	_ = s.Close()
}

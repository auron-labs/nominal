package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"mygo-terminal/locales"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// sshServer is an SSH server on loopback that signs users in with a
// password and runs an echoing shell that greets them.
type sshServer struct {
	addr *net.TCPAddr
}

func startSSHServer(t *testing.T, password string) sshServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if string(pw) != password {
			return nil, io.EOF
		}
		return nil, nil //nolint:nilnil // nil permissions grant the session
	}}
	config.AddHostKey(signer)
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
			go serveSSH(conn, config)
		}
	}()
	return sshServer{addr: ln.Addr().(*net.TCPAddr)}
}

func serveSSH(conn net.Conn, config *ssh.ServerConfig) {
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
				if req.Type == "shell" {
					go func() {
						_, _ = io.WriteString(ch, "welcome to the test server\r\n$ ")
						_, _ = io.Copy(ch, ch)
					}()
				}
			}
		}()
	}
}

func (s sshServer) remote() remote {
	return remote{Name: "test", Host: "127.0.0.1", Port: s.addr.Port, User: "deploy", Auth: authPassword}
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
	for _, dir := range []string{"", "~"} {
		if got := remoteStartCommand(dir); got != "" {
			t.Errorf("remoteStartCommand(%q) = %q, want the account's own shell", dir, got)
		}
	}
	home := t.TempDir()
	// The login shell the command starts prints where it started.
	login := filepath.Join(home, "login")
	if err := os.WriteFile(login, []byte("#!/bin/sh\npwd\n"), 0o700); err != nil { //nolint:gosec // a script the test runs
		t.Fatal(err)
	}
	odd := filepath.Join(home, `it's \ $x`)
	if err := os.MkdirAll(filepath.Join(home, "my app"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(odd, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, shell := range remoteShells(t) {
		for dir, want := range map[string]string{"~/my app": filepath.Join(home, "my app"), odd: odd, "/nowhere": home} {
			cmd := exec.Command(shell, "-c", remoteStartCommand(dir)) //nolint:gosec,noctx // the test's own shell
			cmd.Dir, cmd.Env = home, append(os.Environ(), "HOME="+home, "SHELL="+login)
			out, err := cmd.Output()
			if got := strings.TrimSpace(string(out)); err != nil || got != want {
				t.Errorf("%s in %q: started in %q, %v; want %q", shell, dir, got, err, want)
			}
		}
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

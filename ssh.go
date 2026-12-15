package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"nominal/locales"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	dialTimeout       = 15 * time.Second
	keepaliveInterval = 5 * time.Second
	termType          = "xterm-256color"
)

var (
	errHostKeyChanged  = errors.New("host key changed")
	errHostKeyMismatch = errors.New("host key does not match known_hosts")
	errKeyEncrypted    = errors.New("identity file is passphrase-protected")
	errNoKeys          = errors.New("no SSH keys available")
)

// sshCredentials is how a remote signs in: its password, or its key file
// with the agent's keys.
type sshCredentials struct {
	password string
}

// dialed is an SSH connection and what the interface shows about it.
type dialed struct {
	client *ssh.Client
	// hostKey is the key the server presented, in authorized_keys form.
	hostKey string
	// fingerprint is the host key's SHA-256 fingerprint.
	fingerprint string
	// hostKeyType is the host key's algorithm, as "ed25519".
	hostKeyType string
	// authLabel names how the session signed in: the key's type, "agent"
	// or "password".
	authLabel string
	elapsed   time.Duration
}

// dialRemote connects and signs in to r. A remote with a pinned host key
// accepts only that key; a new remote (HostKey empty) accepts the server's key
// unless ~/.ssh/known_hosts names another for the host.
func dialRemote(ctx context.Context, r remote, creds sshCredentials) (*dialed, error) {
	d, err := dialRemoteAs(ctx, r, creds, "")
	var other *hostKeyTypeError
	if errors.As(err, &other) {
		// known_hosts holds the host's key under another algorithm than the
		// server offered first. OpenSSH asks for that algorithm; so do the same.
		return dialRemoteAs(ctx, r, creds, other.keyType)
	}
	return d, err
}

// dialRemoteAs is dialRemote asking the server for a host key of knownType
// first, when it is set and the remote has no pinned key.
func dialRemoteAs(ctx context.Context, r remote, creds sshCredentials, knownType string) (*dialed, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	start := time.Now()
	d := &dialed{}
	auth, closeAuth, err := authMethods(r, creds, d)
	if err != nil {
		return nil, err
	}
	defer closeAuth()
	config := &ssh.ClientConfig{
		User:            r.User,
		Auth:            auth,
		HostKeyCallback: hostKeyCallback(r.HostKey, knownType != "", d),
		Timeout:         dialTimeout,
	}
	// A server holds keys of several types: ask for the pinned one's first.
	if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(r.HostKey)); err == nil {
		knownType = key.Type()
	}
	if knownType != "" {
		config.HostKeyAlgorithms = hostKeyAlgorithms(knownType)
	}
	addr := hostPort(r.Host, r.Port)
	done := step(ctx, "tcp connect")
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	done(err)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	// The handshake has no context of its own; the deadline bounds it.
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	done = step(ctx, "ssh handshake and sign in")
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	done(err)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("sign in to %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	d.client = ssh.NewClient(c, chans, reqs)
	d.elapsed = time.Since(start)
	return d, nil
}

// hostKeyTypeError reports that known_hosts holds no key of the type the
// server presented, only one of keyType.
type hostKeyTypeError struct{ keyType string }

func (e *hostKeyTypeError) Error() string {
	return "known_hosts holds a " + e.keyType + " host key, not the one presented"
}

func hostKeyCallback(pinned string, retried bool, d *dialed) ssh.HostKeyCallback {
	return func(hostname string, remoteAddr net.Addr, key ssh.PublicKey) error {
		d.hostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		d.fingerprint = ssh.FingerprintSHA256(key)
		d.hostKeyType = keyTypeLabel(key.Type())
		if pinned != "" {
			want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pinned))
			if err != nil || !bytes.Equal(want.Marshal(), key.Marshal()) {
				return errHostKeyChanged
			}
			return nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return nil //nolint:nilerr // without a home there is no known_hosts to contradict the key
		}
		check, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
		if err != nil {
			return nil //nolint:nilerr // a missing or unreadable known_hosts names no other key
		}
		var keyErr *knownhosts.KeyError
		if err := check(hostname, remoteAddr, key); errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
			if retried || slices.ContainsFunc(keyErr.Want, func(k knownhosts.KnownKey) bool { return k.Key.Type() == key.Type() }) {
				return errHostKeyMismatch
			}
			return &hostKeyTypeError{keyType: keyErr.Want[0].Key.Type()}
		}
		return nil
	}
}

// hostKeyAlgorithms are the algorithms to offer a server pinned to a key of
// keyType: those of that type, then the others.
func hostKeyAlgorithms(keyType string) []string {
	first := []string{keyType}
	if keyType == ssh.KeyAlgoRSA {
		first = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}
	others := slices.DeleteFunc(ssh.SupportedAlgorithms().HostKeys, func(algo string) bool { return slices.Contains(first, algo) })
	return slices.Concat(first, others)
}

// keyTypeLabel shortens an SSH key algorithm for display: "ssh-ed25519" is
// "ed25519", "ecdsa-sha2-nistp256" is "ecdsa".
func keyTypeLabel(algo string) string {
	algo = strings.TrimPrefix(algo, "ssh-")
	if i := strings.Index(algo, "-"); i > 0 {
		algo = algo[:i]
	}
	return algo
}

// authMethods signs in with the remote's password, or with its identity file
// and the agent's keys; without an identity file, the agent's keys and the
// user's unencrypted default keys.
func authMethods(r remote, creds sshCredentials, d *dialed) ([]ssh.AuthMethod, func(), error) {
	if r.Auth == authPassword {
		d.authLabel = "password"
		answer := func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range answers {
				answers[i] = creds.password
			}
			return answers, nil
		}
		return []ssh.AuthMethod{ssh.Password(creds.password), ssh.KeyboardInteractive(answer)}, func() {}, nil
	}
	var signers []ssh.Signer
	if r.IdentityFile != "" {
		signer, err := loadKey(expandHome(r.IdentityFile))
		if err != nil {
			return nil, nil, err
		}
		signers = append(signers, signer)
	} else if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			if signer, err := loadKey(filepath.Join(home, ".ssh", name)); err == nil {
				signers = append(signers, signer)
			}
		}
	}
	closeAgent := func() {}
	var agentSigners func() ([]ssh.Signer, error)
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil { //nolint:gosec,noctx // the user's own ssh-agent socket
			closeAgent = func() { _ = conn.Close() }
			agentSigners = agent.NewClient(conn).Signers
		}
	}
	if len(signers) == 0 && agentSigners == nil {
		return nil, nil, errNoKeys
	}
	if len(signers) > 0 {
		d.authLabel = keyTypeLabel(signers[0].PublicKey().Type())
	} else {
		d.authLabel = "agent"
	}
	all := func() ([]ssh.Signer, error) {
		out := signers
		if agentSigners != nil {
			if more, err := agentSigners(); err == nil {
				out = append(out[:len(out):len(out)], more...)
			}
		}
		return out, nil
	}
	return []ssh.AuthMethod{ssh.PublicKeysCallback(all)}, closeAgent, nil
}

func loadKey(path string) (ssh.Signer, error) {
	pem, err := os.ReadFile(path) // #nosec G304 -- the user chose this identity file.
	if err != nil {
		return nil, fmt.Errorf("read identity file: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(pem)
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		return nil, errKeyEncrypted
	}
	if err != nil {
		return nil, fmt.Errorf("read identity file: %w", err)
	}
	return signer, nil
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// shortFingerprint abbreviates a SHA-256 fingerprint as the design shows it:
// SHA256:q4Zt…8mWk.
func shortFingerprint(fp string) string {
	hash, ok := strings.CutPrefix(fp, "SHA256:")
	if !ok || len(hash) <= 10 {
		return fp
	}
	return "SHA256:" + hash[:4] + "…" + hash[len(hash)-4:]
}

// sshPTY is a shell on a remote's pseudo-terminal: the terminal reads and
// writes it as a Conn and tells it the size it shows.
type sshPTY struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
	// ended closes when the remote command is over, and waitErr is how.
	ended   chan struct{}
	waitErr error
}

// openPTY runs command on a pseudo-terminal of client, or the account's shell
// when it is "".
func openPTY(client *ssh.Client, command string) (*sshPTY, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	p, err := startPTY(session, command)
	if err != nil {
		return nil, err
	}
	p.client = client
	return p, nil
}

// startPTY runs command, or the account's shell when it is "", on a
// pseudo-terminal of session. The terminal leaves the connection open when it
// closes.
func startPTY(session *ssh.Session, command string) (*sshPTY, error) {
	p := &sshPTY{session: session, ended: make(chan struct{})}
	var err error
	if p.stdin, err = session.StdinPipe(); err == nil {
		p.stdout, err = session.StdoutPipe()
	}
	if err == nil {
		modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
		err = session.RequestPty(termType, 24, 80, modes)
	}
	if err == nil {
		if command != "" {
			err = session.Start(command)
		} else {
			err = session.Shell()
		}
	}
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}
	go func() {
		p.waitErr = session.Wait()
		close(p.ended)
	}()
	return p, nil
}

// dropped is whether the shell ended without an exit status, as when the
// connection under it was lost, rather than by the shell exiting. It is
// valid once ended is closed.
func (p *sshPTY) dropped() bool {
	var exit *ssh.ExitError
	return p.waitErr != nil && !errors.As(p.waitErr, &exit)
}

// Read and Write pass io.EOF and other stream errors on unchanged, as
// io.Reader and io.Writer callers compare them.
func (p *sshPTY) Read(b []byte) (int, error) { return p.stdout.Read(b) } //nolint:wrapcheck // see above

func (p *sshPTY) Write(b []byte) (int, error) { return p.stdin.Write(b) } //nolint:wrapcheck // see above

// Resize tells the remote the terminal's size.
func (p *sshPTY) Resize(cols, rows int) error {
	if err := p.session.WindowChange(rows, cols); err != nil {
		return fmt.Errorf("resize the remote terminal: %w", err)
	}
	return nil
}

// Close ends the shell, and the connection under it unless that is shared.
func (p *sshPTY) Close() error {
	_ = p.session.Close()
	if p.client == nil {
		return nil
	}
	if err := p.client.Close(); err != nil {
		return fmt.Errorf("close the ssh connection: %w", err)
	}
	return nil
}

// ping measures the round trip of a keepalive request, which also notices a
// connection that died without closing.
func ping(client *ssh.Client) (time.Duration, error) {
	start := time.Now()
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		return 0, fmt.Errorf("keepalive: %w", err)
	}
	return time.Since(start), nil
}

// transient is whether a connection failure may pass by itself: the host
// can't be reached or answered too late. A refused host key or sign-in
// won't, and retrying the latter could lock the account.
func transient(err error) bool {
	var dnsErr *net.DNSError
	var netErr net.Error
	return errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &dnsErr) ||
		errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr)
}

// connectError is the short reason the interface shows for a failed
// connection.
func connectError(err error) string {
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return locales.ConnectionRefused()
	case errors.As(err, &dnsErr):
		return locales.HostNotFound()
	case errors.Is(err, errHostKeyChanged), errors.Is(err, errHostKeyMismatch):
		return locales.HostKeyChanged()
	case errors.Is(err, errKeyEncrypted):
		return locales.KeyEncrypted()
	case errors.Is(err, errNoKeys):
		return locales.NoKeys()
	case strings.Contains(err.Error(), "unable to authenticate"):
		return locales.AuthFailed()
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return locales.TimedOut()
	case errors.Is(err, os.ErrNotExist):
		return locales.IdentityMissing()
	}
	return locales.ConnectionFailed()
}

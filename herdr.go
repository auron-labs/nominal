package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/ssh"
)

// errHerdrMissing is returned when herdr isn't installed where it was asked to
// run.
var errHerdrMissing = errors.New("herdr is not installed")

// errHerdrNotWatched is returned for an action at a place no herdr session
// has opened.
var errHerdrNotWatched = errors.New("herdr is not running for this place")

// herdrHost is where herdr runs: this computer, a WSL distribution, or a
// remote over SSH. Its methods block, so they run off the main thread.
type herdrHost interface {
	// run runs herdr with args and returns its stdout. A failure carries
	// herdr's own message (*herdrError), or is errHerdrMissing.
	run(ctx context.Context, args ...string) ([]byte, error)
	// stream starts a long-running herdr and returns its stdin and stdout.
	// Closing it ends the process.
	stream(ctx context.Context, args ...string) (io.ReadWriteCloser, error)
	// startServer starts a headless herdr server that keeps running after the
	// app, and returns without waiting for it to be ready.
	startServer(ctx context.Context) error
	// home is the host's home folder, which a "~" folder means.
	home(ctx context.Context) (string, error)
	// release frees what the host holds, such as its SSH connection.
	release()
}

// herdrError is a failure herdr reported as JSON: {"error":{"code","message"}},
// or herdr-core's {"error":{"kind","message"}}.
type herdrError struct {
	Code    string `json:"code"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (e *herdrError) Error() string { return "herdr: " + e.Message }

// errServerNotRunning is the code of herdr when no herdr server runs on the
// host yet.
const errServerNotRunning = "server_not_running"

// herdrFailure turns a finished herdr command into an error. exit is its exit
// code, or -1 when it didn't run to an exit.
func herdrFailure(stdout, stderr []byte, exit int, err error) error {
	if exit == 127 { // the shell wrapper's "command not found"
		return errHerdrMissing
	}
	for _, out := range [][]byte{stderr, stdout} {
		var env struct {
			Error *herdrError `json:"error"`
		}
		if json.Unmarshal(bytes.TrimSpace(out), &env) == nil && env.Error != nil {
			return env.Error
		}
	}
	if msg := strings.TrimSpace(string(stderr)); msg != "" {
		return &herdrError{Message: msg}
	}
	return fmt.Errorf("run herdr: %w", err)
}

// herdrVersion is the host's herdr version: "0.9.5" for "herdr 0.9.5".
func herdrVersion(ctx context.Context, h herdrHost) (string, error) {
	out, err := h.run(ctx, "--version")
	if err != nil {
		return "", err
	}
	return parseHerdrVersion(string(out))
}

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+\S*`)

func parseHerdrVersion(out string) (string, error) {
	if v := versionPattern.FindString(out); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("unrecognised herdr version %q", strings.TrimSpace(out))
}

// How a local herdr binary was found, for Settings.
type herdrFound int

const (
	foundSetting herdrFound = iota // the path set in Settings
	foundPath                      // on the PATH
	foundInstall                   // in the installer's folder
)

// findHerdr locates the local herdr: the path from Settings, else the PATH,
// else where the installer puts it. It returns errHerdrMissing when there is
// none.
func findHerdr(setting string) (string, herdrFound, error) {
	if setting != "" {
		if _, err := os.Stat(setting); err != nil {
			return "", foundSetting, errHerdrMissing
		}
		return setting, foundSetting, nil
	}
	if p, err := exec.LookPath("herdr"); err == nil {
		return p, foundPath, nil
	}
	for _, p := range herdrInstallPaths() {
		if _, err := os.Stat(p); err == nil {
			return p, foundInstall, nil
		}
	}
	return "", foundInstall, errHerdrMissing
}

func herdrInstallPaths() []string {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return []string{filepath.Join(dir, "Programs", "Herdr", "bin", "herdr.exe")}
		}
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		return []string{filepath.Join(home, ".local", "bin", "herdr")}
	}
	return nil
}

// systemProgramDirs are the programDirs outside the home folder; tests empty
// it to hide what this computer has installed.
var systemProgramDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// programDirs are where programs are often installed outside the PATH an app
// started from the desktop, or a non-login shell, has.
func programDirs(home string) []string {
	return append([]string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".local", "share", "mise", "shims")}, systemProgramDirs...)
}

// findProgram locates a program on this computer: on the PATH, else in
// programDirs. It returns errHerdrMissing when there is none.
func findProgram(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && runtime.GOOS != "windows" {
		for _, dir := range programDirs(home) {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	return "", errHerdrMissing
}

// programName is the program a host runs: program, else herdr.
func programName(program string) string {
	if program == "" {
		return "herdr"
	}
	return program
}

// localHerdr runs the herdr of this computer, or another program.
type localHerdr struct {
	// setting is the herdr path from Settings, or "".
	setting string
	// program is the program run instead of herdr, or "".
	program string
}

func (h localHerdr) command(ctx context.Context, args []string) (*exec.Cmd, error) {
	var path string
	var err error
	if h.program != "" {
		path, err = findProgram(h.program)
	} else {
		path, _, err = findHerdr(h.setting)
	}
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // the user's own program
	hideConsole(cmd)
	return cmd, nil
}

func (h localHerdr) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd, err := h.command(ctx, args)
	if err != nil {
		return nil, err
	}
	done := step(ctx, commandName(programName(h.program), args))
	out, err := runCmd(cmd)
	done(err)
	return out, err
}

func (h localHerdr) stream(ctx context.Context, args ...string) (io.ReadWriteCloser, error) {
	cmd, err := h.command(ctx, args)
	if err != nil {
		return nil, err
	}
	return startStream(cmd)
}

func (h localHerdr) startServer(context.Context) error {
	path, _, err := findHerdr(h.setting)
	if err != nil {
		return err
	}
	// Not bound to a context: the server must outlive the call and the app.
	cmd := exec.Command(path, "server") //nolint:gosec,noctx // the user's own herdr, kept running after the call
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start herdr: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (localHerdr) home(context.Context) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder: %w", err)
	}
	return home, nil
}

func (localHerdr) release() {}

// runCmd runs cmd and returns its stdout.
func runCmd(cmd *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	exit := -1
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exit = exitErr.ExitCode()
	}
	return nil, herdrFailure(stdout.Bytes(), stderr.Bytes(), exit, err)
}

// procStream is a started command's stdin and stdout.
type procStream struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   io.ReadCloser
}

func startStream(cmd *exec.Cmd) (*procStream, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open herdr stdin: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open herdr stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start herdr: %w", err)
	}
	return &procStream{cmd: cmd, stdin: stdin, out: out}, nil
}

func (p *procStream) Read(b []byte) (int, error) { return p.out.Read(b) } //nolint:wrapcheck // io.Reader contract

func (p *procStream) Write(b []byte) (int, error) { return p.stdin.Write(b) } //nolint:wrapcheck // io.Writer contract

func (p *procStream) Close() error {
	_ = p.stdin.Close()
	_ = p.cmd.Process.Kill()
	go func() { _ = p.cmd.Wait() }()
	return nil
}

// wslHerdr runs the herdr, or program, inside a WSL distribution.
type wslHerdr struct{ distro, program string }

func (h wslHerdr) command(ctx context.Context, args []string) *exec.Cmd {
	full := append([]string{"-d", h.distro, "--", "sh", "-c", programScript, programName(h.program)}, args...)
	cmd := exec.CommandContext(ctx, "wsl.exe", full...) //nolint:gosec // the user's own distribution and herdr arguments
	hideConsole(cmd)
	return cmd
}

func (h wslHerdr) run(ctx context.Context, args ...string) ([]byte, error) {
	done := step(ctx, commandName(programName(h.program), args))
	out, err := runCmd(h.command(ctx, args))
	done(err)
	return out, err
}

func (h wslHerdr) stream(ctx context.Context, args ...string) (io.ReadWriteCloser, error) {
	return startStream(h.command(ctx, args))
}

func (h wslHerdr) startServer(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", h.distro, "--", "sh", "-c", startServerScript) //nolint:gosec // the user's own distribution
	hideConsole(cmd)
	_, err := runCmd(cmd)
	return err
}

func (h wslHerdr) home(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", h.distro, "--", "sh", "-c", `printf %s "$HOME"`) //nolint:gosec // the user's own distribution
	hideConsole(cmd)
	out, err := runCmd(cmd)
	return string(out), err
}

func (wslHerdr) release() {}

// programScript runs the program named by $0 with a PATH that has the
// folders installers use, which a non-login shell lacks.
const programScript = programPath + `exec "$0" "$@"`

// startServerScript starts a herdr server that survives the shell that
// started it.
const startServerScript = programPath + `setsid -f herdr server >/dev/null 2>&1 </dev/null || nohup herdr server >/dev/null 2>&1 </dev/null &`

const programPath = `PATH="$HOME/.local/bin:$HOME/.cargo/bin:$HOME/.local/share/mise/shims:/opt/homebrew/bin:/usr/local/bin:$PATH"; `

// posixQuote quotes s as one word for a POSIX shell and for fish, which a
// remote may run a command in. Quotes and backslashes go outside the single
// quotes, as fish reads \' and \\ inside them as escapes.
func posixQuote(s string) string {
	return "'" + quoteEscapes.Replace(s) + "'"
}

var quoteEscapes = strings.NewReplacer(`'`, `'\''`, `\`, `'\\'`)

// commandLine is the command line that runs program with args on a remote.
func commandLine(program string, args []string) string {
	words := make([]string, 0, 4+len(args))
	words = append(words, "sh", "-c", posixQuote(programScript), posixQuote(program))
	for _, a := range args {
		words = append(words, posixQuote(a))
	}
	return strings.Join(words, " ")
}

// sshHerdr runs the herdr, or program, of a remote over its own SSH
// connection, opened on first use.
type sshHerdr struct {
	remote  remote
	program string
	// credentials reads the remote's password when it signs in with one.
	credentials func(ctx context.Context) (sshCredentials, error)

	mu        sync.Mutex
	client    *ssh.Client
	authLabel string
	closed    bool
	// live is client, readable without waiting for a connection in progress.
	live atomic.Pointer[ssh.Client]
}

// session opens an SSH session, connecting first or again when the connection
// is gone.
func (h *sshHerdr) session(ctx context.Context) (*ssh.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for attempt := 0; ; attempt++ {
		if err := h.connect(ctx); err != nil {
			return nil, err
		}
		s, err := h.client.NewSession()
		if err == nil {
			return s, nil
		}
		_ = h.client.Close()
		h.client = nil
		h.live.Store(nil)
		if attempt > 0 {
			return nil, fmt.Errorf("open session: %w", err)
		}
	}
}

// connect opens the SSH connection when there is none. The caller holds mu.
func (h *sshHerdr) connect(ctx context.Context) error {
	if h.closed {
		return errors.New("herdr host released")
	}
	if h.client != nil {
		return nil
	}
	creds, err := h.credentials(ctx)
	if err != nil {
		return err
	}
	d, err := dialRemote(ctx, h.remote, creds)
	if err != nil {
		return err
	}
	h.client, h.authLabel = d.client, d.authLabel
	h.live.Store(d.client)
	return nil
}

// pty runs command on a pseudo-terminal over the host's connection, which
// saves a terminal its own sign-in. Closing the terminal leaves the
// connection open.
func (h *sshHerdr) pty(ctx context.Context, command string) (*sshPTY, *dialed, error) {
	s, err := h.session(ctx)
	if err != nil {
		return nil, nil, err
	}
	h.mu.Lock()
	d := &dialed{client: h.client, authLabel: h.authLabel}
	h.mu.Unlock()
	done := step(ctx, "open shell")
	pty, err := startPTY(s, command)
	done(err)
	if err != nil {
		return nil, nil, err
	}
	d.elapsed, _ = ping(d.client) // the latency shown until the first keepalive
	return pty, d, nil
}

// sshClient is the host's SSH connection, which the files panel lists over.
func (h *sshHerdr) sshClient(ctx context.Context) (*ssh.Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.connect(ctx); err != nil {
		return nil, err
	}
	return h.client, nil
}

func (h *sshHerdr) run(ctx context.Context, args ...string) ([]byte, error) {
	done := step(ctx, commandName(programName(h.program), args))
	out, err := h.exec(ctx, commandLine(programName(h.program), args))
	done(err)
	return out, err
}

func (h *sshHerdr) exec(ctx context.Context, command string) ([]byte, error) {
	s, err := h.session(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.Close() }()
	return runSession(ctx, s, command)
}

// runSession runs command in s and returns its stdout, ending it with ctx.
func runSession(ctx context.Context, s *ssh.Session, command string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	s.Stdout, s.Stderr = &stdout, &stderr
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-done:
		}
	}()
	err := s.Run(command)
	if err == nil {
		return stdout.Bytes(), nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("run herdr: %w", ctx.Err())
	}
	exit := -1
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		exit = exitErr.ExitStatus()
	}
	return nil, herdrFailure(stdout.Bytes(), stderr.Bytes(), exit, err)
}

func (h *sshHerdr) startServer(ctx context.Context) error {
	_, err := h.exec(ctx, "sh -c "+posixQuote(startServerScript))
	return err
}

func (h *sshHerdr) stream(ctx context.Context, args ...string) (io.ReadWriteCloser, error) {
	s, err := h.session(ctx)
	if err != nil {
		return nil, err
	}
	st := &sshStream{session: s}
	if st.stdin, err = s.StdinPipe(); err == nil {
		st.stdout, err = s.StdoutPipe()
	}
	if err == nil {
		err = s.Start(commandLine(programName(h.program), args))
	}
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("start herdr: %w", err)
	}
	return st, nil
}

func (h *sshHerdr) home(ctx context.Context) (string, error) {
	out, err := h.exec(ctx, `printf %s "$HOME"`)
	return string(out), err
}

func (h *sshHerdr) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.client != nil {
		_ = h.client.Close()
		h.client = nil
		h.live.Store(nil)
	}
}

// sshStream is the stdin and stdout of a command on a remote.
type sshStream struct {
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
}

func (s *sshStream) Read(b []byte) (int, error) { return s.stdout.Read(b) } //nolint:wrapcheck // io.Reader contract

func (s *sshStream) Write(b []byte) (int, error) { return s.stdin.Write(b) } //nolint:wrapcheck // io.Writer contract

func (s *sshStream) Close() error {
	_ = s.stdin.Close()
	_ = s.session.Close()
	return nil
}

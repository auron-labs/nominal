package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"nominal/locales"
	"runtime"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/transfer"
	"github.com/auron-labs/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The room around a terminal's grid, in DIPs.
const (
	terminalPadX = 20
	terminalPadY = 16
)

type paneStatus int

const (
	statusConnecting paneStatus = iota
	statusConnected
	statusFailed
	statusClosed
)

// pane is one terminal of a session's tab: a local shell, or a shell on a
// remote over SSH. Its fields are read and written on the main thread; its
// goroutines report through app.update.
type pane struct {
	id      int
	session *session
	// dir is the folder the terminal starts in.
	dir string
	// localDir is the folder a local shell itself is in, last seen while no
	// command ran in front of it: a command such as ssh may report another
	// machine's folder, which is not this one.
	localDir string
	status   paneStatus
	// failure is why the connection failed or ended, for the status bar.
	failure string
	term    *terminal.Terminal
	// client is the SSH connection of a remote session.
	client    *ssh.Client
	authLabel string
	latency   time.Duration
	// files lists the session's machine for the files panel, made on first use.
	files fileSource
	sftp  *sftp.Client
	// closed is set when the user closed the session, so that a connection
	// finishing later is closed rather than shown.
	closed bool
	cancel context.CancelFunc
	// herdrTerminal is the herdr terminal a pane of a herdr session shows, and
	// herdrPane the herdr pane it belongs to.
	herdrTerminal string
	herdrPane     string
	// herdr is the stream of a connected herdr pane, and mouse the pointer's
	// state over it.
	herdr *herdrConn
	mouse herdrMouse
	// muxID is the tmux or zellij session, or herdr-core terminal, a pane of
	// a multiplexer session attaches to.
	muxID string
	// lost is set while herdr-core recovers the terminal of a herdr-core pane.
	lost bool
	// prefixed is set while herdr's prefix waits for its key.
	prefixed bool
	// command is what runs in front of a local or SSH pane's shell: read from
	// the system locally, and from the shell's OSC 133 markers over SSH.
	command commandRun
	// recon is set while an SSH pane that lost its connection shows its last
	// frame, with term the ended terminal, until it connects again.
	recon *reconnection
	// typeAhead is typed into the terminal once it starts.
	typeAhead string
	// sending counts the pastes whose files are on the way to the pane's system.
	sending int
	// edit is the editor an editor tab's pane shows in place of a terminal;
	// client, files and status are then its connection's.
	edit *editorTab
}

// started takes the pane's new terminal and types its type-ahead into it.
func (p *pane) started(term *terminal.Terminal) {
	p.term, p.status = term, statusConnected
	if p.typeAhead != "" {
		term.Send([]byte(p.typeAhead))
		p.typeAhead = ""
	}
}

func (p *pane) remote() *remote { return p.session.place.remote }

// dirNow is where the pane's shell is: the directory it reported, else the
// one it started in.
func (p *pane) dirNow() string {
	if p.term != nil {
		if dir := p.term.Dir(); dir != "" {
			return dir
		}
	}
	return p.dir
}

// startDir is the folder a new terminal of p's session starts in: for a local
// session, the folder of the local shell itself, so that a directory a program
// such as ssh reported from another machine is not taken for it.
func (p *pane) startDir() string {
	if p.session.place.kind == placeLocal && p.muxID == "" && p.localDir != "" {
		return p.localDir
	}
	return p.dirNow()
}

// start connects the pane in the background.
func (a *app) start(p *pane) {
	if p.edit != nil {
		a.startEditor(p)
		return
	}
	if p.session.kind == kindHerdr {
		a.startHerdrPane(p)
		return
	}
	p.status, p.failure = statusConnecting, ""
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	var (
		local  terminal.Options
		shared *sshHerdr
	)
	if p.remote() == nil {
		local = a.localOptions(p)
	} else if mp := a.mux[muxKey(p.session)]; p.muxID != "" && mp != nil {
		shared, _ = mp.host.(*sshHerdr)
	}
	name := "start terminal"
	if p.remote() != nil {
		name = "connect ssh"
	}
	ctx, finish := a.track(ctx, name)
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("session.start", "ssh")
		var (
			term *terminal.Terminal
			d    *dialed
			err  error
		)
		switch {
		case p.remote() != nil:
			term, d, err = a.connectRemote(ctx, p, shared)
		case p.muxID != "" && p.session.place.kind == placeLocal:
			// Found here, off the main thread: it looks on the disk.
			if local.Command[0], err = findProgram(local.Command[0]); err == nil {
				term, err = terminal.New(a.termOptions(p, local)) //nolint:contextcheck // the notification click runs on the main thread, not under this context
			}
		default:
			term, err = terminal.New(a.termOptions(p, local)) //nolint:contextcheck // the notification click runs on the main thread, not under this context
		}
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the dial's context
			defer finish(err)
			if p.closed {
				if term != nil {
					_ = term.Close()
				}
				return
			}
			label := p.session.place.label()
			if err != nil {
				p.status, p.failure = statusFailed, connectError(err)
				if errors.Is(err, errHerdrMissing) {
					p.failure = locales.MuxMissing(p.session.kind, label)
				}
				if r := p.remote(); r != nil {
					a.remoteErr[r.ID] = p.failure
				}
				log.Printf("connect %s: %v", label, err)
				a.sandboxTrouble(p.remote())
				if p.recon != nil {
					a.connectionLost(p, p.failure, transient(err))
				}
				return
			}
			if p.recon != nil {
				p.recon.stop()
				p.recon = nil
				_ = p.term.Close()
			}
			p.started(term)
			a.startCommandWatch(p)
			if d != nil {
				p.client, p.authLabel, p.latency = d.client, d.authLabel, d.elapsed
				delete(a.remoteErr, p.remote().ID)
				go a.keepalive(p, d.client, term)
			}
		})
	}()
}

// startHerdrPane shows the herdr terminal of p, over the stream of its place's
// herdr.
func (a *app) startHerdrPane(p *pane) {
	pl := p.session.place
	fail := func(reason string) { p.status, p.failure = statusFailed, reason }
	hp := a.herdr[pl.key()]
	switch {
	case p.herdrTerminal == "":
		fail(locales.HerdrNoPane())
		return
	case hp == nil:
		fail(errHerdrNotWatched.Error())
		return
	}
	p.status, p.failure = statusConnecting, ""
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	ctx, finish := a.track(ctx, "attach herdr pane")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("session.start", "herdr")
		conn, err := openHerdrConn(ctx, hp.host, p.herdrTerminal, 80, 24)
		var term *terminal.Terminal
		if err == nil {
			conn.keys = a.herdrKeyInput(p)                                                               //nolint:contextcheck // actions run on the main thread, apart from this dial
			o := a.termOptions(p, terminal.Options{Conn: conn, ResizeByConn: true, NoExitMessage: true}) //nolint:contextcheck // the notification click runs on the main thread, not under this context
			o.OnScroll = conn.scroll
			// herdr has no clear message: the pane's shell clears itself on Ctrl+L,
			// and the next frame shows it.
			o.OnClear = func(terminal.Clear) bool {
				conn.clear()
				return true
			}
			exited := o.OnExit
			o.OnExit = func(code int) {
				exited(code)
				a.update(func() {
					if reason := conn.closedReason(); reason != "" {
						p.failure = reason
					}
				})
			}
			if term, err = terminal.New(o); err == nil {
				conn.setScreen(term)
			} else {
				_ = conn.Close()
			}
		}
		a.update(func() {
			defer finish(err)
			if p.closed {
				if term != nil {
					_ = term.Close()
				}
				return
			}
			if err != nil {
				if errors.Is(err, errHerdrMissing) {
					fail(locales.HerdrMissing(pl.label()))
				} else {
					fail(err.Error())
				}
				log.Printf("herdr pane on %s: %v", pl.label(), err)
				return
			}
			p.herdr = conn
			p.started(term)
		})
	}()
}

// localOptions is how a local or WSL pane starts its shell. It reads the
// shell list, so it runs on the main thread.
func (a *app) localOptions(p *pane) terminal.Options {
	s := p.session
	if s.place.kind == placeWSL {
		command := []string{"wsl.exe", "-d", s.place.distro}
		if p.dir != "" {
			command = append(command, "--cd", p.dir)
		}
		if p.muxID != "" {
			command = append(command, "--", "sh", "-c", programScript)
			command = append(command, a.muxCommand(p)...)
		}
		return terminal.Options{Command: command}
	}
	if p.muxID != "" {
		return terminal.Options{Command: a.muxCommand(p), Dir: expandHome(p.dir)}
	}
	o := terminal.Options{Dir: expandHome(p.dir), ShellIntegration: true, Env: editEnv(p)}
	if sh := a.shellFor(s.kind); sh != nil {
		o.Command = sh.command()
		o.Env = append(o.Env, sh.Env...)
	}
	return o
}

// connectRemote starts the pane's terminal on its remote, over shared's
// connection when it is not nil, else over one of its own.
func (a *app) connectRemote(ctx context.Context, p *pane, shared *sshHerdr) (*terminal.Terminal, *dialed, error) {
	command := remoteStartCommand(p.dir, editHelperScript(p.session.place.label()))
	if p.muxID != "" {
		mux := a.muxCommand(p)
		command = commandLine(mux[0], mux[1:])
	}
	var (
		pty *sshPTY
		d   *dialed
		err error
	)
	if shared != nil {
		pty, d, err = shared.pty(ctx, command)
	} else {
		pty, d, err = a.dialPTY(ctx, *p.remote(), command)
	}
	if err != nil {
		return nil, nil, err
	}
	pty.stdout = newBusyTap(pty.stdout,
		func(busy bool) { a.update(func() { a.setCommand(p, busy, "") }) },   //nolint:contextcheck // runs on the main thread, not under the dial's context
		func(target string) { a.update(func() { a.remoteEdit(p, target) }) }) //nolint:contextcheck // as above
	o := a.termOptions(p, terminal.Options{Conn: pty}) //nolint:contextcheck // the notification click runs on the main thread, not under this context
	if p.muxID == "" {
		a.watchDrop(p, pty, &o) //nolint:contextcheck // the drop is handled on the main thread, not under this context
	}
	term, err := terminal.New(o)
	if err != nil {
		_ = pty.Close()
		return nil, nil, fmt.Errorf("open terminal: %w", err)
	}
	return term, d, nil
}

// watchDrop makes o's terminal show p as reconnecting when its shell ends
// because the connection was lost, rather than by the shell exiting.
func (a *app) watchDrop(p *pane, pty *sshPTY, o *terminal.Options) {
	exited := o.OnExit
	o.OnExit = func(code int) {
		go func() {
			<-pty.ended
			if !pty.dropped() {
				exited(code)
				return
			}
			a.update(func() {
				if !p.closed && p.status == statusConnected && p.client == pty.client {
					a.connectionLost(p, locales.ConnectionDropped(), true)
				}
			})
		}()
	}
	o.OnKey = func(mods ui.Modifiers, key ui.Key) bool {
		if a.lineKey(p, mods, key) {
			return true
		}
		return a.keysWhileLost(p)
	}
}

// dialPTY signs in to r on a connection of its own and runs command there.
func (a *app) dialPTY(ctx context.Context, r remote, command string) (*sshPTY, *dialed, error) {
	d, err := a.dial(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	done := step(ctx, "open shell")
	pty, err := openPTY(d.client, command)
	done(err)
	if err != nil {
		_ = d.client.Close()
		return nil, nil, err
	}
	return pty, d, nil
}

// dial signs in to r on a connection of its own, with its saved password
// when it signs in with one.
func (a *app) dial(ctx context.Context, r remote) (*dialed, error) {
	var creds sshCredentials
	if r.Auth == authPassword {
		done := step(ctx, "read password")
		pw, err := a.store.password(ctx, r.ID)
		done(err)
		if err != nil {
			return nil, err
		}
		creds.password = pw
	}
	return dialRemote(ctx, r, creds)
}

// termOptions adds what every pane's terminal shares to o.
func (a *app) termOptions(p *pane, o terminal.Options) terminal.Options {
	o.Theme, o.DarkTheme = a.termThemes()
	o = a.preferenceOptions(o)
	o.Padding = terminal.Padding{X: terminalPadX, Y: terminalPadY}
	o.OnExit = func(int) {
		a.update(func() {
			if p.status == statusConnected {
				p.status = statusClosed
			}
			p.command = commandRun{} // ended with the shell, not finished
		})
	}
	o.OnTitle = func(string) { a.update(func() {}) } // the tab bar and window title read it each frame
	o.OnDirChange = func(dir string) {
		slog.Debug("terminal reported a directory", "pane", p.id, "backend", p.session.kind, "place", p.session.place.key(), "dir", dir)
	}
	o.OnBell = func() { a.update(func() { a.alert(p) }) }
	o.OnNotify = func(title, body string) { a.update(func() { a.terminalNotify(p, title, body) }) }
	o.ClipboardRead = terminal.ClipboardAsk
	o.OpenLink = func(link string) bool { return a.openLink(p, link) }
	o.OnPaste = func(d transfer.Data) bool { return a.pasteClipboard(p, d) }
	o.OnDrop = func(files []string) bool { return a.dropFiles(p, files) }
	o.OnSearch = func(st terminal.SearchStatus) { a.searchStatus(p, st) }
	o.OnKey = func(mods ui.Modifiers, key ui.Key) bool { return a.lineKey(p, mods, key) }
	return o
}

// lineKey takes Command+Left and Command+Right, which go to the start and end
// of the line as Home and End do.
func (a *app) lineKey(p *pane, mods ui.Modifiers, key ui.Key) bool {
	if mods != ui.Super || p.term == nil {
		return false
	}
	if key == ui.KeyLeft {
		p.term.Send([]byte("\x1b[H"))
		return true
	}
	if key == ui.KeyRight {
		p.term.Send([]byte("\x1b[F"))
		return true
	}
	return false
}

// keepalive measures the connection's latency until the terminal ends, and
// closes a connection that stopped answering.
func (a *app) keepalive(p *pane, client *ssh.Client, term *terminal.Terminal) {
	tick := time.NewTicker(keepaliveInterval)
	defer tick.Stop()
	for {
		select {
		case <-term.Done():
			return
		case <-tick.C:
		}
		rtt, err := ping(client)
		if err != nil {
			_ = client.Close() // the terminal reads EOF and shows it disconnected
			return
		}
		a.update(func() { p.latency = rtt })
	}
}

// close ends the pane and frees what it holds.
func (p *pane) close() {
	p.closed = true
	if p.cancel != nil {
		p.cancel()
	}
	if p.recon != nil {
		p.recon.stop()
	}
	if c := p.sftp; c != nil {
		// Close waits for the server's reply, which a silent connection never sends.
		go func() { _ = c.Close() }()
	}
	if c := p.client; c != nil && p.edit != nil {
		// A terminal's connection ends with it; an editor's has none.
		go func() { _ = c.Close() }()
	}
	if p.term != nil {
		_ = p.term.Close()
	}
}

// openFiles returns the source of the files panel, opening SFTP on the
// pane's connection the first time. It may block, so it runs off the main
// thread; client is read on the main thread by the caller.
func openFiles(client *ssh.Client) (fileSource, *sftp.Client, error) {
	if client == nil {
		return localFiles{}, nil, nil
	}
	c, err := sftp.NewClient(client)
	if err != nil {
		return nil, nil, fmt.Errorf("open SFTP: %w", err)
	}
	return remoteFiles{client: c}, c, nil
}

// windowsShell reports whether a pane's paths are quoted for Windows.
func (p *pane) windowsShell() bool {
	return p.session.place.kind == placeLocal && runtime.GOOS == "windows"
}

// remoteStartCommand is what a remote runs to start the user's login shell in
// dir, or in the account's home for "" and "~", with helper installed as its
// `nominal` command. The remote runs it in the account's shell, which may not
// be POSIX (fish), so sh runs the script. A leading ~ stays unquoted so that
// sh expands it.
func remoteStartCommand(dir, helper string) string {
	cd := ""
	if dir != "" && dir != "~" {
		target := shellQuote(dir, false)
		if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			target = "~/" + shellQuote(rest, false)
		}
		cd = "cd -- " + target + " 2>/dev/null; "
	}
	return "exec sh -c " + posixQuote(installHelper+cd+`exec "${SHELL:-/bin/sh}" -l`) + " sh " + posixQuote(helper)
}

// installHelper writes $1 to ~/.local/bin/nominal, which login profiles put
// on the PATH, unless a program of the user's own is there; it replaces only
// a script an earlier session wrote. The PATH it exports covers the profiles
// that don't.
const installHelper = `b=$HOME/.local/bin
if [ ! -e "$b/nominal" ] || [ "$(sed -n 2p "$b/nominal" 2>/dev/null)" = ` + "'" + helperMarker + "'" + ` ]; then
	mkdir -p "$b" 2>/dev/null && printf '%s' "$1" >"$b/.nominal.$$" 2>/dev/null &&
		chmod 755 "$b/.nominal.$$" && mv -f "$b/.nominal.$$" "$b/nominal" || rm -f "$b/.nominal.$$" 2>/dev/null
fi
case :$PATH: in *:"$b":*) ;; *) PATH=$b:$PATH; export PATH ;; esac
`

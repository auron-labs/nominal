package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"mygo-terminal/locales"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// portsEvery is how many load readings pass between two looks at a remote's
// listening ports, which is about 5 s at the usual load interval.
const portsEvery = 3

// portsScript prints the signed-in user and the TCP ports listening on a
// machine for parseListeners. On Linux ss shows the programs of the user's own
// processes only, unless run as root; on macOS lsof lists everyone's and
// parseListeners keeps the user's. It runs in POSIX sh.
const portsScript = `echo "user $(id -un)"
case "$(uname -s)" in
Linux) ss -Hltnp;;
Darwin) lsof -nP -iTCP -sTCP:LISTEN;;
*) exit 1;;
esac`

// listener is a TCP port one of the user's programs listens on.
type listener struct {
	port    int
	program string
}

// parseListeners reads the output of portsScript. A port that listens on
// IPv4 and IPv6 is one listener.
func parseListeners(out string) []listener {
	var user string
	var found []listener
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		var l listener
		switch {
		case len(f) == 2 && f[0] == "user":
			user = f[1]
			continue
		case len(f) >= 5 && f[0] == "LISTEN": // ss: state, queues, local, peer, users
			_, users, _ := strings.Cut(line, `users:(("`)
			l.program, _, _ = strings.Cut(users, `"`)
			l.port = listenPort(f[3])
		case len(f) >= 3 && f[len(f)-1] == "(LISTEN)": // lsof: command, pid, user, …, address
			if f[2] == user {
				l.program, l.port = f[0], listenPort(f[len(f)-2])
			}
		}
		if l.program != "" && l.port > 0 && !slices.ContainsFunc(found, func(o listener) bool { return o.port == l.port }) {
			found = append(found, l)
		}
	}
	slices.SortFunc(found, func(x, y listener) int { return x.port - y.port })
	return found
}

// listenPort is the port of an address such as 0.0.0.0:80, *:80 or [::]:80.
func listenPort(addr string) int {
	i := strings.LastIndexByte(addr, ':')
	port, err := strconv.Atoi(addr[i+1:])
	if err != nil {
		return 0
	}
	return port
}

// readRemotePorts lists the ports listening on the remote that client
// connects to.
func readRemotePorts(ctx context.Context, client *ssh.Client) ([]listener, error) {
	s, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	defer func() { _ = s.Close() }()
	out, err := runSession(ctx, s, "sh -c "+posixQuote(portsScript))
	if err != nil {
		return nil, err
	}
	return parseListeners(string(out)), nil
}

// samplePorts looks at l's ports, which show in the sidebar.
func (a *app) samplePorts(ctx context.Context, key string, l *placeLoad) {
	readCtx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	ports, err := readRemotePorts(readCtx, l.client)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		// Not reported: the remote may have neither ss nor lsof.
		log.Printf("read the listening ports of %s: %v", key, err)
		return
	}
	a.update(func() {
		if a.loads[key] != l {
			return
		}
		l.ports = ports
		for k, f := range a.forwards {
			if k.place == key && !slices.ContainsFunc(ports, func(o listener) bool { return o.port == k.port }) {
				f.close()
				delete(a.forwards, k)
			}
		}
	})
}

// forwardKey names the forward of one port of a place.
type forwardKey struct {
	place string
	port  int
}

// forward carries connections to 127.0.0.1:local to the same port of a remote.
type forward struct {
	place  place
	client *ssh.Client
	port   int
	local  int
	ln     net.Listener
	ctx    context.Context //nolint:containedctx // ends the forward's connections with it
	cancel context.CancelFunc
}

// startForward listens on this computer's port of the same number, or on a
// free one when that is taken, and serves it until close.
func (a *app) startForward(pl place, client *ssh.Client, port int) (*forward, error) {
	var lc net.ListenConfig
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		ln, err = lc.Listen(ctx, "tcp", "127.0.0.1:0")
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("forward port %d: %w", port, err)
	}
	f := &forward{place: pl, client: client, port: port, local: ln.Addr().(*net.TCPAddr).Port, ln: ln, ctx: ctx, cancel: cancel}
	report := func(err error) { a.update(func() { a.report(err) }) }
	go f.serve(report)
	return f, nil
}

func (f *forward) close() {
	f.cancel()
	_ = f.ln.Close()
}

func (f *forward) serve(report func(error)) {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			if f.ctx.Err() == nil {
				report(fmt.Errorf("forward port %d: %w", f.port, err))
			}
			return
		}
		go f.carry(conn)
	}
}

// carry joins a local connection to the remote's port until either side ends.
func (f *forward) carry(local net.Conn) {
	defer func() { _ = local.Close() }()
	remote, err := f.client.Dial("tcp", "127.0.0.1:"+strconv.Itoa(f.port))
	if err != nil {
		// The browser shows this connection's failure, and a restarting
		// server fails many in a row, so it is only logged.
		log.Printf("forward port %d: %v", f.port, err)
		return
	}
	defer func() { _ = remote.Close() }()
	defer context.AfterFunc(f.ctx, func() { _ = local.Close(); _ = remote.Close() })()
	var wg sync.WaitGroup
	for _, ends := range [][2]net.Conn{{remote, local}, {local, remote}} {
		wg.Go(func() {
			_, _ = io.Copy(ends[0], ends[1])
			if w, ok := ends[0].(interface{ CloseWrite() error }); ok {
				_ = w.CloseWrite()
			}
		})
	}
	wg.Wait()
}

// openPort opens the page of a remote's port in the browser through a
// forward, which it starts if the port has none.
func (a *app) openPort(pl place, port int) {
	key := forwardKey{pl.key(), port}
	f := a.forwards[key]
	if f == nil {
		client, ok := a.loadSource(pl)
		if !ok {
			return
		}
		var err error
		if f, err = a.startForward(pl, client, port); err != nil {
			a.report(err)
			return
		}
		a.forwards[key] = f
	}
	if err := a.openURL(f.url()); err != nil {
		a.report(fmt.Errorf("open %s: %w", f.url(), err))
	}
}

func (f *forward) url() string { return "http://localhost:" + strconv.Itoa(f.local) }

func (a *app) stopForward(key forwardKey) {
	if f := a.forwards[key]; f != nil {
		f.close()
		delete(a.forwards, key)
	}
}

// syncForwards ends the forwards whose connection has ended. It runs with
// each frame.
func (a *app) syncForwards() {
	for key, f := range a.forwards {
		if client, ok := a.loadSource(f.place); !ok || client != f.client {
			a.stopForward(key)
		}
	}
}

// stopForwards ends all forwards.
func (a *app) stopForwards() {
	for key := range a.forwards {
		a.stopForward(key)
	}
}

func openURL(link string) error {
	if err := mygo.Shell.OpenExternal(link); err != nil {
		return fmt.Errorf("open with the system: %w", err)
	}
	return nil
}

// portChips lists the ports a connected place's user programs listen on.
func (a *app) portChips(c *ui.Context, p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil || len(l.ports) == 0 {
		return
	}
	ui.Row(c.Key("ports:"+pl.key())).Shrink(0).Wrap().Gap(4).Padding(0, 8, 6, 8).Children(func() {
		for _, port := range l.ports {
			a.portChip(c, p, pl, port)
		}
	})
}

func (a *app) portChip(c *ui.Context, p *palette, pl place, port listener) {
	key := forwardKey{pl.key(), port.port}
	f := a.forwards[key]
	label, color := ":"+strconv.Itoa(port.port), p.textMuted
	if f != nil {
		color = p.connected
		if f.local != port.port {
			label = locales.PortForwarded(port.port, f.local)
		}
	}
	chip := ui.ButtonBase(c.Key("port:"+pl.key()+":"+strconv.Itoa(port.port))).Height(18).Padding(0, 6).Radius(radiusXs).Border(1, color).Center().Label(label).Tooltip(port.program)
	if chip.Hovered() {
		chip.Background(p.hover)
	}
	chip.PopoverMenu(func(m *ui.Menu) {
		if f == nil {
			return
		}
		if m.Item(locales.CopyAddress()).Chosen() {
			mygo.Clipboard.WriteText("localhost:" + strconv.Itoa(f.local))
		}
		if m.Item(locales.StopForwarding()).Chosen() {
			a.stopForward(key)
		}
	})
	chip.Children(func() {
		ui.Text(c, label).FontSize(textSize(c, 11)).TextColor(color).SingleLine()
	})
	if chip.Clicked() {
		a.openPort(pl, port.port)
	}
}

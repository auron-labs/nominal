package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/auron-labs/mygo"
	"golang.org/x/crypto/ssh"
)

// portsEvery is how many load readings pass between two looks at a place's
// listening ports, which is about 5 s at the usual load interval.
const portsEvery = 3

// portsScript prints the signed-in user, the home folder and the TCP ports
// listening on a machine, then the folder and usage of each of the user's
// programs that listen, for parseListeners. On Linux ss shows the programs of
// the user's own processes only, unless run as root; on macOS lsof lists
// everyone's and parseListeners keeps the user's. It runs in POSIX sh.
const portsScript = `u=$(id -un)
echo "user $u"
echo "home $HOME"
case "$(uname -s)" in
Linux)
out=$(ss -Hltnp)
echo "$out"
pids=$(echo "$out" | grep -o 'pid=[0-9]*' | cut -d= -f2 | sort -u)
for p in $pids; do echo "cwd $p $(readlink /proc/$p/cwd)"; done;;
Darwin)
out=$(lsof +c 0 -nP -iTCP -sTCP:LISTEN)
echo "$out"
pids=$(echo "$out" | awk -v u="$u" '$(NF-7)==u{print $(NF-8)}' | sort -u)
[ -n "$pids" ] && lsof -a -d cwd -Fn -p "$(echo $pids | tr ' ' ,)" | sed -n 's/^p/cwdpid /p; s/^n/cwdpath /p';;
*) exit 1;;
esac
[ -n "$pids" ] && ps -o pid= -o %cpu= -o rss= -o etime= -o command= -p "$(echo $pids | tr ' ' ,)" | sed 's/^ */proc /'
true`

// listener is a TCP port one of the user's programs listens on.
type listener struct {
	port    int
	program string
	pid     int
	// lan is set when the port is open beyond this machine, not just on its
	// loopback address.
	lan bool
	// cwd is the program's folder, and command its command line.
	cwd, command string
	// cpu is its CPU use in percent of one core, rss its memory in bytes and
	// uptime how long it has run, when known.
	cpu    float64
	rss    uint64
	uptime time.Duration
}

// background reports whether the listener belongs to an app or a service of
// the system rather than one the user started in a folder: those run in /.
func (l listener) background() bool { return l.cwd == "/" }

// portsReading is one look at a machine's listening ports.
type portsReading struct {
	home      string
	listeners []listener
}

// parseListeners reads the output of portsScript. A port that listens on
// IPv4 and IPv6 is one listener.
func parseListeners(out string) portsReading {
	var r portsReading
	var user string
	cwds := map[int]string{}
	type usage struct {
		cpu     float64
		rss     uint64
		uptime  time.Duration
		command string
	}
	procs := map[int]usage{}
	lastPid := 0
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		var l listener
		var addr string
		switch {
		case len(f) == 0:
			continue
		case len(f) >= 10 && f[len(f)-1] == "(LISTEN)": // lsof: command, pid, user, fd, type, device, size, node, address
			n := len(f)
			if f[n-8] != user {
				continue
			}
			l.program = strings.Join(f[:n-9], " ")
			l.pid, _ = strconv.Atoi(f[n-9])
			addr = f[n-2]
		case len(f) >= 5 && f[0] == "LISTEN": // ss: state, queues, local, peer, users
			_, users, _ := strings.Cut(line, `users:(("`)
			var rest string
			l.program, rest, _ = strings.Cut(users, `"`)
			if _, pid, ok := strings.Cut(rest, "pid="); ok {
				l.pid, _ = strconv.Atoi(strings.FieldsFunc(pid, func(r rune) bool { return r < '0' || r > '9' })[0])
			}
			addr = f[3]
		case len(f) == 2 && f[0] == "user":
			user = f[1]
			continue
		case f[0] == "home":
			r.home = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "home"))
			continue
		case len(f) >= 3 && f[0] == "cwd":
			pid, _ := strconv.Atoi(f[1])
			cwds[pid] = strings.Join(f[2:], " ")
			continue
		case len(f) == 2 && f[0] == "cwdpid":
			lastPid, _ = strconv.Atoi(f[1])
			continue
		case len(f) >= 2 && f[0] == "cwdpath":
			cwds[lastPid] = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "cwdpath"))
			continue
		case len(f) >= 6 && f[0] == "proc":
			pid, _ := strconv.Atoi(f[1])
			cpu, _ := strconv.ParseFloat(f[2], 64)
			rss, _ := strconv.ParseUint(f[3], 10, 64)
			procs[pid] = usage{cpu: cpu, rss: rss * 1024, uptime: parseElapsed(f[4]), command: strings.Join(f[5:], " ")}
			continue
		default:
			continue
		}
		l.port = listenPort(addr)
		l.lan = !loopback(addr)
		if l.program == "" || l.port <= 0 {
			continue
		}
		if i := slices.IndexFunc(r.listeners, func(o listener) bool { return o.port == l.port }); i >= 0 {
			r.listeners[i].lan = r.listeners[i].lan || l.lan
			continue
		}
		r.listeners = append(r.listeners, l)
	}
	for i := range r.listeners {
		l := &r.listeners[i]
		l.cwd = cwds[l.pid]
		if u, ok := procs[l.pid]; ok {
			l.cpu, l.rss, l.uptime, l.command = u.cpu, u.rss, u.uptime, u.command
		}
	}
	slices.SortFunc(r.listeners, func(x, y listener) int { return x.port - y.port })
	return r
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

// loopback reports whether a listening address only takes connections from
// the machine itself.
func loopback(addr string) bool {
	host := addr[:max(strings.LastIndexByte(addr, ':'), 0)]
	host = strings.Trim(host, "[]")
	if i := strings.IndexByte(host, '%'); i >= 0 { // ss writes 127.0.0.1%lo
		host = host[:i]
	}
	return host == "localhost" || strings.HasPrefix(host, "127.") || host == "::1"
}

// parseElapsed reads ps's etime, [[dd-]hh:]mm:ss.
func parseElapsed(s string) time.Duration {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		days, _ = strconv.Atoi(d)
		s = rest
	}
	var secs int
	for part := range strings.SplitSeq(s, ":") {
		n, _ := strconv.Atoi(part)
		secs = secs*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(secs)*time.Second
}

// readPorts lists the ports listening at the place run runs at.
func readPorts(ctx context.Context, run toolRunner) (portsReading, error) {
	out, err := run(ctx, "", "sh", "-c", portsScript)
	if err != nil {
		return portsReading{}, err
	}
	return parseListeners(string(out)), nil
}

// samplePorts looks at l's ports, which show in the status bar and the ports
// panel.
func (a *app) samplePorts(ctx context.Context, key string, l *placeLoad) {
	readCtx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	r, err := readPorts(readCtx, l.run)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		// Not reported: the place may have neither ss nor lsof.
		log.Printf("read the listening ports of %s: %v", key, err)
		return
	}
	a.update(func() {
		if a.loads[key] != l {
			return
		}
		l.ports, l.home, l.portsRead = r.listeners, r.home, true
		for k, f := range a.forwards {
			if k.place == key && !slices.ContainsFunc(r.listeners, func(o listener) bool { return o.port == k.port }) {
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

// openPort opens the page of a port in the browser: on this computer, and in
// WSL which shares its localhost, directly, and of a remote through a forward,
// which it starts if the port has none.
func (a *app) openPort(pl place, port int) {
	if pl.kind != placeRemote {
		link := "http://localhost:" + strconv.Itoa(port)
		if err := a.openURL(link); err != nil {
			a.report(fmt.Errorf("open %s: %w", link, err))
		}
		return
	}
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
		a.changed()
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
		a.changed()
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

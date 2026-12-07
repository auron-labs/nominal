package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"mygo-terminal/locales"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/crypto/ssh"
)

const (
	loadInterval = 2 * time.Second
	loadTimeout  = 5 * time.Second
	// loadSamples is how many CPU readings the sparkline keeps.
	loadSamples = 10
	// The load, in percent, from which the meters warn; the CPU and memory
	// meters turn red from loadDanger.
	cpuWarn    = 75
	memoryWarn = 80
	loadDanger = 90
)

// loadScript prints a machine's load for parseReading, on Linux from /proc and
// on macOS from sysctl, ps and vm_stat. It runs in POSIX sh.
const loadScript = `case "$(uname -s)" in
Linux)
echo "cores $(grep -c '^processor' /proc/cpuinfo)"
cat /proc/stat /proc/meminfo
echo "loadavg $(cat /proc/loadavg)"
echo "uptime $(cat /proc/uptime)"
;;
Darwin)
echo "cores $(sysctl -n hw.ncpu)"
echo "memsize $(sysctl -n hw.memsize)"
echo "loadavg $(sysctl -n vm.loadavg)"
echo "boottime $(sysctl -n kern.boottime)"
echo "now $(date +%s)"
echo "cpupct $(ps -A -o %cpu | awk 'NR>1{s+=$1} END{print s+0}')"
vm_stat
;;
*) exit 1;;
esac`

// reading is one look at a machine's load.
type reading struct {
	// busy and total are the CPU ticks since boot, as Linux and Windows count
	// them; pct is the CPU percentage macOS reports, when hasPct.
	busy, total uint64
	pct         float64
	hasPct      bool

	cores             int
	load              [3]float64
	hasLoad           bool
	memUsed, memTotal uint64
	uptime            time.Duration
}

// parseReading reads the output of loadScript, which on Linux holds /proc/stat
// and /proc/meminfo as they are.
func parseReading(out string) (reading, error) {
	var r reading
	var boot, clock int64
	var pageSize, memSize, memAvailable uint64
	pages := map[string]uint64{}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		key, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch {
		case key == "cpu":
			f := numbers(rest)
			if len(f) >= 4 {
				for _, v := range f[:min(len(f), 8)] {
					r.total += uint64(v)
				}
				r.busy = r.total - uint64(f[3]) - uint64(at(f, 4))
			}
		case key == "cores":
			r.cores, _ = strconv.Atoi(rest)
		case key == "cpupct":
			r.pct, _ = strconv.ParseFloat(rest, 64)
			r.hasPct = true
		case key == "MemTotal:":
			r.memTotal = uint64(at(numbers(rest), 0)) * 1024
		case key == "MemAvailable:":
			memAvailable = uint64(at(numbers(rest), 0)) * 1024
		case key == "memsize":
			memSize, _ = strconv.ParseUint(rest, 10, 64)
		case key == "loadavg":
			if f := numbers(strings.NewReplacer("{", " ", "}", " ").Replace(rest)); len(f) >= 3 {
				copy(r.load[:], f)
				r.hasLoad = true
			}
		case key == "uptime":
			r.uptime = time.Duration(at(numbers(rest), 0) * float64(time.Second))
		case key == "boottime":
			_, after, _ := strings.Cut(rest, "sec =")
			boot = int64(at(numbers(strings.ReplaceAll(after, ",", " ")), 0))
		case key == "now":
			clock, _ = strconv.ParseInt(rest, 10, 64)
		case strings.HasPrefix(line, "Mach Virtual Memory"):
			_, after, _ := strings.Cut(line, "page size of ")
			pageSize, _ = strconv.ParseUint(strings.Fields(after + " ")[0], 10, 64)
		case key == "Pages":
			name, count, _ := strings.Cut(rest, ":")
			pages[name], _ = strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(count), "."), 10, 64)
		}
	}
	if memSize > 0 { // macOS
		r.memTotal = memSize
		free := (pages["free"] + pages["inactive"] + pages["speculative"]) * pageSize
		memAvailable = min(free, memSize)
		if boot > 0 && clock >= boot {
			r.uptime = time.Duration(clock-boot) * time.Second
		}
	}
	if r.memTotal == 0 || r.total == 0 && !r.hasPct {
		return reading{}, fmt.Errorf("unrecognised load output %q", strings.TrimSpace(out))
	}
	r.memUsed = r.memTotal - min(memAvailable, r.memTotal)
	return r, nil
}

// numbers are the numeric fields of s, skipping words such as "kB".
func numbers(s string) []float64 {
	var out []float64
	for _, f := range strings.Fields(s) {
		if v, err := strconv.ParseFloat(f, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func at(f []float64, i int) float64 {
	if i < len(f) {
		return f[i]
	}
	return 0
}

// cpuPercent is the CPU busy between prev and cur, or false when they are
// too close to tell.
func cpuPercent(prev, cur reading) (float64, bool) {
	if cur.hasPct {
		return min(max(cur.pct/float64(max(cur.cores, 1)), 0), 100), true
	}
	if prev.total == 0 || cur.total <= prev.total || cur.busy < prev.busy {
		return 0, false
	}
	return 100 * float64(cur.busy-prev.busy) / float64(cur.total-prev.total), true
}

// placeLoad is what the status bar shows of a place's load and ports, and
// the sampling that feeds it.
type placeLoad struct {
	// client is the SSH connection a remote is sampled over.
	client *ssh.Client
	cancel context.CancelFunc
	// cpu holds the last readings, oldest first.
	cpu  []float64
	last reading
	have bool
	// run runs programs at the place, for its ports.
	run toolRunner
	// ports are the TCP ports the user's programs listen on, by number, once
	// portsRead; home is the place's home folder they were read with.
	ports     []listener
	home      string
	portsRead bool
	// poke asks for the ports to be read again now.
	poke chan struct{}
	// failed is set when reading failed: the place shows no meter until its
	// connection changes.
	failed bool
}

func (l *placeLoad) push(r reading) {
	if pct, ok := cpuPercent(l.last, r); ok {
		l.cpu = append(l.cpu, pct)
		if len(l.cpu) > loadSamples {
			l.cpu = l.cpu[1:]
		}
	}
	l.last, l.have = r, true
}

func (l *placeLoad) memoryPercent() float64 {
	return 100 * float64(l.last.memUsed) / float64(l.last.memTotal)
}

// tooltip describes the latest reading.
func (l *placeLoad) tooltip() string {
	r := l.last
	lines := []string{locales.LoadCores(r.cores)}
	if r.hasLoad {
		lines = append(lines, locales.LoadAverage(loadFigure(r.load[0], 2), loadFigure(r.load[1], 2), loadFigure(r.load[2], 2)))
	}
	const gb = 1 << 30
	lines = append(lines, locales.LoadMemory(loadFigure(float64(r.memUsed)/gb, 1), loadFigure(float64(r.memTotal)/gb, 1)))
	return strings.Join(append(lines, uptimeText(r.uptime)), "\n")
}

func loadFigure(v float64, digits int) string { return strconv.FormatFloat(v, 'f', digits, 64) }

func uptimeText(d time.Duration) string {
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return locales.LoadUptimeDays(days, hours)
	case hours > 0:
		return locales.LoadUptimeHours(hours, minutes)
	}
	return locales.LoadUptimeMinutes(minutes)
}

// loadSource says whether pl can be sampled now, and over which SSH
// connection. It never connects: a remote is sampled only while one of its
// sessions holds a live connection.
func (a *app) loadSource(pl place) (*ssh.Client, bool) {
	switch pl.kind {
	case placeLocal:
		return nil, true
	case placeWSL:
		return nil, a.placeStatus(pl) == statusConnected
	case placeRemote:
	}
	for _, s := range a.sessions {
		if s.place.key() != pl.key() {
			continue
		}
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.client != nil && p.status == statusConnected {
					return p.client, true
				}
			}
		}
	}
	if hp := a.herdr[pl.key()]; hp != nil {
		if h, ok := hp.host.(*sshHerdr); ok {
			if c := h.live.Load(); c != nil {
				return c, true
			}
		}
	}
	return nil, false
}

// syncLoads starts sampling the place of the shown session, and while the
// ports panel is open every place with a session, when they are connected,
// and stops it for the others. It runs with each frame.
func (a *app) syncLoads() {
	a.syncForwards()
	shown := map[string]place{}
	if s := a.shownSession(); s != nil {
		shown[s.place.key()] = s.place
	}
	if a.portsOpen {
		for _, s := range a.sessions {
			shown[s.place.key()] = s.place
		}
	}
	for key, l := range a.loads {
		if _, ok := shown[key]; !ok {
			l.cancel()
			delete(a.loads, key)
		}
	}
	for key, pl := range shown {
		client, ok := a.loadSource(pl)
		l := a.loads[key]
		if l != nil && ok && l.client == client {
			continue
		}
		if l != nil {
			l.cancel()
			delete(a.loads, key)
		}
		if !ok {
			continue
		}
		run, _ := a.toolsAt(pl)
		ctx, cancel := context.WithCancel(context.Background())
		l = &placeLoad{client: client, run: run, cancel: cancel, poke: make(chan struct{}, 1)}
		a.loads[key] = l
		go a.sampleLoad(ctx, key, l, pl)
	}
}

// stopLoads ends all sampling.
func (a *app) stopLoads() {
	for key, l := range a.loads {
		l.cancel()
		delete(a.loads, key)
	}
}

// sampleLoad reads pl's load every loadEvery until ctx ends or a reading
// fails. The period differs by up to a quarter between places so that they do
// not read together.
func (a *app) sampleLoad(ctx context.Context, key string, l *placeLoad, pl place) {
	defer errorreport.RecoverAndRepanicWithTags("load.sample", "load")
	read := a.loadReader(pl, l.client)
	readings := 0
	tick := time.NewTicker(time.Duration(float64(a.loadEvery) * (0.75 + rand.Float64()/2))) //nolint:gosec // spreads timers, not a secret
	defer tick.Stop()
	for {
		readCtx, cancel := context.WithTimeout(ctx, loadTimeout)
		r, err := read(readCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Not reported: an unknown system or a missing command is not
			// something the user can act on.
			log.Printf("read the load of %s: %v", key, err)
			a.update(func() {
				if a.loads[key] == l {
					l.failed = true
				}
			})
			return
		}
		a.update(func() {
			if a.loads[key] == l {
				l.push(r)
			}
		})
		if l.run != nil && readings%portsEvery == 0 {
			a.samplePorts(ctx, key, l)
		}
		readings++
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-l.poke:
			readings = 0
		}
	}
}

func (a *app) loadReader(pl place, client *ssh.Client) func(context.Context) (reading, error) {
	switch pl.kind {
	case placeWSL:
		return func(ctx context.Context) (reading, error) { return readWSLLoad(ctx, pl.distro) }
	case placeRemote:
		return func(ctx context.Context) (reading, error) { return readRemoteLoad(ctx, client) }
	case placeLocal:
	}
	return readLocalLoad
}

func readWSLLoad(ctx context.Context, distro string) (reading, error) {
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "--", "sh", "-c", loadScript) //nolint:gosec // the user's own distribution
	hideConsole(cmd)
	out, err := runCmd(cmd)
	if err != nil {
		return reading{}, err
	}
	return parseReading(string(out))
}

// readRemoteLoad runs the script over client, which a shell session of the
// remote already holds. The command line goes through sh as the remote's own
// shell may not be POSIX.
func readRemoteLoad(ctx context.Context, client *ssh.Client) (reading, error) {
	s, err := client.NewSession()
	if err != nil {
		return reading{}, fmt.Errorf("open session: %w", err)
	}
	defer func() { _ = s.Close() }()
	out, err := runSession(ctx, s, "sh -c "+posixQuote(loadScript))
	if err != nil {
		return reading{}, err
	}
	return parseReading(string(out))
}

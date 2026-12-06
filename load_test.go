package main

import (
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo/ui"
)

const linuxLoad = `cores 8
cpu  100 0 50 800 50 0 0 0 0 0
cpu0 50 0 25 400 25 0 0 0 0 0
MemTotal:       16384000 kB
MemFree:         1000000 kB
MemAvailable:    4096000 kB
loadavg 0.52 0.48 0.40 1/234 5678
uptime 93784.50 700000.00
`

const macLoad = `cores 10
memsize 17179869184
loadavg { 1.20 1.30 1.40 }
boottime { sec = 1700000000, usec = 0 } Tue Nov 14 22:13:20 2023
now 1700003600
cpupct 250.0
Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               1000.
Pages active:                            50000.
Pages inactive:                           2000.
Pages speculative:                         500.
`

func TestParseLinuxLoad(t *testing.T) {
	r, err := parseReading(linuxLoad)
	if err != nil {
		t.Fatal(err)
	}
	if r.total != 1000 || r.busy != 150 || r.cores != 8 {
		t.Errorf("cpu: busy %d of %d on %d cores", r.busy, r.total, r.cores)
	}
	if r.memTotal != 16384000*1024 || r.memUsed != (16384000-4096000)*1024 {
		t.Errorf("memory: %d of %d", r.memUsed, r.memTotal)
	}
	if !r.hasLoad || r.load != [3]float64{0.52, 0.48, 0.40} || r.uptime != 93784500*time.Millisecond {
		t.Errorf("load %v, uptime %v", r.load, r.uptime)
	}
}

func TestParseMacLoad(t *testing.T) {
	r, err := parseReading(macLoad)
	if err != nil {
		t.Fatal(err)
	}
	if r.memTotal != 17179869184 || r.memUsed != 17179869184-3500*16384 {
		t.Errorf("memory: %d of %d", r.memUsed, r.memTotal)
	}
	if !r.hasLoad || r.load != [3]float64{1.2, 1.3, 1.4} || r.uptime != time.Hour {
		t.Errorf("load %v, uptime %v", r.load, r.uptime)
	}
	// 250 % of one core's time is a quarter of ten cores.
	if pct, ok := cpuPercent(reading{}, r); !ok || pct != 25 {
		t.Errorf("cpu = %v, %v", pct, ok)
	}
}

func TestParseLoadRejectsOtherOutput(t *testing.T) {
	if _, err := parseReading("sh: 1: sysctl: not found\n"); err == nil {
		t.Fatal("unrecognised output was accepted")
	}
}

func TestCPUPercentIsTheBusyShareBetweenReadings(t *testing.T) {
	prev := reading{busy: 150, total: 1000}
	if pct, ok := cpuPercent(prev, reading{busy: 250, total: 1200}); !ok || pct != 50 {
		t.Errorf("cpu = %v, %v", pct, ok)
	}
	if _, ok := cpuPercent(reading{}, prev); ok {
		t.Error("a first reading has no percentage")
	}
	if _, ok := cpuPercent(prev, prev); ok {
		t.Error("equal readings have no percentage")
	}
}

func TestSparklineKeepsTheLastSamples(t *testing.T) {
	var l placeLoad
	for i := range 40 {
		l.push(reading{busy: uint64(i * 50), total: uint64(i * 100), memTotal: 1})
	}
	if len(l.cpu) != loadSamples {
		t.Fatalf("%d samples", len(l.cpu))
	}
}

// remoteLoadApp opens an SSH session on a server that prints linuxLoad, with
// load read every 20 ms.
func remoteLoadApp(t *testing.T) (*app, *ui.Tester, sshServer, place) {
	t.Helper()
	a, tt := newTestApp(t)
	a.loadEvery = 20 * time.Millisecond
	a.retryBase = time.Hour
	server := startSSHServer(t, "hunter2")
	r := addSavedRemote(t, a, server, "")
	pl := place{kind: placeRemote, remote: &r}
	a.openSession(pl, kindSSH, "~")
	p := a.activePane()
	t.Cleanup(a.closeAll)
	waitFor(t, tt, func() bool { return p.status == statusConnected })
	waitFor(t, tt, func() bool { l := a.loads[pl.key()]; return l != nil && l.have })
	return a, tt, server, pl
}

func TestRemoteLoadIsSampledOverItsConnectionUntilItDrops(t *testing.T) {
	a, tt, server, pl := remoteLoadApp(t)
	l := a.loads[pl.key()]
	if got := l.memoryPercent(); got != 75 {
		t.Errorf("memory = %v %%", got)
	}
	if tip := l.tooltip(); !strings.Contains(tip, "8 cores") || !strings.Contains(tip, "Load 0.52, 0.48, 0.40") {
		t.Errorf("tooltip = %q", tip)
	}
	accepted, _ := server.stats()
	seen := server.execs()
	waitFor(t, tt, func() bool { return server.execs() >= seen+2 })
	if again, _ := server.stats(); again != accepted {
		t.Errorf("sampling opened a connection: %d accepted, was %d", again, accepted)
	}
	// Disconnecting stops it, and it does not start again by itself.
	server.drop()
	waitFor(t, tt, func() bool { return a.loads[pl.key()] == nil })
	stopped := server.execs()
	time.Sleep(200 * time.Millisecond)
	tt.Frame()
	if server.execs() != stopped || a.loads[pl.key()] != nil {
		t.Error("a disconnected remote is still sampled")
	}
}

func TestRemoteWithoutConnectionIsNotSampled(t *testing.T) {
	a, tt := newTestApp(t)
	a.loadEvery = 20 * time.Millisecond
	server := startSSHServer(t, "hunter2")
	r := addSavedRemote(t, a, server, "")
	before, _ := server.stats()
	a.sessions = append(a.sessions, &session{id: 1, place: place{kind: placeRemote, remote: &r}})
	for range 10 {
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}
	if len(a.loads) != 0 {
		t.Fatalf("sampling %v", a.loads)
	}
	if accepted, _ := server.stats(); accepted != before || server.execs() != 0 {
		t.Fatalf("connected to sample: %d connections, was %d, and %d commands", accepted, before, server.execs())
	}
}

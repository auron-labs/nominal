package main

import (
	"mygo-terminal/locales"
	"slices"
	"testing"
	"time"
)

func (f *fakeTools) ran(argv ...string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.calls, func(c []string) bool { return slices.Equal(c, argv) })
}

const pitchforkOutput = `config /home/dev/shop/pitchfork.toml
[
  {"id": "shop/api", "namespace": "shop", "name": "api", "pid": 41, "status": "running", "disabled": false, "error": null, "port": [3773]},
  {"id": "shop/native", "namespace": "shop", "name": "native", "pid": null, "status": "errored", "disabled": false, "error": "exit code 1", "port": [8081]}
]

@@daemons
[{"id": "global/sync", "run": "unison"}, {"id": "shop/api", "run": "bun run dev:api"}, {"id": "shop/native", "run": "pnpm start"}]
`

func TestParsePitchforkProject(t *testing.T) {
	p, found, err := parsePitchfork(pitchforkOutput)
	if err != nil || !found {
		t.Fatalf("found %v, %v", found, err)
	}
	if p.dir() != "/home/dev/shop" || p.namespace() != "shop" || len(p.daemons) != 2 {
		t.Fatalf("project %+v", p)
	}
	if p.daemons[0].run != "bun run dev:api" || p.daemons[1].state() != daemonErrored || *p.daemons[1].Error != "exit code 1" {
		t.Fatalf("daemons %+v", p.daemons)
	}
	if n, failed := p.running(); n != 1 || !failed {
		t.Errorf("running %d, failed %v", n, failed)
	}
	if _, found, err := parsePitchfork(""); found || err != nil {
		t.Errorf("no config: found %v, %v", found, err)
	}
}

func TestPitchforkPanelStartsADaemon(t *testing.T) {
	a, tt := newTestApp(t)
	f := &fakeTools{out: map[string]string{
		"pitchfork-project": pitchforkOutput,
		"ps":                "41 02:03:04\n",
		"pitchfork":         "[]",
	}}
	withTools(a, f)
	a.openSession(place{kind: placeLocal}, "", "/home/dev/shop")
	waitFor(t, tt, func() bool { return a.pitchfork.ok })
	if a.pitchfork.data.daemons[0].uptime != 2*time.Hour+3*time.Minute+4*time.Second {
		t.Errorf("uptime %v", a.pitchfork.data.daemons[0].uptime)
	}
	click(t, tt, locales.Pitchfork())
	if !a.pitchforkOpen || a.pitchforkUI.selected != "shop/native" {
		t.Fatalf("open %v, logs of %q", a.pitchforkOpen, a.pitchforkUI.selected)
	}
	click(t, tt, locales.PitchforkStart())
	waitFor(t, tt, func() bool { return f.ran("pitchfork", "start", "shop/native") })
	waitFor(t, tt, func() bool { return f.ran("pitchfork", "logs", "shop/native", "-n", "200", "--json", "--no-pager") })
}

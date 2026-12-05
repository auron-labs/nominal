package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{
		{"0.9.5", "0.9.5", false},
		{"0.9.5", "0.10.0", true},
		{"0.10.0", "0.9.5", false},
		{"0.8.4", "v0.9.2", true},
		{"1.0", "1.0.1", true},
		{"0.9.5-rc1", "0.9.5", false},
	} {
		if got := versionLess(c.a, c.b); got != c.less {
			t.Errorf("versionLess(%q, %q) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

// setupHost is a remote whose herdr is at version, or not installed when it is
// empty. Its installer installs installs.
type setupHost struct {
	mu       sync.Mutex
	version  string
	installs string
	execs    []string
	released int
}

func (h *setupHost) run(_ context.Context, args ...string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case len(args) == 0:
	case args[0] == "--version" && h.version != "":
		return []byte("herdr " + h.version + "\n"), nil
	case args[0] == "--version":
		return nil, errHerdrMissing
	case args[0] == "update":
		h.version = h.installs
		return nil, nil
	}
	return nil, errors.New("unexpected run")
}

func (h *setupHost) exec(_ context.Context, command string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.execs = append(h.execs, command)
	h.version = h.installs
	return nil, nil
}

func (h *setupHost) stream(context.Context, ...string) (io.ReadWriteCloser, error) {
	return nil, errors.New("no stream")
}
func (h *setupHost) startServer(context.Context) error    { return nil }
func (h *setupHost) home(context.Context) (string, error) { return "/home/dev", nil }
func (h *setupHost) release() {
	h.mu.Lock()
	h.released++
	h.mu.Unlock()
}

// herdrSetupFixture opens Settings → herdr over three remotes with herdr on: up
// to date, behind the latest release, and without herdr.
func herdrSetupFixture(t *testing.T) (a *app, waitChecked func(), hosts map[int64]*setupHost) {
	t.Helper()
	a, tt := newTestApp(t)
	hosts = map[int64]*setupHost{
		1: {version: "0.9.5"},
		2: {version: "0.8.4", installs: "0.9.5"},
		3: {installs: "0.9.5"},
	}
	for i, name := range []string{"api-01", "worker-01", "home-nas"} {
		a.remotes = append(a.remotes, remote{ID: int64(i + 1), Name: name, Host: name + ".example", Port: 22, User: "ops", Herdr: true})
	}
	a.herdrHosts = func(pl place) herdrHost { return hosts[pl.remote.ID] }
	a.herdrSetup.latest, a.herdrSetup.latestFetched = "0.9.5", true
	a.openSettings(pageHerdr)
	waitChecked = func() {
		waitFor(t, tt, func() bool {
			for id := range hosts {
				if st := a.herdrSetup.remotes[id]; st == nil || st.work != workNone {
					return false
				}
			}
			return true
		})
	}
	return a, waitChecked, hosts
}

func TestHerdrRemotesAreChecked(t *testing.T) {
	a, waitChecked, hosts := herdrSetupFixture(t)
	waitChecked()
	for id, want := range map[int64]herdrStatus{1: statusReady, 2: statusUpdate, 3: statusMissing} {
		if got := a.herdrSetup.remotes[id].status(a.herdrSetup.latest); got != want {
			t.Errorf("remote %d status = %v, want %v", id, got, want)
		}
	}
	for id, h := range hosts {
		if h.released != 1 {
			t.Errorf("remote %d host released %d times, want 1", id, h.released)
		}
	}
	a.showSettingsPage(pageGeneral)
	a.showSettingsPage(pageHerdr)
	waitChecked()
	if hosts[1].released != 1 {
		t.Errorf("reopening the page checked again within the cache age")
	}
}

func TestInstallAndUpdateRemoteHerdr(t *testing.T) {
	a, waitChecked, hosts := herdrSetupFixture(t)
	waitChecked()
	a.installRemoteHerdr(a.remotes[2])
	a.updateRemoteHerdr(a.remotes[1])
	waitChecked()
	if len(hosts[3].execs) != 1 || hosts[3].execs[0] != unixInstall {
		t.Errorf("installer ran %q, want %q", hosts[3].execs, unixInstall)
	}
	for _, id := range []int64{2, 3} {
		if got := a.herdrSetup.remotes[id].status(a.herdrSetup.latest); got != statusReady {
			t.Errorf("remote %d status after the change = %v, want ready", id, got)
		}
	}
}

func TestChooseHerdrPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in herdr is a shell script")
	}
	a, tt := newTestApp(t)
	script := filepath.Join(t.TempDir(), "herdr")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho herdr 1.2.3\n"), 0o755); err != nil { //nolint:gosec // an executable stand-in
		t.Fatal(err)
	}
	a.setHerdrPath(script)
	waitFor(t, tt, func() bool { return a.herdrSetup.local.version == "1.2.3" })
	if got := a.prefs.Get().HerdrPath; got != script || a.herdrSetup.local.found != foundSetting {
		t.Fatalf("path %q, found %v", got, a.herdrSetup.local.found)
	}
	a.setHerdrPath("")
	waitFor(t, tt, func() bool { return a.herdrSetup.local.found != foundSetting })
	if a.prefs.Get().HerdrPath != "" {
		t.Error("Automatic kept the chosen path")
	}
}

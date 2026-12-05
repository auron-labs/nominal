package main

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/auron-labs/mygo"
)

type fakeUpdater struct {
	found *mygo.Update
	err   error
}

func (fakeUpdater) Enabled() bool { return true }
func (f fakeUpdater) Check(context.Context) (*mygo.Update, error) {
	return f.found, f.err
}

func TestAboutWithoutUpdatesShowsNoUpdateControls(t *testing.T) {
	a, tt := newTestApp(t)
	a.openSettings(pageAbout)
	tt.Frame()
	if !tt.HasText("Release notes") {
		t.Fatal("About lists no help links")
	}
	for _, text := range []string{"Check for updates", "Install and restart"} {
		if tt.HasText(text) {
			t.Fatalf("About offers %q while updates are off", text)
		}
	}
}

func TestIssueURLCarriesVersionAndSystem(t *testing.T) {
	u, err := url.Parse(issueURL("0.1.0", "Ubuntu 24.04 x64"))
	if err != nil {
		t.Fatal(err)
	}
	body := u.Query().Get("body")
	if !strings.HasPrefix(u.String(), repoURL+"/issues/new?") || !strings.Contains(body, "Version: 0.1.0\n") || !strings.Contains(body, "OS: Ubuntu 24.04 x64\n") {
		t.Fatalf("issue URL %q, body %q", u, body)
	}
}

func TestUpdateCheckFindsUpdate(t *testing.T) {
	a, tt := newTestApp(t)
	a.updater = fakeUpdater{found: &mygo.Update{Version: "0.2.0"}}
	a.openSettings(pageAbout)
	a.checkForUpdates(true)
	if !a.about.checking {
		t.Fatal("the check did not start")
	}
	waitFor(t, tt, func() bool { return !a.about.checking })
	if a.about.available == nil || a.about.available.Version != "0.2.0" {
		t.Fatalf("available = %v", a.about.available)
	}
	if time.Since(time.Unix(a.prefs.Get().LastUpdateCheck, 0)) > time.Minute {
		t.Fatal("the check time was not saved")
	}
	tt.Frame()
	if !tt.HasText("Install and restart") {
		t.Fatal("no install button for the update found")
	}
}

func TestUpdateCheckUpToDateAndFailure(t *testing.T) {
	a, tt := newTestApp(t)
	a.updater = fakeUpdater{}
	a.checkForUpdates(true)
	waitFor(t, tt, func() bool { return !a.about.checking })
	if a.about.available != nil || a.about.err != "" || a.prefs.Get().LastUpdateCheck == 0 {
		t.Fatalf("up to date: %+v", a.about)
	}

	before := a.prefs.Get().LastUpdateCheck
	a.prefs.Update(func(p *preferences) { p.LastUpdateCheck = 1 })
	a.updater = fakeUpdater{err: context.DeadlineExceeded}
	a.checkForUpdates(false)
	waitFor(t, tt, func() bool { return !a.about.checking })
	if a.about.err == "" || a.prefs.Get().LastUpdateCheck != 1 || before == 1 {
		t.Fatalf("failed check: err %q, last %d", a.about.err, a.prefs.Get().LastUpdateCheck)
	}
}

func TestAutoCheckDue(t *testing.T) {
	a, _ := newTestApp(t)
	a.updater = fakeUpdater{}
	now := time.Now()
	a.prefs.Update(func(p *preferences) { p.LastUpdateCheck = now.Add(-time.Hour).Unix() })
	if a.autoCheckDue(now) {
		t.Fatal("a check an hour ago left another due")
	}
	if !a.autoCheckDue(now.Add(updateCheckEvery)) {
		t.Fatal("a day later no check was due")
	}
	a.prefs.Update(func(p *preferences) { p.AutoUpdateCheck = false })
	if a.autoCheckDue(now.Add(updateCheckEvery)) {
		t.Fatal("a check was due with automatic checks off")
	}
}

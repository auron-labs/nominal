package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/url"
	"runtime"
	"time"

	"github.com/auron-labs/mygo"
)

const (
	repoURL = "https://github.com/auron-labs/mygo-terminal"
	// updateCheckEvery is the least time between automatic update checks.
	updateCheckEvery = 24 * time.Hour
	// updatePoll is how often the running app looks whether a check is due.
	updatePoll           = time.Hour
	updateCheckTimeout   = 30 * time.Second
	updateInstallTimeout = 10 * time.Minute
)

//go:embed fonts/*.txt licenses/*.txt
var licenseFiles embed.FS

// acknowledgement is a component the app ships with and its license text.
type acknowledgement struct {
	name, author, license, file string
}

var acknowledgements = []acknowledgement{
	{"Inter", "Rasmus Andersson", "SIL Open Font License 1.1", "fonts/inter-license.txt"},
	{"JetBrains Mono", "JetBrains", "SIL Open Font License 1.1", "fonts/jetbrains-mono-license.txt"},
	{"MyGo", "", "", "licenses/mygo-license.txt"},
}

// updateChecker is mygo.Updater, which tests replace.
type updateChecker interface {
	Enabled() bool
	Check(ctx context.Context) (*mygo.Update, error)
}

// aboutState is Settings → About.
type aboutState struct {
	// system is the operating system's name and version, read once off the
	// main thread.
	system       string
	systemLoaded bool
	checking     bool
	// available is the newer version the last check found.
	available  *mygo.Update
	installing bool
	// progress is the share of the download done, 0 to 1.
	progress float64
	// err is why the last check or install failed.
	err string

	license     acknowledgement
	licenseText string
	licenseOpen bool
}

// systemLabel is the operating system and architecture, such as
// "Windows 11 x64".
func (s *aboutState) systemLabel() string {
	name := s.system
	if name == "" {
		name = runtime.GOOS
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "x86"
	}
	return name + " " + arch
}

// issueURL opens a new issue with the version and system filled in.
func issueURL(version, system string) string {
	body := fmt.Sprintf("Version: %s\nOS: %s\n\n", version, system)
	return repoURL + "/issues/new?" + url.Values{"body": {body}}.Encode()
}

// loadSystem reads the operating system's name once.
func (a *app) loadSystem() {
	if a.about.systemLoaded {
		return
	}
	a.about.systemLoaded = true
	go func() {
		name := systemName()
		a.update(func() { a.about.system = name })
	}()
}

// updatesEnabled is whether this build can update itself.
func (a *app) updatesEnabled() bool { return a.updater.Enabled() }

// checkForUpdates looks for a newer version off the main thread. A failed
// automatic check is only logged: the user did not ask for it.
func (a *app) checkForUpdates(manual bool) {
	if a.about.checking || a.about.installing || !a.updatesEnabled() {
		return
	}
	a.about.checking, a.about.err = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		found, err := a.updater.Check(ctx)
		a.update(func() {
			a.about.checking = false
			if err != nil {
				err = fmt.Errorf("check for updates: %w", err)
				a.about.err = err.Error()
				if manual {
					a.report(err)
				} else {
					log.Print(err)
				}
				return
			}
			a.about.available = found
			a.prefs.Update(func(p *preferences) { p.LastUpdateCheck = time.Now().Unix() })
		})
	}()
}

// installUpdate downloads the update found, replaces the app with it and
// relaunches.
func (a *app) installUpdate() {
	found := a.about.available
	if found == nil || a.about.installing {
		return
	}
	a.about.installing, a.about.progress, a.about.err = true, 0, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateInstallTimeout)
		defer cancel()
		err := found.Install(ctx, func(done, total int64) {
			if total > 0 {
				a.update(func() { a.about.progress = float64(done) / float64(total) })
			}
		})
		a.update(func() {
			a.about.installing = false
			if err != nil {
				err = fmt.Errorf("install update %s: %w", found.Version, err)
				a.about.err = err.Error()
				a.report(err)
				return
			}
			mygo.App.Relaunch()
		})
	}()
}

// autoCheckDue is whether the automatic check is on and the last check is old.
func (a *app) autoCheckDue(now time.Time) bool {
	prefs := a.prefs.Get()
	last := time.Unix(prefs.LastUpdateCheck, 0)
	return prefs.AutoUpdateCheck && a.updatesEnabled() && now.Sub(last) >= updateCheckEvery
}

// autoCheckLoop checks for updates at startup and then daily while it runs.
func (a *app) autoCheckLoop(stop <-chan struct{}) {
	tick := time.NewTicker(updatePoll)
	defer tick.Stop()
	for {
		a.update(func() {
			if a.autoCheckDue(time.Now()) {
				a.checkForUpdates(false)
			}
		})
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// openLicense shows the license text of an acknowledgement.
func (a *app) openLicense(ack acknowledgement) {
	text, err := licenseFiles.ReadFile(ack.file)
	if err != nil {
		a.report(fmt.Errorf("read license %s: %w", ack.file, err))
		return
	}
	a.about.license, a.about.licenseText, a.about.licenseOpen = ack, string(text), true
}

// openExternal opens a link in the browser.
func (a *app) openExternal(link string) {
	if err := mygo.Shell.OpenExternal(link); err != nil {
		a.report(fmt.Errorf("open %s: %w", link, err))
	}
}

// openLogs shows the folder the app's logs are in.
func (a *app) openLogs() {
	dir, err := mygo.App.Path(mygo.PathLogs)
	if err == nil {
		err = mygo.Shell.OpenPath(dir)
	}
	if err != nil {
		a.report(fmt.Errorf("open logs folder: %w", err))
	}
}

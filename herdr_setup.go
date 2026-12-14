package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"nominal/locales"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"
)

const (
	// herdrCheckAge is how long a remote's checked version stays current.
	herdrCheckAge = 5 * time.Minute
	// herdrInstallTimeout bounds an install or update, which downloads.
	herdrInstallTimeout = 5 * time.Minute
	latestReleaseURL    = "https://api.github.com/repos/herdrdev/herdr/releases/latest"
	// unixInstall and windowsInstall are herdr's documented installers; neither
	// prompts.
	unixInstall    = "curl -fsSL https://herdr.dev/install.sh | sh"
	windowsInstall = "irm https://herdr.dev/install.ps1 | iex"
)

// remoteChecks limits how many remotes are dialled at once.
var remoteChecks = make(chan struct{}, 3)

// herdrWork is what is running for a remote's herdr.
type herdrWork int

const (
	workNone herdrWork = iota
	workChecking
	workInstalling
	workUpdating
)

// remoteHerdr is what Settings knows of the herdr on a remote.
type remoteHerdr struct {
	version string
	// core is set when the remote has herdr-core and no herdr.
	core bool
	// err is why the version couldn't be read, or an install or update
	// failed; errHerdrMissing when herdr isn't there.
	err  error
	at   time.Time
	work herdrWork
}

// localHerdrInfo is what Settings knows of the herdr on this computer.
type localHerdrInfo struct {
	path    string
	found   herdrFound
	version string
	// loaded is set once a detection finished.
	loaded     bool
	installing bool
}

// herdrSetup is the state of Settings → herdr.
type herdrSetup struct {
	local   localHerdrInfo
	remotes map[int64]*remoteHerdr
	// latest is herdr's newest release, "" until fetched or when it couldn't be.
	latest        string
	latestFetched bool
}

// herdrStatus is how a remote's herdr shows in its row.
type herdrStatus int

const (
	statusChecking herdrStatus = iota
	statusInstalling
	statusUpdating
	statusReady
	statusUpdate
	statusMissing
	statusUnreachable
)

// status is how the remote's herdr stands against the latest release.
func (r *remoteHerdr) status(latest string) herdrStatus {
	switch {
	case r == nil || (r.work == workChecking):
		return statusChecking
	case r.work == workInstalling:
		return statusInstalling
	case r.work == workUpdating:
		return statusUpdating
	case errors.Is(r.err, errHerdrMissing):
		return statusMissing
	case r.err != nil:
		return statusUnreachable
	case r.core:
		return statusReady
	case latest != "" && versionLess(r.version, latest):
		return statusUpdate
	}
	return statusReady
}

// versionLess reports whether version a is older than b, comparing their dotted
// numbers; anything after a number's digits, such as "-rc1", is ignored.
func versionLess(a, b string) bool {
	x, y := versionNumbers(a), versionNumbers(b)
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			return p < q
		}
	}
	return false
}

func versionNumbers(v string) []int {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		digits := part
		if i := strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
			digits = part[:i]
		}
		n, _ := strconv.Atoi(digits)
		out = append(out, n)
	}
	return out
}

// newHerdrHost makes the host that runs herdr at pl; tests replace it.
func (a *app) newHerdrHost(pl place) herdrHost {
	if a.herdrHosts != nil {
		return a.herdrHosts(pl)
	}
	return a.herdrHostFor(pl)
}

// showSettingsPage shows a settings page, starting the checks the herdr and
// sandbox pages show.
func (a *app) showSettingsPage(page settingsPage) {
	a.settingsPage = page
	switch page {
	case pageHerdr:
		a.refreshHerdrSetup()
	case pageSandboxes:
		a.refreshSandboxPage()
	case pageGeneral, pageAppearance, pageConnections, pageKeyboard, pageAbout:
	}
	a.changed()
}

// refreshHerdrSetup detects the local herdr, fetches the latest release once,
// and checks the remotes whose version is unknown or stale.
func (a *app) refreshHerdrSetup() {
	a.detectLocalHerdr()
	if !a.herdrSetup.latestFetched {
		a.herdrSetup.latestFetched = true
		go func() {
			latest := fetchLatestHerdr(context.Background())
			a.update(func() { a.herdrSetup.latest = latest })
		}()
	}
	for _, r := range a.remotes {
		if !r.Herdr {
			continue
		}
		if st := a.herdrSetup.remotes[r.ID]; st == nil || (st.work == workNone && time.Since(st.at) > herdrCheckAge) {
			a.checkRemoteHerdr(r)
		}
	}
}

// detectLocalHerdr looks for herdr on this computer, off the main thread
// because it runs `herdr --version`.
func (a *app) detectLocalHerdr() {
	setting := a.prefs.Get().HerdrPath
	go func() {
		info := detectHerdr(setting)
		a.update(func() {
			if a.prefs.Get().HerdrPath != setting { // chosen again meanwhile
				return
			}
			info.loaded, info.installing = true, a.herdrSetup.local.installing
			a.herdrSetup.local = info
			a.setHerdrMissing(place{kind: placeLocal}.key(), info.path == "")
		})
	}()
}

func detectHerdr(setting string) localHerdrInfo {
	path, found, err := findHerdr(setting)
	if err != nil {
		return localHerdrInfo{found: found}
	}
	ctx, cancel := context.WithTimeout(context.Background(), herdrTimeout)
	defer cancel()
	version, _ := herdrVersion(ctx, localHerdr{setting: setting})
	return localHerdrInfo{path: path, found: found, version: version}
}

// setHerdrPath stores the herdr executable to use, "" being the automatic one,
// and detects it again.
func (a *app) setHerdrPath(path string) {
	a.prefs.Update(func(p *preferences) { p.HerdrPath = path })
	a.detectLocalHerdr()
	a.changed()
}

// chooseHerdrPath asks for the herdr executable; it blocks, so it runs off the
// main thread.
func (a *app) chooseHerdrPath() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.HerdrChooseTitle()})
	a.update(func() {
		if err != nil {
			a.report(err)
			return
		}
		if len(paths) > 0 {
			a.setHerdrPath(paths[0])
		}
	})
}

// installLocalHerdr runs herdr's installer on this computer.
func (a *app) installLocalHerdr() {
	l := &a.herdrSetup.local
	if l.installing {
		return
	}
	l.installing = true
	traced, finish := a.track(context.Background(), "install herdr")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("herdr.install", "herdr")
		ctx, cancel := context.WithTimeout(traced, herdrInstallTimeout)
		defer cancel()
		err := runLocalInstaller(ctx)
		a.update(func() { //nolint:contextcheck // runs on the main thread, apart from the install
			defer finish(err)
			a.herdrSetup.local.installing = false
			a.report(err)
			a.detectLocalHerdr()
		})
	}()
}

func runLocalInstaller(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "sh", "-c", unixInstall)
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", windowsInstall)
	}
	hideConsole(cmd)
	return installFailure(cmd.CombinedOutput())
}

// installFailure is the error of a finished installer, carrying its output.
func installFailure(out []byte, err error) error {
	if err == nil {
		return nil
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return fmt.Errorf("install herdr: %s", lastLines(msg, 3))
	}
	return fmt.Errorf("install herdr: %w", err)
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// remoteState is the stored state of a remote's herdr, made when first needed.
func (a *app) remoteState(id int64) *remoteHerdr {
	if a.herdrSetup.remotes == nil {
		a.herdrSetup.remotes = map[int64]*remoteHerdr{}
	}
	st := a.herdrSetup.remotes[id]
	if st == nil {
		st = &remoteHerdr{}
		a.herdrSetup.remotes[id] = st
	}
	return st
}

func (a *app) checkRemoteHerdr(r remote) { a.workRemoteHerdr(r, workChecking, nil) }

func (a *app) installRemoteHerdr(r remote) {
	a.workRemoteHerdr(r, workInstalling, func(ctx context.Context, h herdrHost) error {
		sh, ok := h.(interface {
			exec(ctx context.Context, command string) ([]byte, error)
		})
		if !ok {
			return errors.New("install herdr: this host can't run the installer")
		}
		_, err := sh.exec(ctx, unixInstall)
		if errors.Is(err, errHerdrMissing) { // exit 127: curl or sh is missing, not herdr
			return errors.New("install herdr: curl isn't installed on the remote")
		}
		return err
	})
}

func (a *app) updateRemoteHerdr(r remote) {
	a.workRemoteHerdr(r, workUpdating, func(ctx context.Context, h herdrHost) error {
		_, err := h.run(ctx, "update")
		return err
	})
	a.changed()
}

// workRemoteHerdr runs command, if any, on the remote's host and then reads its
// herdr version, off the main thread and with a few remotes at a time. A failed
// command is reported and kept on the remote's row.
func (a *app) workRemoteHerdr(r remote, work herdrWork, command func(ctx context.Context, h herdrHost) error) {
	st := a.remoteState(r.ID)
	if st.work != workNone {
		return
	}
	st.work = work
	traced, finish := a.track(context.Background(), "check remote herdr")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("herdr.remote", "herdr")
		remoteChecks <- struct{}{}
		defer func() { <-remoteChecks }()
		pl := place{kind: placeRemote, remote: &r}
		h := a.newHerdrHost(pl)
		defer h.release()
		timeout := herdrTimeout
		if command != nil {
			timeout = herdrInstallTimeout
		}
		ctx, cancel := context.WithTimeout(traced, timeout)
		defer cancel()
		var cmdErr error
		if command != nil {
			cmdErr = command(ctx, h)
		}
		version, err := herdrVersion(ctx, h)
		var core bool
		if errors.Is(err, errHerdrMissing) {
			found, findErr := findMux(ctx, a.newMuxHost(pl, "sh"), "")
			if core = slices.Contains(found, kindHerdrCore); core {
				err = nil
			} else if findErr != nil {
				log.Printf("find herdr-core on %s: %v", r.Name, findErr)
			}
		}
		if cmdErr != nil {
			err = cmdErr
		}
		a.update(func() {
			defer finish(err)
			st.version, st.core, st.err, st.at, st.work = version, core, err, time.Now(), workNone
			if err == nil || errors.Is(err, errHerdrMissing) {
				a.setHerdrMissing(pl.key(), core || err != nil)
			}
			if cmdErr != nil {
				a.report(cmdErr)
			}
		})
	}()
}

// fetchLatestHerdr is the version of herdr's newest release, or "" when it
// can't be read.
func fetchLatestHerdr(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	var release struct {
		Tag string `json:"tag_name"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&release) != nil {
		return ""
	}
	return strings.TrimPrefix(release.Tag, "v")
}

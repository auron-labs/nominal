package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"nominal/locales"
	"nominal/sandbox"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/crypto/ssh"
)

// kindSetup is the session that shows a sandbox being set up. It has no tabs
// and isn't saved.
const kindSetup = "sandbox-setup"

const (
	// sandboxStartTimeout bounds the wait for a new machine to run.
	sandboxStartTimeout = 5 * time.Minute
	// sandboxConnectTimeout bounds the tries to sign in to a new machine, which
	// refuses SSH for its first seconds.
	sandboxConnectTimeout = 2 * time.Minute
	// setupLogLines is how much of the installer's output is shown.
	setupLogLines = 8
	// installCoreCommand runs herdr-core's installer, which checks its download
	// and installs into ~/.local/bin. A missing curl fails it, as a pipe into
	// sh would not.
	installCoreCommand = `echo "Downloading herdr-core for $(uname -s)/$(uname -m)"; ` +
		`f=$(mktemp) && curl -fsSL https://releases.herdr.dev/core/install.sh -o "$f" && sh "$f"; s=$?; rm -f "$f"; exit $s`
)

// The steps of setting a sandbox up, in order.
type setupStep int

const (
	stepCreate setupStep = iota
	stepConnect
	stepInstall
	stepAddRemote
	stepOpen
	stepCount
)

// name is the step's name in logs and error reports.
func (s setupStep) name() string {
	return [stepCount]string{"create", "connect", "install", "add-remote", "open"}[s]
}

// sandboxSetup is a sandbox being set up, or one whose setup failed.
type sandboxSetup struct {
	// remoteID stands for the sandbox until it is saved to Remotes, so that it
	// shows in the sidebar. It is negative, which no saved remote's id is.
	remoteID int64
	// record is stored once the machine exists, and then has an id.
	record sandboxRecord
	// session shows the setup, and is nil once that was closed.
	session *session
	// step is the one running, or that failed.
	step    setupStep
	started [stepCount]time.Time
	took    [stepCount]time.Duration
	log     []string
	// failure is why step failed, "" while it hasn't.
	failure string
	// cancel stops the running setup, and is nil when none runs.
	cancel context.CancelFunc
	// discard deletes the sandbox once the running setup has stopped.
	discard bool
	// opening is set while the sandbox of a failed setup is saved for a shell.
	opening bool
}

func (su *sandboxSetup) failed() bool { return su.failure != "" }

// errMachineStopped is a new or unfinished machine that isn't running.
var errMachineStopped = errors.New("the machine is stopped")

var sandboxBirds = []string{"heron", "kestrel", "plover", "avocet", "bittern", "curlew", "dunlin", "egret", "fulmar", "gannet", "godwit", "osprey", "petrel", "shrike", "teal", "wren"}

// sandboxName is a new sandbox's suggested name: the provider and a bird, not
// used by a remote or a sandbox.
func (a *app) sandboxName(provider string) string {
	first := rand.IntN(len(sandboxBirds)) //nolint:gosec // a display name
	for round := 1; ; round++ {
		for i := range sandboxBirds {
			name := provider + "-" + sandboxBirds[(first+i)%len(sandboxBirds)]
			if round > 1 {
				name = fmt.Sprintf("%s-%d", name, round)
			}
			if !a.sandboxNameTaken(name) {
				return name
			}
		}
	}
}

func (a *app) sandboxNameTaken(name string) bool {
	return slices.ContainsFunc(a.remotes, func(r remote) bool { return strings.EqualFold(r.Name, name) }) ||
		slices.ContainsFunc(a.sbx.list, func(r sandboxRecord) bool { return strings.EqualFold(r.Name, name) }) ||
		slices.ContainsFunc(a.sbx.setups, func(su *sandboxSetup) bool { return strings.EqualFold(su.record.Name, name) })
}

// createSandbox starts setting up a new sandbox and shows its progress.
func (a *app) createSandbox(provider, name, environment, snapshot string) {
	su := a.addSetup(sandboxRecord{Provider: provider, Name: name, Environment: environment, Snapshot: snapshot, Created: time.Now()})
	a.showSetupSession(su)
	a.runSetup(su, stepCreate)
}

// showSetup shows the setup of a stored sandbox that isn't ready, starting it
// again when the app has none, as after a restart.
func (a *app) showSetup(rec sandboxRecord) {
	if su := a.setupOf(rec.ID); su != nil {
		a.showSetupSession(su)
		return
	}
	su := a.addSetup(rec)
	a.showSetupSession(su)
	a.runSetup(su, stepCreate)
}

func (a *app) addSetup(rec sandboxRecord) *sandboxSetup {
	a.sbx.setupSeq++
	su := &sandboxSetup{remoteID: -int64(a.sbx.setupSeq), record: rec}
	a.sbx.setups = append(a.sbx.setups, su)
	return su
}

func (a *app) setupOf(recordID int64) *sandboxSetup {
	if recordID == 0 {
		return nil
	}
	i := slices.IndexFunc(a.sbx.setups, func(su *sandboxSetup) bool { return su.record.ID == recordID })
	if i < 0 {
		return nil
	}
	return a.sbx.setups[i]
}

func (a *app) setupByRemote(remoteID int64) *sandboxSetup {
	i := slices.IndexFunc(a.sbx.setups, func(su *sandboxSetup) bool { return su.remoteID == remoteID })
	if i < 0 {
		return nil
	}
	return a.sbx.setups[i]
}

// setupPlace is where the setup's session shows: the saved remote once there is
// one, else one that stands for it.
func (a *app) setupPlace(su *sandboxSetup) place {
	if i := slices.IndexFunc(a.remotes, func(r remote) bool { return r.ID == su.record.RemoteID }); i >= 0 {
		r := a.remotes[i]
		return place{kind: placeRemote, remote: &r}
	}
	return place{kind: placeRemote, remote: &remote{ID: su.remoteID, Name: su.record.Name, Host: su.record.Host}}
}

func (a *app) showSetupSession(su *sandboxSetup) {
	if su.session == nil {
		su.session = a.addSession(a.setupPlace(su), kindSetup, "")
		su.session.setup = su
	}
	a.selectSession(su.session)
	a.changed()
}

// runSetup runs the steps from first in the background. A sandbox that exists
// already is not created again.
func (a *app) runSetup(su *sandboxSetup, first setupStep) {
	ctx, cancel := context.WithCancel(context.Background())
	su.cancel, su.failure, su.log, su.step = cancel, "", nil, first
	for s := first; s < stepCount; s++ {
		su.started[s], su.took[s] = time.Time{}, 0
	}
	su.started[first] = time.Now()
	job := su.record
	a.changed()
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("sandbox.setup", "sandbox")
		defer cancel()
		r, err := a.setUpSandbox(ctx, su, job, first)
		a.update(func() { a.setupEnded(su, r, err) }) //nolint:contextcheck // runs on the main thread, apart from this setup
	}()
}

// enterSetupStep times the step that ended and starts the next.
func (a *app) enterSetupStep(su *sandboxSetup, step setupStep) {
	a.update(func() {
		if step == su.step {
			return
		}
		now := time.Now()
		su.took[su.step] = now.Sub(su.started[su.step])
		su.step, su.started[step] = step, now
	})
}

// setUpSandbox runs a setup off the main thread and returns the sandbox's saved
// remote.
func (a *app) setUpSandbox(ctx context.Context, su *sandboxSetup, job sandboxRecord, first setupStep) (remote, error) {
	client, err := a.sandboxClient(ctx, job.Provider)
	if err != nil {
		return remote{}, err
	}
	if job.MachineID == "" {
		if job, err = a.createMachine(ctx, client, su, job); err != nil {
			return remote{}, err
		}
	}
	if first == stepCreate {
		if err := a.waitMachine(ctx, client, su, job); err != nil {
			return remote{}, err
		}
	}

	a.enterSetupStep(su, stepConnect)
	r, d, err := a.connectSandbox(ctx, client, job)
	if err != nil {
		return remote{}, err
	}
	defer func() { _ = d.client.Close() }()
	a.update(func() { su.record.Host = r.Host; a.showSetupPlace(su) })

	a.enterSetupStep(su, stepInstall)
	if err := a.installCore(ctx, d.client, su); err != nil {
		return remote{}, err
	}

	a.enterSetupStep(su, stepAddRemote)
	return a.saveSandboxRemote(ctx, job, r, true)
}

// createMachine asks the provider for the machine and stores it. Cancelling
// waits for the answer, as a machine asked for must be known to be deleted.
func (a *app) createMachine(ctx context.Context, client sandbox.Client, su *sandboxSetup, job sandboxRecord) (sandboxRecord, error) {
	createCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sandboxTimeout)
	defer cancel()
	machine, err := client.Create(createCtx, sandbox.CreateRequest{Name: job.Name, Environment: job.Environment, Snapshot: job.Snapshot})
	if err != nil {
		return job, err //nolint:wrapcheck // the client's errors name the request
	}
	slog.Info("sandbox: created", "provider", job.Provider, "sandbox", job.Name, "machine", machine.ID)
	job.MachineID = machine.ID
	saved, err := a.store.addSandbox(createCtx, job)
	if err != nil {
		// Unsaved, the machine would run with nothing here that can delete it.
		return job, errors.Join(err, client.Delete(createCtx, machine.ID))
	}
	a.update(func() {
		su.record.ID, su.record.MachineID = saved.ID, saved.MachineID
		a.putSandbox(su.record)
	})
	return saved, ctx.Err() //nolint:wrapcheck // the setup checks for cancellation
}

func (a *app) waitMachine(ctx context.Context, client sandbox.Client, su *sandboxSetup, job sandboxRecord) error {
	ctx, cancel := context.WithTimeout(ctx, sandboxStartTimeout)
	defer cancel()
	for {
		machine, err := client.Machine(ctx, job.MachineID)
		if err != nil {
			return err //nolint:wrapcheck // the client's errors name the request
		}
		a.update(func() {
			if machine.Address != "" && su.record.Host != machine.Address {
				su.record.Host = machine.Address
				a.showSetupPlace(su)
			}
		})
		switch machine.State {
		case sandbox.StateRunning:
			return nil
		case sandbox.StatePending:
		case sandbox.StateStopped:
			return errMachineStopped
		case sandbox.StateFailed:
			return fmt.Errorf("the machine failed: %s", machine.Reason)
		}
		if err := pause(ctx, a.sandboxPoll); err != nil {
			return fmt.Errorf("wait for the machine: %w", err)
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck // callers wrap it with what they waited for
	case <-time.After(d):
		return nil
	}
}

// connectSandbox lets the app's key into the machine and signs in, trying again
// while it is still coming up.
func (a *app) connectSandbox(ctx context.Context, client sandbox.Client, job sandboxRecord) (remote, *dialed, error) {
	path, public, err := a.sandboxKeyPair()
	if err != nil {
		return remote{}, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, sandboxConnectTimeout)
	defer cancel()
	for {
		var d *dialed
		var r remote
		access, err := client.Authorize(ctx, job.MachineID, public)
		if err == nil {
			r = remote{Name: job.Name, Host: access.Host, Port: access.Port, User: access.User, Auth: authKey, IdentityFile: path, HostKey: access.HostKey}
			d, err = dialRemote(ctx, r, sshCredentials{})
		}
		if err == nil {
			r.HostKey = d.hostKey
			return r, d, nil
		}
		// A refused host key, or a sandbox or key the provider doesn't know,
		// won't come right.
		if errors.Is(err, errHostKeyChanged) || errors.Is(err, errHostKeyMismatch) || errors.Is(err, sandbox.ErrNotFound) || errors.Is(err, sandbox.ErrUnauthorized) {
			return remote{}, nil, err
		}
		slog.Warn("sandbox: not reachable yet", "sandbox", job.Name, "machine", job.MachineID, "error", err)
		if pause(ctx, a.sandboxPoll) != nil {
			return remote{}, nil, err
		}
	}
}

// installLog collects the installer's output line by line.
type installLog struct {
	mu      sync.Mutex
	partial []byte
	lines   []string
	line    func(string)
}

func (l *installLog) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, b...)
	for {
		line, rest, found := bytes.Cut(l.partial, []byte("\n"))
		if !found {
			return len(b), nil
		}
		l.partial = rest
		l.add(string(line))
	}
}

func (l *installLog) add(line string) {
	if line = strings.TrimSpace(line); line != "" {
		l.lines = append(l.lines, line)
		l.line(line)
	}
}

// installError is a failed herdr-core install, with the installer's output.
type installError struct {
	output []string
	err    error
}

func (e *installError) Error() string {
	return fmt.Sprintf("install herdr-core: %v: %s", e.err, lastLines(strings.Join(e.output, "\n"), 3))
}

func (e *installError) Unwrap() error { return e.err }

func (a *app) installCore(ctx context.Context, client *ssh.Client, su *sandboxSetup) error {
	ctx, cancel := context.WithTimeout(ctx, herdrInstallTimeout)
	defer cancel()
	s, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("install herdr-core: open session: %w", err)
	}
	defer func() { _ = s.Close() }()
	log := &installLog{line: func(line string) {
		a.update(func() {
			su.log = append(su.log, line)
			su.log = su.log[max(0, len(su.log)-setupLogLines):]
		})
	}}
	s.Stdout, s.Stderr = log, log
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-done:
		}
	}()
	err = s.Run("sh -c " + posixQuote(installCoreCommand))
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		return nil
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	log.add(string(log.partial))
	return &installError{output: log.lines, err: err}
}

// saveSandboxRemote adds the sandbox to Remotes, or updates the remote it has,
// and stores whether it is ready.
func (a *app) saveSandboxRemote(ctx context.Context, job sandboxRecord, r remote, ready bool) (remote, error) {
	var err error
	if job.RemoteID != 0 {
		r.ID = job.RemoteID
		err = a.store.updateRemote(ctx, r, nil)
	} else {
		r, err = a.store.addRemote(ctx, r, "")
	}
	if err != nil {
		return r, err
	}
	job.RemoteID, job.Host, job.Ready = r.ID, r.Host, ready
	return r, a.store.updateSandbox(ctx, job)
}

// setupAt is the unfinished setup whose sandbox a place is, or nil.
func (a *app) setupAt(pl place) *sandboxSetup {
	if pl.remote == nil {
		return nil
	}
	i := slices.IndexFunc(a.sbx.setups, func(su *sandboxSetup) bool {
		return su.remoteID == pl.remote.ID || su.record.RemoteID == pl.remote.ID
	})
	if i < 0 {
		return nil
	}
	return a.sbx.setups[i]
}

// showSetupPlace moves the setup's session to where the sandbox is now.
func (a *app) showSetupPlace(su *sandboxSetup) {
	if su.session != nil {
		su.session.place = a.setupPlace(su)
	}
}

func (a *app) setupEnded(su *sandboxSetup, r remote, err error) {
	su.cancel = nil
	if su.discard {
		if err == nil { // cancelled as it finished: the remote goes too
			su.record.RemoteID = r.ID
			a.putRemote(r)
		}
		a.discardSetup(su)
		return
	}
	if err != nil {
		su.took[su.step] = time.Since(su.started[su.step])
		su.failure = setupFailure(su.record, su.step, err)
		logSandbox("setup "+su.step.name(), su.record, err)
		if su.session == nil {
			a.failure = locales.SandboxSetupFailed(su.record.Name)
		}
		return
	}
	a.finishSetup(su, r)
}

// setupFailure is what the setup view says of a failed step.
func setupFailure(rec sandboxRecord, step setupStep, err error) string {
	reason := sandbox.Reason(err)
	switch {
	case errors.Is(err, sandbox.ErrNotFound) && rec.MachineID != "":
		return locales.SandboxRemovedTitle(rec.Name, providerName(rec.Provider))
	case errors.Is(err, errMachineStopped):
		return locales.SandboxStoppedTitle(rec.Name, providerName(rec.Provider))
	}
	switch step {
	case stepCreate:
		if errors.Is(err, sandbox.ErrUnauthorized) {
			return locales.SandboxKeyRejected(providerName(rec.Provider))
		}
		if rec.MachineID != "" {
			return locales.SandboxStartFailed(rec.Name, reason)
		}
		return locales.SandboxCreateFailed(providerName(rec.Provider), reason)
	case stepConnect:
		return locales.SandboxConnectFailed(connectError(err) + " (" + reason + ")")
	case stepInstall:
		var install *installError
		if errors.As(err, &install) && len(install.output) > 0 {
			last := install.output[len(install.output)-1]
			if strings.Contains(last, "curl") && strings.Contains(last, "not found") {
				return locales.SandboxCurlMissing()
			}
			reason = last
		}
		return locales.SandboxInstallFailed(reason)
	case stepAddRemote, stepOpen, stepCount:
	}
	return locales.SandboxAddFailed(reason)
}

// finishSetup adds the ready sandbox's remote and opens a herdr-core session on
// it in the setup's stead, without taking over from another one shown.
func (a *app) finishSetup(su *sandboxSetup, r remote) {
	su.record.RemoteID, su.record.Host, su.record.Ready = r.ID, r.Host, true
	a.putSandbox(su.record)
	a.putRemote(r)
	a.sbx.setups = slices.DeleteFunc(a.sbx.setups, func(o *sandboxSetup) bool { return o == su })
	slog.Info("sandbox: ready", "provider", su.record.Provider, "sandbox", su.record.Name, "machine", su.record.MachineID)
	pl := place{kind: placeRemote, remote: &r}
	shown := su.session != nil && a.selected == su.session
	switch {
	case shown:
		// Settings may cover the setup; opening would close them.
		settings := a.settingsOpen
		a.openSession(pl, kindHerdrCore, homeFolder)
		a.settingsOpen = settings
	case !slices.ContainsFunc(a.sessions, func(s *session) bool { return s.kind == kindHerdrCore && s.place.key() == pl.key() }):
		a.addSession(pl, kindHerdrCore, homeFolder)
	}
	if su.session != nil {
		a.closeSession(su.session)
	}
	a.saveSessions()
}

// retrySetup runs the failed step of a setup again.
func (a *app) retrySetup(su *sandboxSetup) {
	if su.cancel != nil || su.opening {
		return
	}
	first := su.step
	// Signing in, and what follows, need a connection made anew.
	if first > stepConnect {
		first = stepConnect
	}
	if su.record.MachineID == "" {
		first = stepCreate
	}
	a.runSetup(su, first)
}

// setupClosed is called as the session showing a setup closes: the setup
// carries on, but a failed one that made no machine is forgotten.
func (a *app) setupClosed(su *sandboxSetup) {
	su.session = nil
	if su.failed() && su.record.ID == 0 {
		a.sbx.setups = slices.DeleteFunc(a.sbx.setups, func(o *sandboxSetup) bool { return o == su })
	}
}

// cancelSetup stops a setup and deletes what it made.
func (a *app) cancelSetup(su *sandboxSetup) {
	su.discard = true
	if su.session != nil {
		a.closeSession(su.session)
	}
	if su.cancel != nil {
		su.cancel()
		return
	}
	a.discardSetup(su)
}

func (a *app) discardSetup(su *sandboxSetup) {
	if su.session != nil {
		a.closeSession(su.session)
	}
	a.sbx.setups = slices.DeleteFunc(a.sbx.setups, func(o *sandboxSetup) bool { return o == su })
	if su.record.ID != 0 {
		a.deleteSandbox(su.record)
	}
}

// openSetupShell saves the sandbox of a failed setup to Remotes, when it isn't
// there, and opens an SSH shell on it.
func (a *app) openSetupShell(su *sandboxSetup) {
	if i := slices.IndexFunc(a.remotes, func(r remote) bool { return r.ID == su.record.RemoteID }); i >= 0 {
		r := a.remotes[i]
		a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, homeFolder)
		return
	}
	if su.opening {
		return
	}
	su.opening = true
	job := su.record
	traced, finish := a.track(context.Background(), "open sandbox shell")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("sandbox.shell", "sandbox")
		ctx, cancel := context.WithTimeout(traced, sandboxTimeout)
		defer cancel()
		var r remote
		client, err := a.sandboxClient(ctx, job.Provider)
		if err == nil {
			var d *dialed
			if r, d, err = a.connectSandbox(ctx, client, job); err == nil {
				_ = d.client.Close()
				r, err = a.saveSandboxRemote(ctx, job, r, false)
			}
		}
		a.update(func() { //nolint:contextcheck // runs on the main thread, apart from this dial
			defer finish(err)
			su.opening = false
			if err != nil {
				logSandbox("open shell", job, err)
				a.failure = sandbox.Reason(err)
				return
			}
			su.record.RemoteID, su.record.Host = r.ID, r.Host
			a.putSandbox(su.record)
			a.putRemote(r)
			a.showSetupPlace(su)
			a.openSession(place{kind: placeRemote, remote: &r}, kindSSH, homeFolder)
		})
	}()
}

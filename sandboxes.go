package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"nominal/locales"
	"nominal/sandbox"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"
	"golang.org/x/crypto/ssh"
)

const (
	// sandboxTimeout bounds one exchange with a provider.
	sandboxTimeout = 45 * time.Second
	// sandboxPoll is how long between looks at a machine that isn't ready.
	sandboxPoll = 2 * time.Second
	// sandboxRecheck is the least time between two checks of a sandbox that
	// can't be reached.
	sandboxRecheck = 15 * time.Second
	// sandboxKeyFile is the key that signs in to sandboxes, in the data folder.
	sandboxKeyFile = "sandbox_ed25519"
)

// sandboxHealth is what the provider last said of a sandbox that could not be
// reached.
type sandboxHealth int

const (
	sandboxOK sandboxHealth = iota
	sandboxStarting
	sandboxStopped
	sandboxRemoved
)

// sandboxAccount is what the app knows of one provider.
type sandboxAccount struct {
	sandboxSettings
	// checking is set while the key is checked or saved.
	checking, verified, rejected bool
	// failure is why the key could not be checked or saved.
	failure string
	options sandbox.Options
	// draft is the key being typed; replacing is set while a saved key is
	// replaced, and reveal shows the draft.
	draft             string
	replacing, reveal bool
}

// sandboxCheck paces the checks of one sandbox.
type sandboxCheck struct {
	busy  bool
	at    time.Time
	timer *time.Timer
}

// sandboxState is the app's sandboxes. Like the rest of app it is read and
// written on the main thread.
type sandboxState struct {
	list     []sandboxRecord
	accounts map[string]*sandboxAccount
	setups   []*sandboxSetup
	setupSeq int
	// health, checks and deleting are by record id.
	health   map[int64]sandboxHealth
	checks   map[int64]*sandboxCheck
	deleting map[int64]bool
	// asking is the sandbox askOpen's dialog asks to delete.
	asking  sandboxRecord
	askOpen bool
}

func (a *app) sandboxAccount(provider string) *sandboxAccount {
	acc := a.sbx.accounts[provider]
	if acc == nil {
		if a.sbx.accounts == nil {
			a.sbx.accounts = map[string]*sandboxAccount{}
		}
		acc = &sandboxAccount{}
		a.sbx.accounts[provider] = acc
	}
	return acc
}

func providerName(id string) string {
	if p, ok := sandbox.Lookup(id); ok {
		return p.Name
	}
	return id
}

// newSandboxClient makes the client of a provider; tests replace it.
func (a *app) newSandboxClient(provider, key string) (sandbox.Client, error) {
	if a.sandboxClients != nil {
		return a.sandboxClients(provider, key), nil
	}
	p, ok := sandbox.Lookup(provider)
	if !ok {
		return nil, fmt.Errorf("unknown sandbox provider %q", provider)
	}
	return p.New(key), nil
}

// sandboxClient is the client of a provider signed in with its saved key. It
// reads the credential store, so it runs off the main thread.
func (a *app) sandboxClient(ctx context.Context, provider string) (sandbox.Client, error) {
	key, err := a.store.sandboxKey(ctx, provider)
	if err != nil {
		return nil, err
	}
	return a.newSandboxClient(provider, key)
}

// logSandbox logs a failed sandbox operation and sends it to the error
// reports, leaving out a refused key, which is the user's to fix.
func logSandbox(operation string, r sandboxRecord, err error) {
	slog.Error("sandbox: "+operation+" failed", "provider", r.Provider, "sandbox", r.Name, "machine", r.MachineID, "error", err)
	if !errors.Is(err, sandbox.ErrUnauthorized) {
		errorreport.Capture(err, "sandbox."+operation, "sandbox")
	}
}

// checkSandboxAccount checks the saved key of a provider and reads what new
// machines can be created with.
func (a *app) checkSandboxAccount(provider string) {
	acc := a.sandboxAccount(provider)
	if acc.checking || acc.KeyHint == "" {
		return
	}
	a.verifySandboxKey(provider, "")
}

// saveSandboxKey checks the typed key and saves it when the provider takes it.
func (a *app) saveSandboxKey(provider string) {
	acc := a.sandboxAccount(provider)
	key := strings.TrimSpace(acc.draft)
	if acc.checking || key == "" {
		return
	}
	a.verifySandboxKey(provider, key)
}

// verifySandboxKey verifies key, or the saved one when it is "", and saves a
// new key that works.
func (a *app) verifySandboxKey(provider, key string) {
	acc := a.sandboxAccount(provider)
	acc.checking, acc.failure = true, ""
	settings := acc.sandboxSettings
	traced, finish := a.track(context.Background(), "check sandbox key")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("sandbox.key", "sandbox")
		ctx, cancel := context.WithTimeout(traced, sandboxTimeout)
		defer cancel()
		var (
			client  sandbox.Client
			options sandbox.Options
			err     error
		)
		if key == "" {
			client, err = a.sandboxClient(ctx, provider)
		} else {
			client, err = a.newSandboxClient(provider, key)
		}
		if err == nil {
			err = client.Verify(ctx)
		}
		verified := err == nil
		if verified && key != "" {
			settings.KeyHint = key[max(0, len(key)-4):]
			if err = a.store.setSandboxKey(ctx, provider, key); err == nil {
				err = a.store.saveSandboxSettings(ctx, provider, settings)
			}
			verified = err == nil
		}
		if verified {
			options, err = client.Options(ctx)
		}
		a.update(func() {
			defer finish(err)
			acc := a.sandboxAccount(provider)
			acc.checking, acc.verified, acc.rejected = false, verified, errors.Is(err, sandbox.ErrUnauthorized)
			if verified {
				acc.KeyHint, acc.draft, acc.replacing, acc.reveal = settings.KeyHint, "", false, false
				acc.options = options
			}
			if err != nil {
				logSandbox("check key", sandboxRecord{Provider: provider}, err)
				acc.failure = sandbox.Reason(err)
				if acc.rejected {
					acc.failure = locales.SandboxKeyRejected(providerName(provider))
				}
			}
		})
	}()
}

// setSandboxDefaults saves what new sandboxes of a provider are created with.
func (a *app) setSandboxDefaults(provider, environment, snapshot string) {
	acc := a.sandboxAccount(provider)
	acc.Environment, acc.Snapshot = environment, snapshot
	settings := acc.sandboxSettings
	a.background("", func(ctx context.Context) error { return a.store.saveSandboxSettings(ctx, provider, settings) }, a.report)
	a.changed()
}

// environment is the environment new sandboxes are created in: the saved one,
// else the provider's default, "" while neither is known.
func (acc *sandboxAccount) environment() string {
	if acc.Environment != "" {
		return acc.Environment
	}
	return acc.options.DefaultEnvironment
}

func (a *app) sandboxByID(id int64) (sandboxRecord, bool) {
	i := slices.IndexFunc(a.sbx.list, func(r sandboxRecord) bool { return r.ID == id })
	if i < 0 {
		return sandboxRecord{}, false
	}
	return a.sbx.list[i], true
}

// sandboxOf is the sandbox a place is, or false when it is none.
func (a *app) sandboxOf(pl place) (sandboxRecord, bool) {
	r := pl.remote
	if r == nil {
		return sandboxRecord{}, false
	}
	if r.ID < 0 {
		if su := a.setupByRemote(r.ID); su != nil {
			return su.record, true
		}
		return sandboxRecord{}, false
	}
	i := slices.IndexFunc(a.sbx.list, func(s sandboxRecord) bool { return s.RemoteID == r.ID })
	if i < 0 {
		return sandboxRecord{}, false
	}
	return a.sbx.list[i], true
}

// putSandbox adds r to the sandboxes or replaces the one with its id.
func (a *app) putSandbox(r sandboxRecord) {
	if i := slices.IndexFunc(a.sbx.list, func(o sandboxRecord) bool { return o.ID == r.ID }); i >= 0 {
		a.sbx.list[i] = r
		return
	}
	a.sbx.list = slices.Insert(a.sbx.list, 0, r)
}

// sandboxHealthOf is what is known to be wrong with the sandbox of a place.
func (a *app) sandboxHealthOf(pl place) sandboxHealth {
	if rec, ok := a.sandboxOf(pl); ok {
		return a.sbx.health[rec.ID]
	}
	return sandboxOK
}

// sandboxTrouble is called when a connection to r fails: for a sandbox it asks
// the provider whether the machine is stopped or gone.
func (a *app) sandboxTrouble(r *remote) {
	if r == nil {
		return
	}
	rec, ok := a.sandboxOf(place{kind: placeRemote, remote: r})
	if !ok || r.ID < 0 || a.sbx.deleting[rec.ID] || a.sbx.health[rec.ID] == sandboxRemoved {
		return
	}
	if su := a.setupOf(rec.ID); su != nil && su.cancel != nil {
		return // setup reports its own failures
	}
	if c := a.sbx.checks[rec.ID]; c != nil && time.Since(c.at) < a.sandboxRecheck {
		return
	}
	a.checkSandbox(rec)
}

// checkSandbox asks the provider about rec, and for a running machine how to
// reach it now: a machine started again may have a new address and host key.
func (a *app) checkSandbox(rec sandboxRecord) {
	if a.sbx.checks == nil {
		a.sbx.checks = map[int64]*sandboxCheck{}
	}
	c := a.sbx.checks[rec.ID]
	if c == nil {
		c = &sandboxCheck{}
		a.sbx.checks[rec.ID] = c
	}
	if c.busy {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.busy = true
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("sandbox.check", "sandbox")
		ctx, cancel := context.WithTimeout(context.Background(), sandboxTimeout)
		defer cancel()
		machine, access, err := a.readSandbox(ctx, rec)
		a.update(func() {
			c.busy, c.at = false, time.Now()
			a.sandboxChecked(rec.ID, machine, access, err)
		})
	}()
}

func (a *app) readSandbox(ctx context.Context, rec sandboxRecord) (sandbox.Machine, sandbox.Access, error) {
	var access sandbox.Access
	client, err := a.sandboxClient(ctx, rec.Provider)
	if err != nil {
		return sandbox.Machine{}, access, err
	}
	machine, err := client.Machine(ctx, rec.MachineID)
	if err != nil || machine.State != sandbox.StateRunning {
		return machine, access, err //nolint:wrapcheck // the client's errors name the request
	}
	_, public, err := a.sandboxKeyPair()
	if err != nil {
		return machine, access, err
	}
	access, err = client.Authorize(ctx, rec.MachineID, public)
	return machine, access, err //nolint:wrapcheck // as above
}

func (a *app) sandboxChecked(id int64, machine sandbox.Machine, access sandbox.Access, err error) {
	rec, ok := a.sandboxByID(id)
	if !ok || a.sbx.deleting[id] {
		return
	}
	if a.sbx.health == nil {
		a.sbx.health = map[int64]sandboxHealth{}
	}
	before := a.sbx.health[id]
	log := slog.With("provider", rec.Provider, "sandbox", rec.Name, "machine", rec.MachineID)
	switch {
	case errors.Is(err, sandbox.ErrNotFound):
		log.Warn("sandbox: removed at the provider", "error", err)
		a.sbx.health[id] = sandboxRemoved
		a.haltRemote(rec.RemoteID)
		return
	case err != nil:
		// Unknown: what was known stands.
		logSandbox("check", rec, err)
	case machine.State == sandbox.StateRunning:
		delete(a.sbx.health, id)
		if a.applySandboxAccess(rec, access) || before != sandboxOK {
			log.Info("sandbox: reconnecting")
			a.rehost(rec.RemoteID)
		}
		return
	default:
		health := sandboxStopped
		if machine.State == sandbox.StatePending {
			health = sandboxStarting
		}
		if health != before {
			log.Warn("sandbox: not running", "state", machine.State, "reason", machine.Reason)
		}
		a.sbx.health[id] = health
	}
	// Look again until it runs, so that it reconnects by itself.
	if a.sbx.health[id] != sandboxOK {
		c := a.sbx.checks[id]
		c.timer = time.AfterFunc(a.sandboxRecheck, func() {
			a.update(func() {
				if rec, ok := a.sandboxByID(id); ok && a.sbx.health[id] != sandboxOK {
					a.checkSandbox(rec)
				}
			})
		})
	}
}

// applySandboxAccess saves a changed address or host key of a sandbox's remote,
// and reports whether there was one.
func (a *app) applySandboxAccess(rec sandboxRecord, access sandbox.Access) bool {
	i := slices.IndexFunc(a.remotes, func(r remote) bool { return r.ID == rec.RemoteID })
	if i < 0 {
		return false
	}
	old := a.remotes[i]
	r := old
	r.Host, r.Port, r.User = access.Host, access.Port, access.User
	switch {
	case access.HostKey != "":
		r.HostKey = access.HostKey
	case r.Host != old.Host || r.Port != old.Port:
		r.HostKey = ""
	}
	if r == old {
		return false
	}
	slog.Info("sandbox: address or host key changed", "sandbox", rec.Name, "machine", rec.MachineID)
	a.putRemote(r)
	rec.Host = r.Host
	a.putSandbox(rec)
	a.background("", func(ctx context.Context) error {
		return errors.Join(a.store.updateRemote(ctx, r, nil), a.store.updateSandbox(ctx, rec))
	}, a.report)
	return true
}

// haltRemote stops everything that keeps trying to reach a remote.
func (a *app) haltRemote(id int64) {
	for _, s := range a.sessions {
		if s.place.remote == nil || s.place.remote.ID != id {
			continue
		}
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.recon != nil {
					p.recon.stop()
				}
			}
		}
		if mp := a.mux[muxKey(s)]; mp != nil {
			mp.cancel()
		}
		if hp := a.herdr[s.place.key()]; hp != nil {
			hp.cancel()
		}
	}
}

// rehost makes the connections of a remote's sessions again, as they hold the
// address they were made with.
func (a *app) rehost(id int64) {
	var sessions []*session
	for _, s := range a.sessions {
		if s.started && s.place.remote != nil && s.place.remote.ID == id {
			sessions = append(sessions, s)
		}
	}
	if len(sessions) == 0 {
		return
	}
	pl := sessions[0].place
	key := pl.key()
	delete(a.remoteErr, id)
	if hp := a.herdr[key]; hp != nil {
		hp.cancel()
		go hp.host.release()
		delete(a.herdr, key)
		a.watchHerdr(pl)
		a.herdr[key].refs = hp.refs
	}
	renewed := map[string]bool{}
	for _, s := range sessions {
		mk := muxKey(s)
		if mp := a.mux[mk]; mp != nil && !renewed[mk] {
			renewed[mk] = true
			mp.cancel()
			go mp.host.release()
			delete(a.mux, mk)
			a.watchMux(s)
			a.mux[mk].refs = mp.refs
		}
	}
	if l := a.loads[key]; l != nil {
		l.cancel()
		delete(a.loads, key)
	}
	for _, s := range sessions {
		for _, t := range s.tabs {
			for _, p := range t.panes {
				if p.status != statusConnecting {
					a.reconnect(p)
				}
			}
		}
	}
}

// stopSandboxes ends the setups and the pending checks as the window closes.
func (a *app) stopSandboxes() {
	for _, su := range a.sbx.setups {
		if su.cancel != nil {
			su.cancel()
		}
	}
	for _, c := range a.sbx.checks {
		if c.timer != nil {
			c.timer.Stop()
		}
	}
}

// openSandbox shows a session on a sandbox, or its setup when that did not
// finish.
func (a *app) openSandbox(rec sandboxRecord) {
	i := slices.IndexFunc(a.remotes, func(r remote) bool { return r.ID == rec.RemoteID })
	if rec.Ready && i >= 0 {
		r := a.remotes[i]
		a.openSession(place{kind: placeRemote, remote: &r}, kindHerdrCore, homeFolder)
		return
	}
	a.showSetup(rec)
}

func (a *app) askDeleteSandbox(rec sandboxRecord) {
	a.sbx.asking, a.sbx.askOpen = rec, true
	a.changed()
}

// deleteSandbox destroys the machine, then removes its remote and closes its
// sessions. A machine already gone is only forgotten here.
func (a *app) deleteSandbox(rec sandboxRecord) {
	if a.sbx.deleting[rec.ID] {
		return
	}
	if a.sbx.deleting == nil {
		a.sbx.deleting = map[int64]bool{}
	}
	a.sbx.deleting[rec.ID] = true
	var saved *remote
	if i := slices.IndexFunc(a.remotes, func(r remote) bool { return r.ID == rec.RemoteID }); i >= 0 {
		r := a.remotes[i]
		saved = &r
	}
	traced, finish := a.track(context.Background(), "delete sandbox")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("sandbox.delete", "sandbox")
		ctx, cancel := context.WithTimeout(traced, sandboxTimeout)
		defer cancel()
		client, err := a.sandboxClient(ctx, rec.Provider)
		if err == nil {
			if err = client.Delete(ctx, rec.MachineID); errors.Is(err, sandbox.ErrNotFound) {
				err = nil
			}
		}
		if err == nil && saved != nil {
			err = a.store.removeRemote(ctx, *saved)
		}
		if err == nil {
			err = a.store.removeSandbox(ctx, rec.ID)
		}
		a.update(func() { //nolint:contextcheck // runs on the main thread, apart from this delete
			defer finish(err)
			delete(a.sbx.deleting, rec.ID)
			if err != nil {
				logSandbox("delete", rec, err)
				a.failure = locales.SandboxDeleteFailed(rec.Name, sandbox.Reason(err))
				return
			}
			slog.Info("sandbox: deleted", "provider", rec.Provider, "sandbox", rec.Name, "machine", rec.MachineID)
			a.forgetSandbox(rec)
		})
	}()
}

// forgetSandbox drops a deleted sandbox, its sessions and its remote.
func (a *app) forgetSandbox(rec sandboxRecord) {
	su := a.setupOf(rec.ID)
	gone := func(s *session) bool {
		r := s.place.remote
		return r != nil && (rec.RemoteID != 0 && r.ID == rec.RemoteID || su != nil && s.setup == su)
	}
	// Closing the shown session would show, and connect, a neighbour that is
	// about to close too.
	reselect := a.selected != nil && gone(a.selected)
	if reselect {
		a.endFind()
		a.selected = nil
	}
	a.sbx.list = slices.DeleteFunc(a.sbx.list, func(r sandboxRecord) bool { return r.ID == rec.ID })
	a.sbx.setups = slices.DeleteFunc(a.sbx.setups, func(o *sandboxSetup) bool { return o == su })
	for _, s := range slices.Clone(a.sessions) {
		if gone(s) {
			a.closeSession(s)
		}
	}
	a.remotes = slices.DeleteFunc(a.remotes, func(r remote) bool { return r.ID == rec.RemoteID })
	delete(a.remoteErr, rec.RemoteID)
	delete(a.sbx.health, rec.ID)
	if c := a.sbx.checks[rec.ID]; c != nil && c.timer != nil {
		c.timer.Stop()
	}
	delete(a.sbx.checks, rec.ID)
	if reselect && len(a.sessions) > 0 {
		a.selectSession(a.sessions[0])
	}
	a.saveSessions()
}

// sandboxKeyPair is the key that signs in to sandboxes, made on first use: its
// file and its public half in authorized_keys form. It runs off the main thread.
func (a *app) sandboxKeyPair() (path, public string, err error) {
	a.keyMu.Lock()
	defer a.keyMu.Unlock()
	path = filepath.Join(a.dataDir, sandboxKeyFile)
	signer, err := loadKey(path)
	if errors.Is(err, os.ErrNotExist) {
		var key ed25519.PrivateKey
		if _, key, err = ed25519.GenerateKey(rand.Reader); err != nil {
			return "", "", fmt.Errorf("make the sandbox key: %w", err)
		}
		block, err := ssh.MarshalPrivateKey(key, "nominal sandboxes")
		if err != nil {
			return "", "", fmt.Errorf("make the sandbox key: %w", err)
		}
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			return "", "", fmt.Errorf("save the sandbox key: %w", err)
		}
		if signer, err = ssh.NewSignerFromKey(key); err != nil {
			return "", "", fmt.Errorf("make the sandbox key: %w", err)
		}
	} else if err != nil {
		return "", "", fmt.Errorf("sandbox key: %w", err)
	}
	return path, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}

// sshCommand is the command that signs in to r from a shell.
func sshCommand(r remote) string {
	words := []string{"ssh"}
	if r.IdentityFile != "" {
		words = append(words, "-i", shellQuote(r.IdentityFile, runtime.GOOS == "windows"))
	}
	if r.Port != defaultSSHPort {
		words = append(words, "-p", strconv.Itoa(r.Port))
	}
	return strings.Join(append(words, r.User+"@"+r.Host), " ")
}

func copySSHCommand(r remote) { mygo.Clipboard.WriteText(sshCommand(r)) }

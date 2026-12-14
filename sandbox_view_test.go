package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"fmt"
	"nominal/sandbox"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/auron-labs/mygo/framework/secrets"
	"github.com/auron-labs/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// fakeProvider is a sandbox provider whose machines are an in-process SSH
// server.
type fakeProvider struct {
	server sshServer

	mu      sync.Mutex
	state   sandbox.State
	removed bool
	created []sandbox.CreateRequest
	deleted []string
}

type fakeClient struct {
	*fakeProvider
	key string
}

const fakeKey = "boat_test_key_7Q4f"

func (c fakeClient) Verify(context.Context) error {
	if c.key != fakeKey {
		return fmt.Errorf("verify: %w", sandbox.ErrUnauthorized)
	}
	return nil
}

func (c fakeClient) Options(context.Context) (sandbox.Options, error) {
	return sandbox.Options{Environments: []string{"default"}, DefaultEnvironment: "default"}, nil
}

func (c fakeClient) Create(_ context.Context, req sandbox.CreateRequest) (sandbox.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.created = append(c.created, req)
	return sandbox.Machine{ID: "m1", State: sandbox.StatePending}, nil
}

func (c fakeClient) Machine(_ context.Context, id string) (sandbox.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removed {
		return sandbox.Machine{}, fmt.Errorf("get %s: %w", id, sandbox.ErrNotFound)
	}
	return sandbox.Machine{ID: id, State: c.state, Address: "127.0.0.1"}, nil
}

func (c fakeClient) Authorize(_ context.Context, _, publicKey string) (sandbox.Access, error) {
	c.server.state.mu.Lock()
	defer c.server.state.mu.Unlock()
	c.server.state.authorized = publicKey
	return sandbox.Access{Host: "127.0.0.1", Port: c.server.addr.Port, User: "user", HostKey: c.server.hostKey}, nil
}

func (c fakeClient) Delete(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleted = append(c.deleted, id)
	return nil
}

func (f *fakeProvider) set(state sandbox.State, removed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state, f.removed = state, removed
}

// newSandboxApp is a test app whose provider is a fake, with the key saved
// through Settings.
func newSandboxApp(t *testing.T) (*app, *ui.Tester, *fakeProvider) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SSH_AUTH_SOCK", "")
	f := &fakeProvider{server: startSSHServer(t, "unused"), state: sandbox.StateRunning}
	a, tt := newTestApp(t)
	a.sandboxClients = func(_, key string) sandbox.Client { return fakeClient{f, key} }
	a.sandboxPoll, a.sandboxRecheck = 5*time.Millisecond, 20*time.Millisecond
	core := &fakeCore{}
	core.add("/home/user", "")
	a.programHosts = func(place, string) herdrHost { return core }
	t.Cleanup(a.stopSandboxes)

	click(t, tt, "Settings")
	click(t, tt, "Sandboxes")
	fill(t, tt, "boat.dev API key", fakeKey)
	click(t, tt, "Save key")
	waitFor(t, tt, func() bool { return a.sandboxAccount("boat").verified })
	return a, tt, f
}

func createSandbox(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "New session")
	click(t, tt, "boat.dev")
	fill(t, tt, "Name", "boat-test")
	click(t, tt, "Create sandbox")
}

func sandboxReady(a *app) func() bool {
	return func() bool { return len(a.sbx.list) == 1 && a.sbx.list[0].Ready && len(a.sbx.setups) == 0 }
}

func TestCreateAndDeleteSandbox(t *testing.T) {
	a, tt, f := newSandboxApp(t)
	createSandbox(t, tt)
	waitFor(t, tt, sandboxReady(a))

	if len(a.remotes) != 1 || a.remotes[0].Name != "boat-test" || a.remotes[0].HostKey != f.server.hostKey {
		t.Fatalf("remotes = %+v", a.remotes)
	}
	if a.selected == nil || a.selected.kind != kindHerdrCore || len(a.sessions) != 1 {
		t.Fatalf("sessions = %d, selected %+v", len(a.sessions), a.selected)
	}
	stored, err := a.store.sandboxes(context.Background())
	if err != nil || len(stored) != 1 || stored[0].RemoteID != a.remotes[0].ID || !stored[0].Ready {
		t.Fatalf("stored = %+v, %v", stored, err)
	}

	click(t, tt, "Settings")
	click(t, tt, "Delete boat-test")
	click(t, tt, "Delete sandbox")
	waitFor(t, tt, func() bool { return len(a.sbx.list) == 0 })
	if len(a.remotes) != 0 || len(a.sessions) != 0 || len(f.deleted) != 1 {
		t.Fatalf("remotes %d, sessions %d, deleted %v", len(a.remotes), len(a.sessions), f.deleted)
	}
}

func TestSandboxKeyRefused(t *testing.T) {
	a, tt, _ := newSandboxApp(t)
	click(t, tt, "Replace…")
	fill(t, tt, "boat.dev API key", "wrong")
	click(t, tt, "Save key")
	acc := a.sandboxAccount("boat")
	waitFor(t, tt, func() bool { return acc.rejected })
	if key, err := a.store.sandboxKey(context.Background(), "boat"); err != nil || key != fakeKey {
		t.Fatalf("saved key = %q, %v", key, err)
	}
	if _, err := a.store.sandboxKey(context.Background(), "other"); !errors.Is(err, secrets.ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
}

func TestSandboxSetupFailsAndRetries(t *testing.T) {
	a, tt, f := newSandboxApp(t)
	f.server.state.mu.Lock()
	f.server.state.installOut, f.server.state.installStatus = "sh: curl: command not found\n", 127
	f.server.state.mu.Unlock()

	createSandbox(t, tt)
	waitFor(t, tt, func() bool { return len(a.sbx.setups) == 1 && a.sbx.setups[0].failed() })
	su := a.sbx.setups[0]
	if su.step != stepInstall || !strings.Contains(su.failure, "curl is missing") || len(a.remotes) != 0 {
		t.Fatalf("step %v: %q, remotes %d", su.step, su.failure, len(a.remotes))
	}
	tt.Frame()

	f.server.state.mu.Lock()
	f.server.state.installStatus = 0
	f.server.state.mu.Unlock()
	click(t, tt, "Retry install")
	waitFor(t, tt, sandboxReady(a))
	if len(f.created) != 1 {
		t.Fatalf("created %d machines", len(f.created))
	}
}

func TestSandboxStoppedThenRemoved(t *testing.T) {
	a, tt, f := newSandboxApp(t)
	createSandbox(t, tt)
	waitFor(t, tt, sandboxReady(a))
	rec := a.sbx.list[0]

	f.set(sandbox.StateStopped, false)
	a.sandboxTrouble(&a.remotes[0])
	waitFor(t, tt, func() bool { return a.sbx.health[rec.ID] == sandboxStopped })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Check again"); !ok {
		t.Fatal("the session doesn't say the sandbox is stopped")
	}

	// It is noticed running again without being asked.
	f.set(sandbox.StateRunning, false)
	waitFor(t, tt, func() bool { return a.sbx.health[rec.ID] == sandboxOK })

	f.set(sandbox.StateRunning, true)
	time.Sleep(a.sandboxRecheck)
	a.sandboxTrouble(&a.remotes[0])
	waitFor(t, tt, func() bool { return a.sbx.health[rec.ID] == sandboxRemoved })
	tt.Frame()
	click(t, tt, "Remove from Nominal")
	waitFor(t, tt, func() bool { return len(a.sbx.list) == 0 && len(a.remotes) == 0 })
}

// A server's other keys must not be offered in place of the pinned one.
func TestDialPinnedKeyType(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	server := startSSHServer(t, "hunter2", signer)
	r := remote{Host: "127.0.0.1", Port: server.addr.Port, User: "deploy", Auth: authPassword, HostKey: server.hostKey}
	d, err := dialRemote(context.Background(), r, sshCredentials{password: "hunter2"}) // betterleaks:allow the in-process test server's password
	if err != nil {
		t.Fatal(err)
	}
	_ = d.client.Close()
}

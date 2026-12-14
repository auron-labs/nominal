// Package sandbox creates and manages cloud machines at sandbox providers.
//
// A provider is one file that implements Client and registers itself:
//
//	var _ = Register(Provider{ID: "example", Name: "example.com", New: newExample})
package sandbox

import (
	"cmp"
	"context"
	"errors"
	"slices"
)

var (
	// ErrNotFound is wrapped by a Client when the machine it was asked about
	// doesn't exist.
	ErrNotFound = errors.New("sandbox not found")
	// ErrUnauthorized is wrapped by a Client when the provider refuses the key.
	ErrUnauthorized = errors.New("sandbox API key rejected")
)

// State is where a machine is in its life.
type State int

const (
	// StatePending is a machine being created or started.
	StatePending State = iota
	// StateRunning is a machine that is up.
	StateRunning
	// StateStopped is a machine that exists but is not running.
	StateStopped
	// StateFailed is a machine the provider gave up on.
	StateFailed
)

// Machine is a sandbox as its provider reports it.
type Machine struct {
	ID    string
	State State
	// Address is the machine's IP address, "" until it has one.
	Address string
	// Reason is why a machine failed, when the provider says.
	Reason string
}

// Access is how to reach a machine over SSH.
type Access struct {
	Host string
	Port int
	User string
	// HostKey is the SSH server's key in authorized_keys form, "" when the
	// provider doesn't say.
	HostKey string
}

// CreateRequest is a machine to create. Environment and Snapshot are "" for the
// provider's defaults.
type CreateRequest struct {
	Name        string
	Environment string
	Snapshot    string
}

// Options are what a new machine can be created with.
type Options struct {
	Environments       []string
	DefaultEnvironment string
	Snapshots          []string
}

// Client is a provider's API, signed in with one key. Its methods block.
type Client interface {
	// Verify checks that the key works.
	Verify(ctx context.Context) error
	Options(ctx context.Context) (Options, error)
	// Create asks for a machine that runs until it is deleted. It returns
	// before the machine is running.
	Create(ctx context.Context, req CreateRequest) (Machine, error)
	Machine(ctx context.Context, id string) (Machine, error)
	// Authorize lets publicKey, in authorized_keys form, sign in to a running
	// machine and returns how to reach it. The address and host key may differ
	// from those of an earlier call.
	Authorize(ctx context.Context, id, publicKey string) (Access, error)
	// Delete destroys the machine and its disk.
	Delete(ctx context.Context, id string) error
}

// Provider is a sandbox service.
type Provider struct {
	// ID is stored with the provider's sandboxes and settings.
	ID string
	// Name is the product's name, which is not translated.
	Name string
	// New makes a client that signs in with apiKey.
	New func(apiKey string) Client
}

var providers []Provider

// Register adds a provider. It is called while the package's variables are
// initialised.
func Register(p Provider) Provider {
	providers = append(providers, p)
	return p
}

// Providers lists the registered providers by name.
func Providers() []Provider {
	list := slices.Clone(providers)
	slices.SortFunc(list, func(a, b Provider) int { return cmp.Compare(a.Name, b.Name) })
	return list
}

// Lookup is the registered provider with id.
func Lookup(id string) (Provider, bool) {
	i := slices.IndexFunc(providers, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return providers[i], true
}

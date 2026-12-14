package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/auron-labs/mygo/framework/secrets"
)

// sandboxRecord is a sandbox the app created.
type sandboxRecord struct {
	ID int64
	// Provider is a sandbox.Provider's ID, and MachineID what it calls the
	// machine.
	Provider, MachineID string
	Name                string
	// Environment and Snapshot are what it was created with, "" for the
	// provider's defaults.
	Environment, Snapshot string
	// RemoteID is its saved remote, or 0.
	RemoteID int64
	Host     string
	// Ready is whether setup finished.
	Ready   bool
	Created time.Time
}

// sandboxSettings is what is saved for a provider. The API key itself is in the
// operating system's credential store.
type sandboxSettings struct {
	KeyHint               string
	Environment, Snapshot string
}

func sandboxKeyName(provider string) string { return "sandbox/" + provider + "/api-key" }

func (s *store) sandboxes(ctx context.Context) ([]sandboxRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, provider, machine_id, name, environment, snapshot, COALESCE(remote_id, 0), host, ready, created_at
		FROM sandboxes ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []sandboxRecord
	for rows.Next() {
		var r sandboxRecord
		var created int64
		if err := rows.Scan(&r.ID, &r.Provider, &r.MachineID, &r.Name, &r.Environment, &r.Snapshot, &r.RemoteID, &r.Host, &r.Ready, &created); err != nil {
			return nil, fmt.Errorf("read sandbox: %w", err)
		}
		r.Created = time.Unix(created, 0)
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	return list, nil
}

func (s *store) addSandbox(ctx context.Context, r sandboxRecord) (sandboxRecord, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO sandboxes (provider, machine_id, name, environment, snapshot, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		r.Provider, r.MachineID, r.Name, r.Environment, r.Snapshot, r.Created.Unix())
	if err != nil {
		return r, fmt.Errorf("save sandbox: %w", err)
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return r, fmt.Errorf("save sandbox: %w", err)
	}
	return r, nil
}

// updateSandbox saves what changes as a sandbox is set up and resumed.
func (s *store) updateSandbox(ctx context.Context, r sandboxRecord) error {
	var remoteID any
	if r.RemoteID != 0 {
		remoteID = r.RemoteID
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET remote_id = ?, host = ?, ready = ? WHERE id = ?`, remoteID, r.Host, r.Ready, r.ID); err != nil {
		return fmt.Errorf("save sandbox: %w", err)
	}
	return nil
}

func (s *store) removeSandbox(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sandboxes WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove sandbox: %w", err)
	}
	return nil
}

func (s *store) sandboxSettings(ctx context.Context) (map[string]sandboxSettings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, key_hint, environment, snapshot FROM sandbox_providers`)
	if err != nil {
		return nil, fmt.Errorf("list sandbox providers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	all := map[string]sandboxSettings{}
	for rows.Next() {
		var provider string
		var p sandboxSettings
		if err := rows.Scan(&provider, &p.KeyHint, &p.Environment, &p.Snapshot); err != nil {
			return nil, fmt.Errorf("read sandbox provider: %w", err)
		}
		all[provider] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sandbox providers: %w", err)
	}
	return all, nil
}

func (s *store) saveSandboxSettings(ctx context.Context, provider string, p sandboxSettings) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sandbox_providers (provider, key_hint, environment, snapshot) VALUES (?, ?, ?, ?)
		ON CONFLICT (provider) DO UPDATE SET key_hint = excluded.key_hint, environment = excluded.environment, snapshot = excluded.snapshot`,
		provider, p.KeyHint, p.Environment, p.Snapshot); err != nil {
		return fmt.Errorf("save sandbox provider: %w", err)
	}
	return nil
}

func (s *store) sandboxKey(ctx context.Context, provider string) (string, error) {
	b, err := s.secrets.Get(ctx, sandboxKeyName(provider))
	if errors.Is(err, secrets.ErrNotFound) {
		return "", fmt.Errorf("read API key: none is saved: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("read API key: %w", err)
	}
	return string(b), nil
}

func (s *store) setSandboxKey(ctx context.Context, provider, key string) error {
	if err := s.secrets.Set(ctx, sandboxKeyName(provider), []byte(key)); err != nil {
		return fmt.Errorf("save API key: %w", err)
	}
	return nil
}

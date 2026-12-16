package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/framework/secrets"
)

type authKind string

const (
	authKey      authKind = "key"
	authPassword authKind = "password"
)

// remote is a saved SSH server.
// labelProd is the label of a remote whose sessions ask before connecting.
const labelProd = "prod"

type remote struct {
	ID           int64
	Name         string
	Host         string
	Port         int
	User         string
	Auth         authKind
	IdentityFile string
	// HostKey is the server's key in authorized_keys form, pinned when the
	// remote was added.
	HostKey string
	// Label marks the environment: "", "dev", "staging" or labelProd.
	Label string
	// Herdr is whether herdr sessions are offered on this remote.
	Herdr bool
	// ProjectsPath is the folder whose subfolders the palette offers as herdr
	// projects, "" for none.
	ProjectsPath string
}

// address is how the interface names the remote's account: user@host, with
// the port when it isn't SSH's default.
func (r remote) address() string {
	if r.Port == defaultSSHPort {
		return r.User + "@" + r.Host
	}
	return r.User + "@" + hostPort(r.Host, r.Port)
}

// defaultSSHPort is the port addresses leave out.
const defaultSSHPort = 22

func hostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

// store persists remotes and sessions in SQLite, and remote passwords in the
// operating system's credential store.
type store struct {
	db      *sql.DB
	secrets secrets.SecretStore
}

func passwordKey(id int64) string { return "remote/" + strconv.FormatInt(id, 10) + "/password" }

func (s *store) remotes(ctx context.Context) ([]remote, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, host, port, user, auth, identity_file, host_key, label, herdr_enabled, projects_path FROM remotes ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("list remotes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []remote
	for rows.Next() {
		var r remote
		if err := rows.Scan(&r.ID, &r.Name, &r.Host, &r.Port, &r.User, &r.Auth, &r.IdentityFile, &r.HostKey, &r.Label, &r.Herdr, &r.ProjectsPath); err != nil {
			return nil, fmt.Errorf("read remote: %w", err)
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list remotes: %w", err)
	}
	return list, nil
}

// addRemote saves r, and its password when it signs in with one.
func (s *store) addRemote(ctx context.Context, r remote, password string) (remote, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO remotes (name, host, port, user, auth, identity_file, host_key, label, herdr_enabled, projects_path) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Name, r.Host, r.Port, r.User, r.Auth, r.IdentityFile, r.HostKey, r.Label, r.Herdr, r.ProjectsPath)
	if err != nil {
		return remote{}, fmt.Errorf("save remote: %w", err)
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return remote{}, fmt.Errorf("save remote: %w", err)
	}
	if r.Auth == authPassword {
		if err := s.secrets.Set(ctx, passwordKey(r.ID), []byte(password)); err != nil {
			_, delErr := s.db.ExecContext(ctx, `DELETE FROM remotes WHERE id = ?`, r.ID)
			return remote{}, errors.Join(fmt.Errorf("save password: %w", err), delErr)
		}
	}
	return r, nil
}

// updateRemote saves r's settings. A non-nil password replaces the saved one
// for a password remote; a remote that no longer uses a password loses it.
func (s *store) updateRemote(ctx context.Context, r remote, password *string) error {
	var old authKind
	if err := s.db.QueryRowContext(ctx, `SELECT auth FROM remotes WHERE id = ?`, r.ID).Scan(&old); err != nil {
		return fmt.Errorf("save remote: %w", err)
	}
	// The password goes first so a keychain failure leaves the remote as it was.
	if r.Auth == authPassword && password != nil {
		if err := s.secrets.Set(ctx, passwordKey(r.ID), []byte(*password)); err != nil {
			return fmt.Errorf("save password: %w", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE remotes SET name = ?, host = ?, port = ?, user = ?, auth = ?, identity_file = ?, host_key = ?, label = ?, herdr_enabled = ?, projects_path = ? WHERE id = ?`,
		r.Name, r.Host, r.Port, r.User, r.Auth, r.IdentityFile, r.HostKey, r.Label, r.Herdr, r.ProjectsPath, r.ID); err != nil {
		return fmt.Errorf("save remote: %w", err)
	}
	if old == authPassword && r.Auth != authPassword {
		if err := s.secrets.Delete(ctx, passwordKey(r.ID)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return fmt.Errorf("remove password: %w", err)
		}
	}
	return nil
}

func (s *store) setRemoteHerdr(ctx context.Context, id int64, on bool) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE remotes SET herdr_enabled = ? WHERE id = ?`, on, id); err != nil {
		return fmt.Errorf("save remote: %w", err)
	}
	return nil
}

// removeRemote deletes the remote and its saved password. Key files are the
// user's and stay.
func (s *store) removeRemote(ctx context.Context, r remote) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM remotes WHERE id = ?`, r.ID); err != nil {
		return fmt.Errorf("remove remote: %w", err)
	}
	if r.Auth == authPassword {
		if err := s.secrets.Delete(ctx, passwordKey(r.ID)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return fmt.Errorf("remove password: %w", err)
		}
	}
	return nil
}

func (s *store) password(ctx context.Context, id int64) (string, error) {
	b, err := s.secrets.Get(ctx, passwordKey(id))
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	return string(b), nil
}

// hiddenShells is the set of localShell keys the user hid from new sessions.
func (s *store) hiddenShells(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM hidden_shells`)
	if err != nil {
		return nil, fmt.Errorf("list hidden shells: %w", err)
	}
	defer func() { _ = rows.Close() }()
	hidden := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("read hidden shell: %w", err)
		}
		hidden[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list hidden shells: %w", err)
	}
	return hidden, nil
}

func (s *store) setShellHidden(ctx context.Context, key string, hidden bool) error {
	query := `DELETE FROM hidden_shells WHERE key = ?`
	if hidden {
		query = `INSERT OR IGNORE INTO hidden_shells (key) VALUES (?)`
	}
	if _, err := s.db.ExecContext(ctx, query, key); err != nil {
		return fmt.Errorf("save hidden shell: %w", err)
	}
	return nil
}

// customShells are the paths of the shells the user added.
func (s *store) customShells(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path FROM custom_shells ORDER BY path`)
	if err != nil {
		return nil, fmt.Errorf("list custom shells: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("read custom shell: %w", err)
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list custom shells: %w", err)
	}
	return paths, nil
}

func (s *store) addCustomShell(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO custom_shells (path) VALUES (?)`, path); err != nil {
		return fmt.Errorf("save shell: %w", err)
	}
	return nil
}

// removeCustomShell forgets the shell, and that it was hidden, so that adding
// it again shows it.
func (s *store) removeCustomShell(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM custom_shells WHERE path = ?`, path); err != nil {
		return fmt.Errorf("remove shell: %w", err)
	}
	return s.setShellHidden(ctx, path, false)
}

// savedTab is a tab as persisted: the folder each of its one or two terminals
// was last in, and how two share it.
type savedTab struct {
	Dirs []string
	// Vertical puts the second terminal under the first, and Split is the
	// first one's share in percent. Both are zero with one terminal.
	Vertical bool
	Split    int
	// Lead and Cross are set for a tab of three or four panes (see grid.go).
	Lead, Cross int
}

// savedSession is a session as persisted: where it runs and its tabs.
type savedSession struct {
	// Place is "local", "wsl:<distro>" or "remote:<id>".
	Place string
	// RemoteID is set for remote places and 0 otherwise.
	RemoteID int64
	// Kind is a localShell key, "ssh" or "herdr".
	Kind   string
	Folder string
	Tabs   []savedTab
	// Muted is whether its agents send no desktop notifications, and
	// MutedPanes the panes of a herdr or herdr-core session whose agents don't.
	Muted      bool
	MutedPanes []string
}

// sessions returns the saved sessions in sidebar order.
func (s *store) sessions(ctx context.Context) ([]savedSession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.place, COALESCE(s.remote_id, 0), s.kind, s.folder, s.muted, t.dir, t.second_dir, t.third_dir, t.fourth_dir,
			COALESCE(t.vertical, 0), COALESCE(t.split_percent, 0), COALESCE(t.lead_panes, 0), COALESCE(t.cross_percent, 0)
		FROM sessions s LEFT JOIN session_tabs t ON t.session_id = s.id
		ORDER BY s.position, s.id, t.position, t.id`)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []savedSession
	var lastID int64
	for rows.Next() {
		var id int64
		var ss savedSession
		var tab savedTab
		var dirs [maxPanes]sql.NullString
		if err := rows.Scan(&id, &ss.Place, &ss.RemoteID, &ss.Kind, &ss.Folder, &ss.Muted, &dirs[0], &dirs[1], &dirs[2], &dirs[3], &tab.Vertical, &tab.Split, &tab.Lead, &tab.Cross); err != nil {
			return nil, fmt.Errorf("read session: %w", err)
		}
		if len(list) == 0 || id != lastID {
			list = append(list, ss)
			lastID = id
		}
		if dirs[0].Valid {
			for _, dir := range dirs {
				if dir.Valid {
					tab.Dirs = append(tab.Dirs, dir.String)
				}
			}
			last := &list[len(list)-1]
			last.Tabs = append(last.Tabs, tab)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return list, s.loadMutedPanes(ctx, list)
}

// loadMutedPanes fills in the muted panes of the sessions, in the order
// sessions listed them.
func (s *store) loadMutedPanes(ctx context.Context, list []savedSession) error {
	rows, err := s.db.QueryContext(ctx, `SELECT m.pane, s.position FROM session_muted_panes m JOIN sessions s ON s.id = m.session_id ORDER BY s.position`)
	if err != nil {
		return fmt.Errorf("list muted panes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var pane string
		var position int
		if err := rows.Scan(&pane, &position); err != nil {
			return fmt.Errorf("read muted pane: %w", err)
		}
		if position < len(list) {
			list[position].MutedPanes = append(list[position].MutedPanes, pane)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list muted panes: %w", err)
	}
	return nil
}

// replaceSessions saves list as the whole set of sessions, atomically.
func (s *store) replaceSessions(ctx context.Context, list []savedSession) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save sessions: %w", err)
	}
	if err := insertSessions(ctx, tx, list); err != nil {
		return errors.Join(fmt.Errorf("save sessions: %w", err), tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save sessions: %w", err)
	}
	return nil
}

func insertSessions(ctx context.Context, tx *sql.Tx, list []savedSession) error {
	// session_tabs rows go with their session (ON DELETE CASCADE).
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("clear sessions: %w", err)
	}
	for i, ss := range list {
		var remoteID any
		if ss.RemoteID != 0 {
			remoteID = ss.RemoteID
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO sessions (place, remote_id, kind, folder, muted, position) VALUES (?, ?, ?, ?, ?, ?)`,
			ss.Place, remoteID, ss.Kind, ss.Folder, ss.Muted, i)
		if err != nil {
			return fmt.Errorf("insert session: %w", err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("insert session: %w", err)
		}
		for j, tab := range ss.Tabs {
			var dirs [maxPanes]any
			for k, dir := range tab.Dirs {
				dirs[k] = dir
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO session_tabs (session_id, position, dir, second_dir, third_dir, fourth_dir, vertical, split_percent, lead_panes, cross_percent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, j, dirs[0], dirs[1], dirs[2], dirs[3], tab.Vertical, tab.Split, tab.Lead, tab.Cross); err != nil {
				return fmt.Errorf("insert tab: %w", err)
			}
		}
		for _, pane := range ss.MutedPanes {
			if _, err := tx.ExecContext(ctx, `INSERT INTO session_muted_panes (session_id, pane) VALUES (?, ?)`, id, pane); err != nil {
				return fmt.Errorf("insert muted pane: %w", err)
			}
		}
	}
	return nil
}

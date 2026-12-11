-- +goose Up
ALTER TABLE remotes ADD COLUMN label TEXT NOT NULL DEFAULT '' CHECK (
    label IN ('', 'dev', 'staging', 'prod')
);
ALTER TABLE remotes ADD COLUMN herdr_enabled INTEGER NOT NULL DEFAULT 0 CHECK (
    herdr_enabled IN (0, 1)
);

-- Keyed by localShell.key().
CREATE TABLE hidden_shells (
    -- Renaming the column would break the shipped schema.
    key TEXT PRIMARY KEY -- noqa: RF04
);

CREATE TABLE sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    -- "local", "wsl:<distro>" or "remote:<id>".
    place TEXT NOT NULL,
    remote_id INTEGER REFERENCES remotes (id) ON DELETE CASCADE,
    -- A local shell key, "ssh" or "herdr".
    kind TEXT NOT NULL,
    folder TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL
);

CREATE TABLE session_tabs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    dir TEXT NOT NULL DEFAULT ''
);

DROP TABLE workspaces;

-- +goose Down
CREATE TABLE workspaces (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    code TEXT NOT NULL,
    color TEXT NOT NULL,
    position INTEGER NOT NULL
);
INSERT INTO workspaces (name, code, color, position) VALUES
    ('Default', 'DE', 'red', 0);

DROP TABLE session_tabs;
DROP TABLE sessions;
DROP TABLE hidden_shells;
ALTER TABLE remotes DROP COLUMN herdr_enabled;
ALTER TABLE remotes DROP COLUMN label;

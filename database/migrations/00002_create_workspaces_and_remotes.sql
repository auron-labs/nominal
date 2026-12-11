-- +goose Up
CREATE TABLE workspaces (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    code TEXT NOT NULL,
    color TEXT NOT NULL,
    position INTEGER NOT NULL
);

CREATE TABLE remotes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    port INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    user TEXT NOT NULL,
    auth TEXT NOT NULL CHECK (auth IN ('key', 'password')),
    identity_file TEXT NOT NULL DEFAULT '',
    -- The server's public key in authorized_keys form, pinned when the remote
    -- is added.
    host_key TEXT NOT NULL
);

-- A first launch has one workspace to open tabs in.
INSERT INTO workspaces (name, code, color, position) VALUES
    ('Default', 'DE', 'red', 0);

-- +goose Down
DROP TABLE remotes;
DROP TABLE workspaces;

-- +goose Up
CREATE TABLE sandbox_providers (
    provider TEXT PRIMARY KEY,
    -- The last characters of the API key in the keychain, '' when none is saved.
    key_hint TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT '',
    snapshot TEXT NOT NULL DEFAULT ''
);

CREATE TABLE sandboxes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider TEXT NOT NULL,
    -- The provider's id of the machine.
    machine_id TEXT NOT NULL,
    name TEXT NOT NULL,
    environment TEXT NOT NULL DEFAULT '',
    snapshot TEXT NOT NULL DEFAULT '',
    -- NULL until the machine is added to Remotes, or after it is removed there.
    remote_id INTEGER REFERENCES remotes (id) ON DELETE SET NULL,
    host TEXT NOT NULL DEFAULT '',
    -- Whether setup finished.
    ready INTEGER NOT NULL DEFAULT 0 CHECK (ready IN (0, 1)),
    -- Unix seconds.
    created_at INTEGER NOT NULL,
    UNIQUE (provider, machine_id)
);

-- +goose Down
DROP TABLE sandboxes;
DROP TABLE sandbox_providers;

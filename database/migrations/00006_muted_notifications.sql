-- +goose Up
-- Sessions and herdr panes whose agents send no desktop notifications.
ALTER TABLE sessions ADD COLUMN muted INTEGER NOT NULL DEFAULT 0;

CREATE TABLE session_muted_panes (
    session_id INTEGER NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    pane TEXT NOT NULL,
    PRIMARY KEY (session_id, pane)
);

-- +goose Down
DROP TABLE session_muted_panes;
ALTER TABLE sessions DROP COLUMN muted;

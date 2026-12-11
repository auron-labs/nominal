-- +goose Up
-- The folder on the remote whose subfolders the palette offers as herdr
-- projects.
ALTER TABLE remotes ADD COLUMN projects_path TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE remotes DROP COLUMN projects_path;

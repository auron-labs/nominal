-- +goose Up
-- The second terminal of a split tab: the folder it was in, NULL for a tab
-- with one terminal, whether it is under the first, and the first one's share
-- in percent.
ALTER TABLE session_tabs ADD COLUMN second_dir TEXT;
ALTER TABLE session_tabs ADD COLUMN vertical INTEGER NOT NULL DEFAULT 0 CHECK (
    vertical IN (0, 1)
);
ALTER TABLE session_tabs ADD COLUMN split_percent INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE session_tabs DROP COLUMN split_percent;
ALTER TABLE session_tabs DROP COLUMN vertical;
ALTER TABLE session_tabs DROP COLUMN second_dir;

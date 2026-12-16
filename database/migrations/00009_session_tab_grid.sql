-- +goose Up
-- The third and fourth terminals of a split tab, NULL when it has fewer, how
-- many terminals are in its first half, and the share in percent of the first
-- one of a half that holds two. 0 for a tab of two or fewer.
ALTER TABLE session_tabs ADD COLUMN third_dir TEXT;
ALTER TABLE session_tabs ADD COLUMN fourth_dir TEXT;
ALTER TABLE session_tabs ADD COLUMN lead_panes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE session_tabs ADD COLUMN cross_percent INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE session_tabs DROP COLUMN cross_percent;
ALTER TABLE session_tabs DROP COLUMN lead_panes;
ALTER TABLE session_tabs DROP COLUMN fourth_dir;
ALTER TABLE session_tabs DROP COLUMN third_dir;

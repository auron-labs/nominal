-- +goose Up
CREATE TABLE custom_shells (
    path TEXT PRIMARY KEY
);

-- +goose Down
DROP TABLE custom_shells;

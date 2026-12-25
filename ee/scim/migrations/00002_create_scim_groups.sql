-- +goose Up
-- +goose StatementBegin
CREATE TABLE eescim_groups (
    group_id uuid PRIMARY KEY REFERENCES teams (id) ON DELETE CASCADE,
    issuer text NOT NULL,
    external_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX eescim_groups_issuer ON eescim_groups (issuer, created_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE eescim_groups;
-- +goose StatementEnd

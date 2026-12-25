-- +goose Up
-- +goose StatementBegin
CREATE TABLE eescim_users (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    issuer text NOT NULL,
    user_name text NOT NULL,
    external_id text NOT NULL DEFAULT '',
    attributes jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX eescim_users_name ON eescim_users (issuer, lower(user_name));
CREATE INDEX eescim_users_external_id ON eescim_users (issuer, external_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE eescim_users;
-- +goose StatementEnd

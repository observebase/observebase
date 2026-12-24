-- +goose Up
-- +goose StatementBegin
CREATE TABLE eeaudit_links (
    n bigint PRIMARY KEY CHECK (n > 0),
    xid xid8 NOT NULL,
    seq bigint NOT NULL,
    event_id uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    digest bytea NOT NULL CHECK (octet_length(digest) = 32)
);

CREATE TABLE eeaudit_checkpoints (
    number bigint PRIMARY KEY CHECK (number > 0),
    last_link bigint NOT NULL CHECK (last_link > 0),
    hash bytea NOT NULL CHECK (octet_length(hash) = 32),
    dropped_before timestamptz,
    late_since timestamptz CHECK (late_since < signed_at),
    signed_at timestamptz NOT NULL,
    key_id text NOT NULL,
    signature bytea NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE eeaudit_checkpoints;
DROP TABLE eeaudit_links;
-- +goose StatementEnd

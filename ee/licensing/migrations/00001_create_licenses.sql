-- +goose Up
-- +goose StatementBegin
CREATE TABLE ee_licenses (
    payload_sha256 bytea PRIMARY KEY CHECK (octet_length(payload_sha256) = 32),
    file bytea NOT NULL CHECK (octet_length(file) <= 16384),
    source text NOT NULL CHECK (source IN ('file', 'upload')),
    loaded_at timestamptz NOT NULL,
    refused_since timestamptz
);

CREATE TABLE ee_license_clock (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    latest timestamptz,
    read_at timestamptz,
    over_limit_since timestamptz
);

INSERT INTO ee_license_clock DEFAULT VALUES;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE ee_license_clock;
DROP TABLE ee_licenses;
-- +goose StatementEnd

-- +goose Up
ALTER TABLE webhooks
    ADD COLUMN allow_private boolean DEFAULT false NOT NULL,
    ADD COLUMN private_granted boolean DEFAULT false NOT NULL,
    ADD CONSTRAINT webhooks_private_check CHECK (allow_private OR NOT private_granted),
    DROP CONSTRAINT webhooks_url_check,
    ADD CONSTRAINT webhooks_url_check CHECK (octet_length(url) <= 2048 AND (url LIKE 'https://%' OR (allow_private AND url LIKE 'http://%')));

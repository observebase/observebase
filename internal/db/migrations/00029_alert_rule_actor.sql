-- +goose Up
-- +goose StatementBegin
ALTER TABLE activity DROP CONSTRAINT activity_actor_kind_check;

ALTER TABLE activity ADD CONSTRAINT activity_actor_kind_check CHECK ((actor_kind = ANY (ARRAY['user'::text, 'service_account'::text, 'alert_rule'::text])));
-- +goose StatementEnd

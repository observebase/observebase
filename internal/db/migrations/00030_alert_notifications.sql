-- +goose Up
ALTER TABLE notifications ADD COLUMN alert_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL;

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;

ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind = ANY (ARRAY['test'::text, 'alert'::text]));

ALTER TABLE notifications ADD CONSTRAINT notifications_alert_ids_check CHECK ((kind = 'alert'::text) = (cardinality(alert_ids) > 0));

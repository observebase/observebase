-- +goose Up
-- +goose StatementBegin
ALTER TABLE alerts
    ADD COLUMN recovery text,
    ADD COLUMN recovery_at timestamp with time zone,
    ADD CONSTRAINT alerts_recovery_check CHECK ((recovery = ANY (ARRAY['pending'::text, 'recovered'::text, 'not_recovered'::text, 'unknown'::text]))),
    ADD CONSTRAINT alerts_recovery_at_check CHECK (((recovery IS NULL) = (recovery_at IS NULL)));

CREATE INDEX alerts_recovery_due_idx ON alerts USING btree (workspace_id, recovery_at) WHERE (recovery = 'pending'::text);
-- +goose StatementEnd

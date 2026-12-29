-- +goose Up
ALTER TABLE agents ALTER COLUMN cost_cap_usd DROP NOT NULL;
ALTER TABLE agents ALTER COLUMN monthly_cap_usd DROP NOT NULL;
UPDATE agents SET cost_cap_usd = NULL WHERE kind = 'custom' AND cost_cap_usd = 1;

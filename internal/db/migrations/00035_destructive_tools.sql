-- +goose Up
-- +goose StatementBegin
ALTER TABLE mcp_source_tools ADD COLUMN destructive boolean DEFAULT false NOT NULL, ADD COLUMN seen_destructive boolean;

ALTER TABLE action_requests ADD COLUMN destructive boolean DEFAULT false NOT NULL;
-- +goose StatementEnd

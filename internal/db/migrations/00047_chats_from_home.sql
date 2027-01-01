-- +goose Up
ALTER TABLE conversations ADD COLUMN was_home_chat boolean NOT NULL DEFAULT false;
UPDATE conversations SET was_home_chat = true WHERE visibility = 'private' AND subject_kind = 'dashboard';

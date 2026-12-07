-- +goose Up
ALTER TABLE attempts ADD COLUMN executor TEXT NOT NULL DEFAULT 'local'
  CHECK(executor IN ('local','kubernetes'));
ALTER TABLE attempts ADD COLUMN log_tail TEXT;
ALTER TABLE attempts ADD COLUMN log_error TEXT;

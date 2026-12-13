-- +goose Up
ALTER TABLE report_months ADD COLUMN duration_ms INTEGER CHECK (duration_ms >= 0);
ALTER TABLE report_months ADD COLUMN duration_known_plays INTEGER CHECK (duration_known_plays >= 0);
ALTER TABLE report_rankings ADD COLUMN duration_ms INTEGER CHECK (duration_ms >= 0);
ALTER TABLE report_rankings ADD COLUMN duration_known_plays INTEGER CHECK (duration_known_plays >= 0);

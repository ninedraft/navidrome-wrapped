-- +goose Up
PRAGMA defer_foreign_keys = ON;

CREATE TABLE listeners_new (
    navidrome_username TEXT COLLATE NOCASE UNIQUE,
    listener_uuid      TEXT NOT NULL PRIMARY KEY CHECK (listener_uuid IS uuid_str(listener_uuid))
) STRICT;

INSERT INTO listeners_new (navidrome_username, listener_uuid)
SELECT navidrome_username, listener_uuid FROM listeners;
DROP TABLE listeners;
ALTER TABLE listeners_new RENAME TO listeners;

-- Validate the rebuilt references before clearing the deferred DROP TABLE violations.
CREATE TEMP TABLE listener_migration_check (valid INTEGER CHECK (valid = 1));
INSERT INTO listener_migration_check VALUES (NOT EXISTS (SELECT 1 FROM pragma_foreign_key_check));
DROP TABLE listener_migration_check;
PRAGMA defer_foreign_keys = OFF;

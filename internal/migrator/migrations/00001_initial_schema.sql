-- +goose Up
CREATE TABLE listeners (
    navidrome_username TEXT NOT NULL COLLATE NOCASE PRIMARY KEY,
    listener_uuid      TEXT NOT NULL UNIQUE CHECK (listener_uuid IS uuid_str(listener_uuid))
) STRICT;

CREATE TABLE reports (
    listener_uuid     TEXT    NOT NULL REFERENCES listeners (listener_uuid),
    year              INTEGER NOT NULL CHECK (year BETWEEN 1 AND 9999),
    schema_version    INTEGER NOT NULL CHECK (schema_version = 1),
    generated_at_unix INTEGER NOT NULL CHECK (generated_at_unix BETWEEN 0 AND 253402300799999),
    timezone          TEXT    NOT NULL,
    first_play_unix   INTEGER,
    total_plays       INTEGER NOT NULL CHECK (total_plays >= 0),
    unique_tracks     INTEGER NOT NULL CHECK (unique_tracks BETWEEN 0 AND total_plays),
    unresolved_plays  INTEGER NOT NULL CHECK (unresolved_plays BETWEEN 0 AND total_plays),
    PRIMARY KEY (listener_uuid, year)
) STRICT;

CREATE TABLE report_months (
    listener_uuid TEXT    NOT NULL,
    year          INTEGER NOT NULL,
    month         INTEGER NOT NULL CHECK (month BETWEEN 1 AND 12),
    plays         INTEGER NOT NULL CHECK (plays >= 0),
    PRIMARY KEY (listener_uuid, year, month),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

CREATE TABLE blobs (
    id       BLOB NOT NULL PRIMARY KEY CHECK (length(id) = 32),
    mimetype TEXT NOT NULL CHECK (length(mimetype) > 0),
    blob     BLOB NOT NULL CHECK (length(blob) > 0)
) STRICT;

CREATE TABLE report_rankings (
    listener_uuid TEXT    NOT NULL,
    year          INTEGER NOT NULL,
    kind          TEXT    NOT NULL CHECK (kind IN ('track', 'artist', 'album')),
    rank          INTEGER NOT NULL CHECK (rank BETWEEN 1 AND 20),
    name          TEXT    NOT NULL,
    artist_name   TEXT,
    plays         INTEGER NOT NULL CHECK (plays > 0),
    cover_blob_id BLOB    REFERENCES blobs (id),
    CHECK (cover_blob_id IS NULL OR kind IN ('track', 'album')),
    PRIMARY KEY (listener_uuid, year, kind, rank),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

CREATE INDEX report_rankings_cover_blob_idx ON report_rankings (cover_blob_id);

-- +goose Down

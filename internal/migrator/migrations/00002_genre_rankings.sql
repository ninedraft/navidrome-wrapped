-- +goose Up
CREATE TABLE report_rankings_new (
    listener_uuid TEXT    NOT NULL,
    year          INTEGER NOT NULL,
    kind          TEXT    NOT NULL CHECK (kind IN ('track', 'artist', 'album', 'genre')),
    rank          INTEGER NOT NULL CHECK (rank BETWEEN 1 AND 20),
    name          TEXT    NOT NULL,
    artist_name   TEXT,
    plays         INTEGER NOT NULL CHECK (plays > 0),
    cover_blob_id BLOB    REFERENCES blobs (id),
    CHECK (cover_blob_id IS NULL OR kind IN ('track', 'album')),
    PRIMARY KEY (listener_uuid, year, kind, rank),
    FOREIGN KEY (listener_uuid, year) REFERENCES reports (listener_uuid, year) ON DELETE CASCADE
) STRICT;

INSERT INTO report_rankings_new (listener_uuid, year, kind, rank, name, artist_name, plays, cover_blob_id)
SELECT listener_uuid, year, kind, rank, name, artist_name, plays, cover_blob_id FROM report_rankings;
DROP TABLE report_rankings;
ALTER TABLE report_rankings_new RENAME TO report_rankings;
CREATE INDEX report_rankings_cover_blob_idx ON report_rankings (cover_blob_id);

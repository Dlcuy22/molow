-- Version 16: store structured ordered artist credits per track so multi-artist
-- tracks deduplicate cleanly and each credited artist can link upstream.
CREATE TABLE IF NOT EXISTS track_artist (
	library_id TEXT NOT NULL,
	native_id  TEXT NOT NULL,
	pos        INTEGER NOT NULL,
	name       TEXT NOT NULL,
	artist_id  TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (library_id, native_id, pos),
	FOREIGN KEY (library_id, native_id) REFERENCES track(library_id, native_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_track_artist_lib_aid ON track_artist(library_id, artist_id) WHERE artist_id <> '';
CREATE INDEX IF NOT EXISTS idx_track_artist_lib_name ON track_artist(library_id, name COLLATE NOCASE);

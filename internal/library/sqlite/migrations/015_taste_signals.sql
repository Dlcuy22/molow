-- Version 15: record short-lived early skips so taste and recommendations avoid
-- tracks and artists the listener skips right away.
CREATE TABLE IF NOT EXISTS skip_event (
	id         INTEGER PRIMARY KEY,
	library_id TEXT NOT NULL REFERENCES library(id) ON DELETE CASCADE,
	ref        TEXT NOT NULL,
	artist     TEXT NOT NULL DEFAULT '',
	skipped_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS skip_event_library_at ON skip_event(library_id, skipped_at DESC);

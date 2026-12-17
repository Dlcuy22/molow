-- Version 13: play events carry a snapshot of the track as played, so history
-- survives catalogue edits, plus origin and remote fields for upstream rows.
CREATE TABLE play_event_new (
	id                 INTEGER PRIMARY KEY,
	track_id           INTEGER REFERENCES track(id) ON DELETE SET NULL,
	library_id         TEXT NOT NULL DEFAULT '',
	ref                TEXT NOT NULL DEFAULT '',
	title              TEXT NOT NULL DEFAULT '',
	artist             TEXT NOT NULL DEFAULT '',
	album              TEXT NOT NULL DEFAULT '',
	cover_id           TEXT NOT NULL DEFAULT '',
	image_url          TEXT NOT NULL DEFAULT '',
	duration_ms        INTEGER NOT NULL DEFAULT 0,
	started_at         INTEGER NOT NULL,
	played_ms          INTEGER NOT NULL DEFAULT 0,
	completed          INTEGER NOT NULL DEFAULT 0,
	origin             TEXT NOT NULL DEFAULT 'local',
	remote_token       TEXT,
	remote_label       TEXT NOT NULL DEFAULT '',
	remote_order       INTEGER NOT NULL DEFAULT 0,
	remote_account_key TEXT NOT NULL DEFAULT '',
	utc_offset_minutes INTEGER
);

INSERT INTO play_event_new (
	id, track_id, library_id, ref, title, artist, album, cover_id, image_url,
	duration_ms, started_at, played_ms, completed
)
SELECT e.id, e.track_id, t.library_id,
       CASE WHEN t.kind = 'local' THEN COALESCE((SELECT f.path FROM track_file f WHERE f.track_id = t.id ORDER BY f.path LIMIT 1), '')
            WHEN t.kind <> '' THEN t.kind || ':' || t.native_id
            ELSE '' END,
       t.title, t.artist, t.album, t.cover_id, t.thumbnail_url, t.duration_ms,
       e.started_at, e.played_ms, e.completed
FROM play_event e
JOIN track t ON t.id = e.track_id;

DROP TABLE play_event;
ALTER TABLE play_event_new RENAME TO play_event;

CREATE UNIQUE INDEX play_event_remote_token ON play_event(remote_token);
CREATE INDEX play_event_started ON play_event(started_at DESC, remote_order DESC, id DESC);
CREATE INDEX play_event_library_started ON play_event(library_id, started_at DESC);

-- Version 14: preserve compatibility with existing dev databases whose
-- user_version was already set to 14 after play history changes.
CREATE INDEX IF NOT EXISTS play_event_library_started ON play_event(library_id, started_at DESC);

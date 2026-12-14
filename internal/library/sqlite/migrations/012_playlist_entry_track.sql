-- Version 12: index playlist entries by track so orphan pruning seeks instead
-- of scanning every entry for every track.
CREATE INDEX IF NOT EXISTS playlist_entry_track ON playlist_entry(track_id);

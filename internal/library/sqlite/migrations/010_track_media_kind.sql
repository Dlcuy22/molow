-- Version 10: persist resolved remote media classification ('song' vs 'video')
-- on tracks so song playback never fetches or renders a video stream over covers.

ALTER TABLE track ADD COLUMN media_kind TEXT NOT NULL DEFAULT '';

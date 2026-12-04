-- Version 11: reset song media_kind values that were inferred from ytm-go
-- browse/search heuristics instead of authoritative InnerTube musicVideoType.

UPDATE track SET media_kind = '' WHERE media_kind = 'song';

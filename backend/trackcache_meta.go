package backend

import (
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
)

// ytmCacheMeta builds the pair written when a YouTube Music track finishes
// downloading. The ref carries the library scope, so the cached list can group
// entries per library without a second lookup.
func ytmCacheMeta(ref string, t ytmTrack) trackcache.Meta {
	kind, libID, native, ok := library.ParseRemoteRef(ref)
	if !ok {
		return trackcache.Meta{}
	}

	return trackcache.Meta{
		Ref:          ref,
		LibraryID:    libID,
		Kind:         string(kind),
		NativeID:     firstNonEmpty(t.ID, native),
		Title:        t.Title,
		Artist:       t.Artist,
		Album:        t.Album,
		DurationMs:   t.DurationMs,
		CoverID:      t.CoverID,
		ThumbnailURL: t.ThumbnailURL,
		MediaKind:    t.MediaKind,
	}
}

// trackCacheMeta builds the pair for a catalogued track, used by providers
// whose metadata already lives in SQLite.
func trackCacheMeta(ref string, tr library.Track) trackcache.Meta {
	kind, libID, native, ok := library.ParseRemoteRef(ref)
	if !ok {
		return trackcache.Meta{}
	}

	return trackcache.Meta{
		Ref:        ref,
		LibraryID:  libID,
		Kind:       string(kind),
		NativeID:   firstNonEmpty(tr.NativeID, native),
		Title:      tr.Title,
		Artist:     tr.Artist,
		Album:      tr.Album,
		DurationMs: tr.DurationMs,
		CoverID:    tr.CoverID,
		MediaKind:  "",
	}
}

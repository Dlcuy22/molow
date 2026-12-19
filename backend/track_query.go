package backend

import (
	"errors"
	"os"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
)

func (s *PlayerService) availableOffline(ref string) bool {
	if dk := downloadKeyFor(ref); dk != "" && s.downloads != nil && s.downloads.Has(dk) {
		return true
	}
	if key := cacheKeyFor(ref); key != "" && s.tracks != nil {
		return s.tracks.Has(key)
	}
	if ref == "" {
		return false
	}
	info, err := os.Stat(ref)
	return err == nil && info.Mode().IsRegular()
}

func (s *PlayerService) LibraryTrackQuery(id string, q sqlite.TrackQuery, limit, offset int) (library.Page, error) {
	store, ok := s.libraryStore()
	if !ok {
		return library.Page{}, errors.New("library unavailable")
	}
	items, total, err := store.QueryTracks(id, q, limit, offset, s.availableOffline)
	if err != nil {
		return library.Page{}, err
	}
	return library.Page{Shelves: []library.Shelf{{
		ID: "tracks", Title: "Songs", Kind: "tracks", Layout: "list", Items: items, Total: total, Cursor: ytmNextCursor(offset+len(items), total),
	}}}, nil
}

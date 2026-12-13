package backend

import (
	"fmt"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
)

const (
	// cachedPlaylistID is the stable id of the list built from the track cache.
	// It never reaches a provider, so it cannot collide with a stored row.
	cachedPlaylistID   = "__cached__"
	cachedPlaylistName = "Cached Tracks"
)

func isCachedPlaylist(id string) bool { return id == cachedPlaylistID }

func cachedPlaylistError() error {
	return fmt.Errorf("library: %q is built from the cache and cannot be edited", cachedPlaylistName)
}

// cachedEntries lists the tracks cached for one library, newest download first.
// The cache is shared by every library, so the pair's library id is the filter.
func (s *PlayerService) cachedEntries(libraryID string) []trackcache.Entry {
	if s == nil || s.tracks == nil || libraryID == "" {
		return nil
	}
	all := s.tracks.Entries()
	out := make([]trackcache.Entry, 0, len(all))
	for _, entry := range all {
		if entry.Meta.LibraryID != libraryID {
			continue
		}
		out = append(out, entry)
	}

	return out
}

// cachedPlaylist describes the library's cached tracks as a read-only playlist.
// It reports false when nothing is cached, so an empty card never shows.
func (s *PlayerService) cachedPlaylist(libraryID string) (library.Playlist, bool) {
	entries := s.cachedEntries(libraryID)
	if len(entries) == 0 {
		return library.Playlist{}, false
	}
	pl := library.Playlist{
		ID:          cachedPlaylistID,
		LibraryID:   libraryID,
		Name:        cachedPlaylistName,
		Description: "Tracks saved on this device",
		TrackCount:  len(entries),
		Owned:       false,
		Virtual:     true,
	}
	seen := make(map[string]struct{}, 4)
	for _, entry := range entries {
		cover := entry.Meta.CoverID
		if cover == "" {
			continue
		}
		if _, dup := seen[cover]; dup {
			continue
		}
		seen[cover] = struct{}{}
		if pl.CoverID == "" {
			pl.CoverID = cover
		}
		pl.CoverIDs = append(pl.CoverIDs, cover)
		if len(pl.CoverIDs) == 4 {
			break
		}
	}

	return pl, true
}

// cachedPlaylistPage serves the cached tracks as one shelf, in download order.
func (s *PlayerService) cachedPlaylistPage(libraryID string) library.Page {
	entries := s.cachedEntries(libraryID)
	items := make([]library.Track, 0, len(entries))
	for _, entry := range entries {
		items = append(items, s.cachedTrack(libraryID, entry))
	}

	return library.Page{Shelves: []library.Shelf{{
		ID:     "tracks",
		Title:  cachedPlaylistName,
		Layout: "list",
		Kind:   "tracks",
		Items:  items,
		Total:  len(items),
	}}}
}

// cachedTrack turns a pair into a browse row that plays from the cache.
func (s *PlayerService) cachedTrack(libraryID string, entry trackcache.Entry) library.Track {
	m := entry.Meta
	tr := library.Track{
		Ref:        m.Ref,
		LibraryID:  firstNonEmpty(m.LibraryID, libraryID),
		Kind:       library.Kind(m.Kind),
		NativeID:   m.NativeID,
		Title:      firstNonEmpty(m.Title, m.NativeID),
		Artist:     m.Artist,
		Album:      m.Album,
		DurationMs: m.DurationMs,
		CoverID:    m.CoverID,
		Flags:      library.FlagPlayable,
	}
	if store, ok := s.libraryStore(); ok {
		if liked, err := store.Liked(m.Ref); err == nil {
			tr.Liked = liked
		}
	}

	return tr
}

// injectCachedPlaylist prepends the cached list to a page's playlist shelf,
// creating the shelf when the library has no playlists yet.
func (s *PlayerService) injectCachedPlaylist(libraryID string, page library.Page) library.Page {
	pl, ok := s.cachedPlaylist(libraryID)
	if !ok {
		return page
	}
	for i := range page.Shelves {
		shelf := &page.Shelves[i]
		if shelf.Kind != "playlists" {
			continue
		}
		shelf.Playlists = append([]library.Playlist{pl}, shelf.Playlists...)
		shelf.Total = len(shelf.Playlists)

		return page
	}
	page.Shelves = append([]library.Shelf{{
		ID:        "playlists",
		Title:     "Playlists",
		Layout:    "grid",
		Kind:      "playlists",
		Playlists: []library.Playlist{pl},
		Total:     1,
	}}, page.Shelves...)

	return page
}

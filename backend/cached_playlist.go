package backend

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
)

const (
	// cachedPlaylistID is the stable id of the list built from the track cache.
	// It never reaches a provider, so it cannot collide with a stored row.
	cachedPlaylistID   = "__cached__"
	cachedPlaylistName = "Cached Tracks"

	// cachedCoverFetchTimeout bounds one artwork lookup when the list opens.
	cachedCoverFetchTimeout = 10 * time.Second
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
	s.resolveMissingCachedCovers(entries)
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

// resolveMissingCachedCovers downloads artwork for entries missing it on disk
// and writes resolved covers back to their pairs.
func (s *PlayerService) resolveMissingCachedCovers(entries []trackcache.Entry) {
	if s == nil || s.art == nil || s.tracks == nil || len(entries) == 0 {
		return
	}
	missing := make([]int, 0, len(entries))
	for i := range entries {
		if entries[i].Meta.CoverID == "" || !s.art.Has(entries[i].Meta.CoverID) {
			missing = append(missing, i)
		}
	}
	if len(missing) == 0 {
		return
	}

	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}

	s.learnMissingYTMThumbs(parent, entries, missing)
	cidByURL := s.fetchCachedCoverURLs(parent, entries, missing)
	cidByIndex := s.fetchMissingNavidromeCovers(parent, entries, missing)

	for _, i := range missing {
		entry := &entries[i]
		cid := ""
		if entry.Meta.ThumbnailURL != "" {
			cid = cidByURL[entry.Meta.ThumbnailURL]
		}
		if cid == "" {
			cid = cidByIndex[i]
		}
		if cid == "" || cid == entry.Meta.CoverID {
			continue
		}
		entry.Meta.CoverID = cid
		if err := s.tracks.PutMeta(entry.Key, entry.Meta); err != nil {
			s.logger().Debug("trackcache: meta write failed", "id", entry.Key, "error", err)
		}
	}
}

// learnMissingYTMThumbs fills thumbnail URLs through the playback song lookup.
func (s *PlayerService) learnMissingYTMThumbs(parent context.Context, entries []trackcache.Entry, missing []int) {
	if s.ytmProv == nil || s.ytmProv.index == nil {
		return
	}
	work := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < ytmCoverWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				entry := &entries[i]
				m := entry.Meta
				if m.Kind != string(library.KindYTM) || m.ThumbnailURL != "" {
					continue
				}
				s.ytmProv.index.put(ytmTrack{
					ID:           firstNonEmpty(m.NativeID, ytmID(m.Ref)),
					Title:        m.Title,
					Artist:       m.Artist,
					Album:        m.Album,
					DurationMs:   m.DurationMs,
					CoverID:      m.CoverID,
					ThumbnailURL: m.ThumbnailURL,
					MediaKind:    m.MediaKind,
				})
				ctx, cancel := context.WithTimeout(parent, cachedCoverFetchTimeout)
				t := s.ytmProv.hydrateSongMeta(ctx, m.Ref)
				cancel()

				changed := false
				if t.ThumbnailURL != "" && t.ThumbnailURL != entry.Meta.ThumbnailURL {
					entry.Meta.ThumbnailURL = t.ThumbnailURL
					changed = true
				}
				if t.Album != "" && entry.Meta.Album == "" {
					entry.Meta.Album = t.Album
					changed = true
				}
				if t.CoverID != "" && t.CoverID != entry.Meta.CoverID && s.art.Has(t.CoverID) {
					entry.Meta.CoverID = t.CoverID
					changed = true
				}
				if changed {
					if err := s.tracks.PutMeta(entry.Key, entry.Meta); err != nil {
						s.logger().Debug("trackcache: meta write failed", "id", entry.Key, "error", err)
					}
				}
			}
		}()
	}
	for _, i := range missing {
		work <- i
	}
	close(work)
	wg.Wait()
}

// fetchCachedCoverURLs stores each distinct known thumbnail once, by URL.
func (s *PlayerService) fetchCachedCoverURLs(parent context.Context, entries []trackcache.Entry, missing []int) map[string]string {
	if s.ytmProv == nil {
		return nil
	}
	distinct := make([]string, 0, len(missing))
	seen := make(map[string]struct{}, len(missing))
	for _, i := range missing {
		m := entries[i].Meta
		url := m.ThumbnailURL
		if m.Kind != string(library.KindYTM) || url == "" {
			continue
		}
		if _, dup := seen[url]; dup {
			continue
		}
		seen[url] = struct{}{}
		distinct = append(distinct, url)
	}
	if len(distinct) == 0 {
		return nil
	}

	covers := make([]string, len(distinct))
	work := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < ytmCoverWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				ctx, cancel := context.WithTimeout(parent, cachedCoverFetchTimeout)
				data := s.ytmProv.thumbFor(ctx, distinct[i])
				cancel()
				if len(data) == 0 {
					continue
				}
				if cid, err := s.art.Put(data); err == nil {
					covers[i] = cid
				}
			}
		}()
	}
	for i := range distinct {
		work <- i
	}
	close(work)
	wg.Wait()

	out := make(map[string]string, len(distinct))
	for i, url := range distinct {
		if covers[i] != "" {
			out[url] = covers[i]
		}
	}

	return out
}

// fetchMissingNavidromeCovers returns a cover id by entry index.
func (s *PlayerService) fetchMissingNavidromeCovers(parent context.Context, entries []trackcache.Entry, missing []int) []string {
	out := make([]string, len(entries))
	mgr := s.navidromeManager()
	if mgr == nil {
		return out
	}
	work := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < ytmCoverWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				entry := &entries[i]
				if entry.Meta.Kind != string(library.KindNavidrome) {
					continue
				}
				client, songID, ok := mgr.clientForRef(entry.Meta.Ref)
				if !ok || client == nil {
					continue
				}
				ctx, cancel := context.WithTimeout(parent, cachedCoverFetchTimeout)
				song, err := client.GetSong(ctx, songID)
				if err != nil || song.CoverArt == "" {
					cancel()
					continue
				}
				data, _, err := client.GetCoverArt(ctx, song.CoverArt, 512)
				cancel()
				if err != nil || len(data) == 0 {
					continue
				}
				if cid, err := s.art.Put(data); err == nil {
					out[i] = cid
				}
			}
		}()
	}
	for _, i := range missing {
		work <- i
	}
	close(work)
	wg.Wait()

	return out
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

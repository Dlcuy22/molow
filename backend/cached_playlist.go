package backend

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/dlcuy22/molow/internal/downloadtrack"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
)

const (
	// cachedPlaylistID and downloadedPlaylistID name virtual auto playlists
	// that never reach a provider so they cannot collide with stored rows.
	cachedPlaylistID       = "__cached__"
	cachedPlaylistName     = "Cached Tracks"
	downloadedPlaylistID   = "__downloaded__"
	downloadedPlaylistName = "Downloaded"

	// cachedCoverFetchTimeout bounds one artwork lookup when the list opens.
	cachedCoverFetchTimeout = 10 * time.Second
)

func isAutoPlaylist(id string) bool {
	return id == cachedPlaylistID || id == downloadedPlaylistID
}

func autoPlaylistError(id string) error {
	if id == downloadedPlaylistID {
		return fmt.Errorf("library: %q is built from downloads and cannot be edited", downloadedPlaylistName)
	}
	return fmt.Errorf("library: %q is built from the cache and cannot be edited", cachedPlaylistName)
}

func (s *PlayerService) downloadedEntries(libraryID string) []downloadtrack.Entry {
	if s == nil || s.downloads == nil || libraryID == "" {
		return nil
	}
	all := s.downloads.Entries()
	out := make([]downloadtrack.Entry, 0, len(all))
	seen := make(map[string]struct{}, len(all))
	for _, entry := range all {
		entLib := entry.LibraryID
		if entLib == "" {
			_, entLib, _, _ = library.ParseRemoteRef(entry.Ref)
		}
		if entLib != libraryID {
			continue
		}
		key := entry.Key
		if key == "" {
			key = downloadKeyFor(entry.Ref)
		}
		if key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		out = append(out, entry)
	}

	return out
}

func collectPlaylistCovers(trackCovers []string) (string, []string) {
	seen := make(map[string]struct{}, 4)
	var first string
	var list []string
	for _, cover := range trackCovers {
		if cover == "" {
			continue
		}
		if _, dup := seen[cover]; dup {
			continue
		}
		seen[cover] = struct{}{}
		if first == "" {
			first = cover
		}
		list = append(list, cover)
		if len(list) == 4 {
			break
		}
	}
	return first, list
}

func (s *PlayerService) downloadedTrack(libraryID string, entry downloadtrack.Entry) library.Track {
	tags := downloadtrack.ReadFileTags(entry.Path)
	kind, refLib, native, ok := library.ParseRemoteRef(entry.Ref)
	if !ok && isYTMRef(entry.Ref) {
		kind = library.KindYTM
		native = ytmID(entry.Ref)
	}
	tr := library.Track{
		Ref:        entry.Ref,
		LibraryID:  firstNonEmpty(entry.LibraryID, refLib, libraryID),
		Kind:       kind,
		NativeID:   native,
		Title:      tags.Title,
		Artist:     tags.Artist,
		Album:      tags.Album,
		DurationMs: tags.DurationMs,
		Flags:      library.FlagPlayable,
	}
	if store, ok := s.libraryStore(); ok {
		if cat, found, err := store.TrackByRef(entry.Ref); err == nil && found && cat.Ref != "" {
			tr.Title = firstNonEmpty(tr.Title, cat.Title)
			tr.Artist = firstNonEmpty(tr.Artist, cat.Artist)
			tr.Album = firstNonEmpty(tr.Album, cat.Album)
			tr.CoverID = cat.CoverID
			tr.Liked = cat.Liked
			if tr.DurationMs <= 0 {
				tr.DurationMs = cat.DurationMs
			}
			if tr.NativeID == "" {
				tr.NativeID = cat.NativeID
			}
		} else if liked, err := store.Liked(entry.Ref); err == nil {
			tr.Liked = liked
		}
	}
	if tr.DurationMs <= 0 {
		tr.DurationMs = downloadtrack.ReadFileDurationMs(entry.Path)
	}
	if len(tags.Cover) > 0 && s.art != nil && (tr.CoverID == "" || !s.art.Has(tr.CoverID)) {
		if cid, err := s.art.Put(tags.Cover); err == nil && cid != "" {
			tr.CoverID = cid
		}
	}
	tr.Title = firstNonEmpty(tr.Title, tr.NativeID, entry.Ref)

	return tr
}

func (s *PlayerService) downloadedPlaylist(libraryID string) (library.Playlist, bool) {
	entries := s.downloadedEntries(libraryID)
	if len(entries) == 0 {
		return library.Playlist{}, false
	}
	covers := make([]string, 0, 4)
	seenCovers := make(map[string]bool, 4)
	for _, entry := range entries {
		cid := ""
		if store, ok := s.libraryStore(); ok {
			if cat, found, err := store.TrackByRef(entry.Ref); err == nil && found {
				cid = cat.CoverID
			}
		}
		if (cid == "" || (s.art != nil && !s.art.Has(cid))) && s.art != nil {
			if tags := downloadtrack.ReadFileTags(entry.Path); len(tags.Cover) > 0 {
				if id, err := s.art.Put(tags.Cover); err == nil {
					cid = id
				}
			}
		}
		if cid == "" || seenCovers[cid] {
			continue
		}
		seenCovers[cid] = true
		covers = append(covers, cid)
		if len(covers) >= 4 {
			break
		}
	}
	coverID, coverIDs := collectPlaylistCovers(covers)

	return library.Playlist{
		ID:          downloadedPlaylistID,
		LibraryID:   libraryID,
		Name:        downloadedPlaylistName,
		Description: "Tracks downloaded on this device",
		CoverID:     coverID,
		CoverIDs:    coverIDs,
		TrackCount:  len(entries),
		Owned:       false,
		Virtual:     true,
	}, true
}

func (s *PlayerService) downloadedPlaylistPage(libraryID string) library.Page {
	entries := s.downloadedEntries(libraryID)
	items := make([]library.Track, 0, len(entries))
	for _, entry := range entries {
		items = append(items, s.downloadedTrack(libraryID, entry))
	}

	return library.Page{Shelves: []library.Shelf{{
		ID:     "tracks",
		Title:  downloadedPlaylistName,
		Layout: "list",
		Kind:   "tracks",
		Items:  items,
		Total:  len(items),
	}}}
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
		Description: "Temporary playback cache on this device",
		TrackCount:  len(entries),
		Owned:       false,
		Virtual:     true,
	}
	covers := make([]string, 0, len(entries))
	for _, entry := range entries {
		covers = append(covers, entry.Meta.CoverID)
	}
	pl.CoverID, pl.CoverIDs = collectPlaylistCovers(covers)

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

func (s *PlayerService) autoPlaylists(libraryID string) []library.Playlist {
	var auto []library.Playlist
	if pl, ok := s.downloadedPlaylist(libraryID); ok {
		auto = append(auto, pl)
	}
	if pl, ok := s.cachedPlaylist(libraryID); ok {
		auto = append(auto, pl)
	}

	return auto
}

// injectCachedPlaylist prepends the Downloaded and Cached auto playlists to a
// page's playlist shelf, creating the shelf when the library has none yet.
func (s *PlayerService) injectCachedPlaylist(libraryID string, page library.Page) library.Page {
	auto := s.autoPlaylists(libraryID)
	if len(auto) == 0 {
		return page
	}
	for i := range page.Shelves {
		shelf := &page.Shelves[i]
		if shelf.Kind != "playlists" {
			continue
		}
		shelf.Playlists = append(auto, shelf.Playlists...)
		shelf.Total = len(shelf.Playlists)

		return page
	}
	page.Shelves = append([]library.Shelf{{
		ID:        "playlists",
		Title:     "Playlists",
		Layout:    "grid",
		Kind:      "playlists",
		Playlists: auto,
		Total:     len(auto),
	}}, page.Shelves...)

	return page
}

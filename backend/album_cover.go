package backend

import "github.com/dlcuy22/molow/internal/library"

// EnsureAlbumCover returns the album's art-cache cover id, downloading and recording it when
// missing. Only successes are cached, so a miss retries on the next call.
func (s *PlayerService) EnsureAlbumCover(libraryID, album, artist, thumbnailURL string) string {
	if s == nil || s.art == nil {
		return ""
	}
	key := libraryID + "\x00" + album + "\x00" + artist
	for {
		s.albumCoverMu.Lock()
		if s.albumCoverCache == nil {
			s.albumCoverCache = make(map[string]string)
		}
		if s.albumCoverInflight == nil {
			s.albumCoverInflight = make(map[string]chan struct{})
		}
		if cid, ok := s.albumCoverCache[key]; ok {
			s.albumCoverMu.Unlock()
			return cid
		}
		if done, ok := s.albumCoverInflight[key]; ok {
			s.albumCoverMu.Unlock()
			<-done
			continue
		}
		done := make(chan struct{})
		s.albumCoverInflight[key] = done
		s.albumCoverMu.Unlock()

		cid := s.ensureAlbumCoverOnce(libraryID, album, artist, thumbnailURL)

		s.albumCoverMu.Lock()
		delete(s.albumCoverInflight, key)
		if cid != "" {
			if len(s.albumCoverCache) > 1024 {
				s.albumCoverCache = make(map[string]string)
			}
			s.albumCoverCache[key] = cid
		}
		close(done)
		s.albumCoverMu.Unlock()

		return cid
	}
}

func (s *PlayerService) ensureAlbumCoverOnce(libraryID, album, artist, thumbnailURL string) string {
	var tracks []library.Track
	store, hasStore := s.libraryStore()
	if hasStore && libraryID != "" && album != "" {
		tracks, _ = store.AlbumTracks(libraryID, album, artist)
	}
	for _, t := range tracks {
		if t.CoverID != "" && s.art.Has(t.CoverID) {
			return t.CoverID
		}
	}

	thumb := thumbnailURL
	if thumb == "" && hasStore && len(tracks) > 0 {
		if states, err := store.RemoteTrackCovers(libraryID); err == nil {
			for _, t := range tracks {
				st, ok := states[t.NativeID]
				if !ok {
					continue
				}
				if st.CoverID != "" && s.art.Has(st.CoverID) {
					return st.CoverID
				}
				if st.ThumbnailURL != "" {
					thumb = st.ThumbnailURL
					break
				}
			}
		}
	}
	if thumb == "" {
		return ""
	}

	covers := s.fetchMissingCovers([]string{thumb}, s.knownCoversByURL(libraryID, []string{thumb}))
	cid := covers[0]
	if cid == "" {
		return ""
	}
	if hasStore {
		for _, t := range tracks {
			if t.Ref != "" {
				_ = store.SetTrackCover(t.Ref, cid)
			}
			if isYTMRef(t.Ref) && s.ytm != nil {
				s.ytm.put(ytmTrack{ID: ytmID(t.Ref), CoverID: cid, ThumbnailURL: thumb})
			}
		}
	}

	return cid
}

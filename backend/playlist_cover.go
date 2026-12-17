package backend

// EnsurePlaylistCover returns the playlist's art-cache cover id, downloading and recording a
// track thumbnail when missing. Only successes are cached, so a miss retries on the next call.
func (s *PlayerService) EnsurePlaylistCover(libraryID, playlistID string) string {
	if s == nil || s.art == nil {
		return ""
	}
	key := libraryID + "\x00" + playlistID
	for {
		s.playlistCoverMu.Lock()
		if s.playlistCoverCache == nil {
			s.playlistCoverCache = make(map[string]string)
		}
		if s.playlistCoverInflight == nil {
			s.playlistCoverInflight = make(map[string]chan struct{})
		}
		if cid, ok := s.playlistCoverCache[key]; ok {
			s.playlistCoverMu.Unlock()
			return cid
		}
		if done, ok := s.playlistCoverInflight[key]; ok {
			s.playlistCoverMu.Unlock()
			<-done
			continue
		}
		done := make(chan struct{})
		s.playlistCoverInflight[key] = done
		s.playlistCoverMu.Unlock()

		cid := s.ensurePlaylistCoverOnce(libraryID, playlistID)

		s.playlistCoverMu.Lock()
		delete(s.playlistCoverInflight, key)
		if cid != "" {
			if len(s.playlistCoverCache) > 1024 {
				s.playlistCoverCache = make(map[string]string)
			}
			s.playlistCoverCache[key] = cid
		}
		close(done)
		s.playlistCoverMu.Unlock()

		return cid
	}
}

func (s *PlayerService) ensurePlaylistCoverOnce(libraryID, playlistID string) string {
	store, hasStore := s.libraryStore()
	if !hasStore || playlistID == "" {
		return ""
	}
	if pl, ok, err := store.PlaylistByID(libraryID, playlistID); err == nil && ok {
		if pl.CoverID != "" && s.art.Has(pl.CoverID) {
			return pl.CoverID
		}
		if pl.CustomCover {
			return ""
		}
	}
	if covers, err := store.PlaylistCoverIDs(playlistID, 1); err == nil && len(covers) > 0 && s.art.Has(covers[0]) {
		return covers[0]
	}

	tracks, err := store.PlaylistTracks(playlistID, 64, 0)
	if err != nil || len(tracks) == 0 {
		return ""
	}
	states, err := store.RemoteTrackCovers(libraryID)
	if err != nil {
		return ""
	}
	thumb := ""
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
	if thumb == "" {
		return ""
	}

	covers := s.fetchMissingCovers([]string{thumb}, s.knownCoversByURL(libraryID, []string{thumb}))
	cid := covers[0]
	if cid == "" {
		return ""
	}
	_ = store.SetPlaylistCover(playlistID, cid, false)
	if s.ytm != nil {
		for _, t := range tracks {
			if isYTMRef(t.Ref) {
				s.ytm.put(ytmTrack{ID: ytmID(t.Ref), CoverID: cid, ThumbnailURL: thumb})
			}
		}
	}

	return cid
}

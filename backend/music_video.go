package backend

import (
	"context"
	"strings"
	"unicode"

	ytm "github.com/dlcuy22/ytm-go"
)

// musicVideoSearchParams is the InnerTube search filter for the videos tab.
const musicVideoSearchParams = "EgWKAQIQAWoKEAkQChAFEAMQBA=="

// musicVideoCandidate is one video from a videos-filtered search, kept in
// search order so the first loose match wins.
type musicVideoCandidate struct {
	id             string
	title          string
	artists        []string
	musicVideoType string
	song           *ytm.Song
}

func (s *PlayerService) searchMusicVideoEnabled() bool {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.Playback.SearchMusicVideo
}

func (s *PlayerService) cachedMusicVideoID(path string) string {
	if !isYTMRef(path) {
		return ""
	}
	s.musicVideoMu.Lock()
	defer s.musicVideoMu.Unlock()

	return s.musicVideoByRef[canonicalYTMIndexKey(path)]
}

// syncMusicVideo resolves a music video for the playing song in the
// background, the same way syncVideoKind resolves its media kind. The result
// lands in the cache and the next snapshot carries it to the player.
func (s *PlayerService) syncMusicVideo(snap Snapshot) {
	if s.ytmProv == nil || !isYTMRef(snap.Path) || s.trackHasVideo(snap.Path) {
		return
	}
	if !s.searchMusicVideoEnabled() {
		return
	}
	key := canonicalYTMIndexKey(snap.Path)

	s.musicVideoMu.Lock()
	if s.musicVideoInflight == nil {
		s.musicVideoInflight = make(map[string]struct{})
	}
	if s.musicVideoChecked == nil {
		s.musicVideoChecked = make(map[string]struct{})
	}
	if _, ok := s.musicVideoInflight[key]; ok {
		s.musicVideoMu.Unlock()
		return
	}
	if _, ok := s.musicVideoChecked[key]; ok {
		s.musicVideoMu.Unlock()
		return
	}
	s.musicVideoInflight[key] = struct{}{}
	s.musicVideoMu.Unlock()

	ref := snap.Path
	title := snap.Title
	artist := snap.Artist
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		id := s.resolveMusicVideo(ctx, title, artist)

		s.musicVideoMu.Lock()
		delete(s.musicVideoInflight, key)
		if ctx.Err() == nil {
			if len(s.musicVideoChecked) > 1024 {
				s.musicVideoChecked = make(map[string]struct{})
				s.musicVideoByRef = make(map[string]string)
			}
			s.musicVideoChecked[key] = struct{}{}
			if id != "" {
				if s.musicVideoByRef == nil {
					s.musicVideoByRef = make(map[string]string)
				}
				s.musicVideoByRef[key] = id
			}
		}
		s.musicVideoMu.Unlock()

		if id != "" && s.player != nil && s.player.Snapshot().Path == ref {
			s.emitState(s.Snapshot())
		}
	}()
}

// resolveMusicVideo searches videos for "<title> <artist>" and returns the ID
// of the best loose match, preferring an official music video. It returns ""
// when nothing matches.
func (s *PlayerService) resolveMusicVideo(ctx context.Context, title, artist string) string {
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	if title == "" || artist == "" || s.ytmProv == nil {
		return ""
	}

	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()

	res, err := s.ytmProv.searchCalls(anon).search(ctx, title+" "+artist, musicVideoSearchParams, false)
	if err != nil || res == nil {
		return ""
	}

	indexSong := func(song *ytm.Song, mediaKind string) {
		if s.ytm == nil {
			return
		}
		s.ytm.put(ytmTrack{
			ID:           ytm.CleanSongID(song.ID),
			Title:        song.Name,
			Artist:       ytmArtists(song.Artists),
			Album:        ytmAlbum(song.Album),
			DurationMs:   song.DurationMs,
			ThumbnailURL: ytmThumb(song.Thumbnail),
			ArtistID:     ytmFirstArtistID(song.Artists),
			MediaKind:    mediaKind,
		})
	}

	var candidates []musicVideoCandidate
	seen := make(map[string]struct{})
	for _, cat := range res.Categories {
		for _, item := range cat.Layout.Items {
			song, ok := item.(*ytm.Song)
			if !ok || song == nil || song.ID == "" {
				continue
			}
			id := ytm.CleanSongID(song.ID)
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}

			thumb := ytmThumb(song.Thumbnail)
			kind := ytmSongMediaKind(song.Type)
			if song.Type == "" && isYTMVideoThumb(thumb) {
				kind = ytmMediaVideo
			}
			indexSong(song, kind)

			isVideo := kind == ytmMediaVideo || (song.MusicVideoType != "" && song.MusicVideoType != "MUSIC_VIDEO_TYPE_ATV")
			if !isVideo {
				continue
			}
			names := make([]string, 0, len(song.Artists))
			for _, a := range song.Artists {
				names = append(names, a.Name)
			}
			candidates = append(candidates, musicVideoCandidate{
				id:             id,
				title:          song.Name,
				artists:        names,
				musicVideoType: song.MusicVideoType,
				song:           song,
			})
		}
	}

	found := findMusicVideoCandidate(candidates, title, artist)
	if found == nil {
		return ""
	}
	// Index the winner as a video so the /video/ proxy accepts it without a
	// second media-kind round trip.
	indexSong(found.song, ytmMediaVideo)

	return found.id
}

// findMusicVideoCandidate returns the first official music video matching the
// title and any credited artist, or the first matching video of any type.
func findMusicVideoCandidate(candidates []musicVideoCandidate, title, artist string) *musicVideoCandidate {
	wantTitle := foldMatch(title)
	wantArtists := splitArtists(artist)
	if wantTitle == "" || len(wantArtists) == 0 {
		return nil
	}
	matches := func(c *musicVideoCandidate) bool {
		ct := foldMatch(c.title)
		if ct == "" || !(strings.Contains(ct, wantTitle) || strings.Contains(wantTitle, ct)) {
			return false
		}
		var candArtists []string
		for _, name := range c.artists {
			candArtists = append(candArtists, splitArtists(name)...)
		}
		for _, wa := range wantArtists {
			for _, ca := range candArtists {
				if strings.Contains(ca, wa) || strings.Contains(wa, ca) {
					return true
				}
			}
		}
		return false
	}

	for i := range candidates {
		if candidates[i].musicVideoType == "MUSIC_VIDEO_TYPE_OMV" && matches(&candidates[i]) {
			return &candidates[i]
		}
	}
	for i := range candidates {
		if matches(&candidates[i]) {
			return &candidates[i]
		}
	}
	return nil
}

// foldMatch lowercases raw, drops bracketed tags like "(Official Music
// Video)", and folds every non-alphanumeric run to one space.
func foldMatch(raw string) string {
	runes := []rune(strings.ToLower(raw))
	for {
		progress := false
		for _, pair := range [][2]rune{{'(', ')'}, {'[', ']'}} {
			for {
				a := indexRuneFrom(runes, pair[0], 0)
				if a < 0 {
					break
				}
				b := indexRuneFrom(runes, pair[1], a)
				if b < 0 {
					break
				}
				next := make([]rune, 0, len(runes)-(b-a))
				next = append(next, runes[:a]...)
				next = append(next, ' ')
				next = append(next, runes[b+1:]...)
				runes = next
				progress = true
			}
		}
		if !progress {
			break
		}
	}

	var b strings.Builder
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func indexRuneFrom(runes []rune, target rune, from int) int {
	for i := from; i < len(runes); i++ {
		if runes[i] == target {
			return i
		}
	}
	return -1
}

// splitArtists folds raw and splits combined credits on feat, &, x and commas.
func splitArtists(raw string) []string {
	lower := strings.ToLower(raw)
	for _, sep := range []string{" feat. ", " feat ", " ft. ", " ft ", " featuring ", " & ", " x ", "×"} {
		lower = strings.ReplaceAll(lower, sep, ",")
	}
	var out []string
	for _, part := range strings.Split(lower, ",") {
		if folded := foldMatch(part); folded != "" {
			out = append(out, folded)
		}
	}
	return out
}

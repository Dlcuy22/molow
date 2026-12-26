package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	ytm "github.com/dlcuy22/ytm-go"
)

// musicVideoSearchParams is the InnerTube search filter for the YTM videos tab,
// and youtubeWebVideosParams is the InnerTube search filter for regular YouTube
// videos.
const (
	musicVideoSearchParams = "EgWKAQIQAWoKEAkQChAFEAMQBA=="
	youtubeWebVideosParams = "EgIQAQ=="
	youtubeWebUserAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

var youtubeWebBaseURL = "https://www.youtube.com"

// musicVideoQuery holds the playing song metadata used to match and score
// candidate music videos.
type musicVideoQuery struct {
	videoID    string
	title      string
	artist     string
	artistID   string
	durationMs int64
}

// musicVideoCandidate is one video from a videos-filtered search.
type musicVideoCandidate struct {
	id             string
	title          string
	artists        []string
	artistIDs      []string
	musicVideoType string
	verifiedArtist bool
	durationMs     int64
	thumbURL       string
	order          int
	song           *ytm.Song
}

// musicVideoResolution records the outcome of one MV lookup for caching and
// debug logging.
type musicVideoResolution struct {
	query      string
	videoID    string
	title      string
	artist     string
	mvType     string
	score      int
	confidence string
}

func musicVideoConfidence(score int) string {
	switch {
	case score >= 160:
		return "high"
	case score >= 90:
		return "medium"
	default:
		return "low"
	}
}

// nonMVTitlePhrases marks fan uploads and alternate editions that should be
// skipped unless the playing song's own title asks for them.
var nonMVTitlePhrases = []string{
	"lyrics",
	"lyric",
	"lirik",
	"terjemahan",
	"sub indo",
	"sub español",
	"sub espanol",
	"subthai",
	"和訳",
	"karaoke",
	"instrumental",
	"sped up",
	"slowed",
	"reverb",
	"nightcore",
	"8d audio",
	"reaction",
	"1 hour",
	"1hour",
	"loop",
	"official audio",
	"audio only",
	"cover",
	"remix",
	"parody",
	"mashup",
	"tutorial",
	"piano",
	"guitar",
	"violin",
	"cello",
	"ukulele",
	"drum",
	"drums",
	"tabs",
	"sheet music",
	"synthesia",
	"beat saber",
	"clone hero",
}

var liveVariantWords = []string{
	"live",
	"concert",
	"performance",
	"acoustic",
	"session",
	"tiny desk",
	"first take",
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
		s.musicVideoMu.Lock()
		s.musicVideoLastLogged = ""
		s.musicVideoMu.Unlock()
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
		shouldLog := s.musicVideoLastLogged != key
		meta := s.musicVideoMeta[key]
		if shouldLog {
			s.musicVideoLastLogged = key
		}
		s.musicVideoMu.Unlock()
		if shouldLog {
			s.logger().Debug(
				"musicvideo: resolved",
				"query", meta.query,
				"trackID", ytmID(snap.Path),
				"videoID", meta.videoID,
				"title", meta.title,
				"score", meta.score,
				"confidence", meta.confidence,
				"cached", true,
			)
		}
		return
	}
	s.musicVideoInflight[key] = struct{}{}
	s.musicVideoLastLogged = key
	s.musicVideoMu.Unlock()

	ref := snap.Path
	artistID := ""
	if s.ytm != nil {
		if t, ok := s.ytm.lookup(ref); ok {
			artistID = t.ArtistID
		}
	}
	if artistID == "" {
		if cat, ok := s.catalogYTMTrack(ref); ok {
			artistID = cat.ArtistID
		}
	}
	q := musicVideoQuery{
		videoID:    ytmID(ref),
		title:      snap.Title,
		artist:     snap.Artist,
		artistID:   artistID,
		durationMs: snap.Duration,
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		res := s.resolveMusicVideoDetailed(ctx, q)

		s.musicVideoMu.Lock()
		delete(s.musicVideoInflight, key)
		if ctx.Err() == nil {
			if len(s.musicVideoChecked) > 1024 {
				s.musicVideoChecked = make(map[string]struct{})
				s.musicVideoByRef = make(map[string]string)
				s.musicVideoMeta = make(map[string]musicVideoResolution)
			}
			s.musicVideoChecked[key] = struct{}{}
			if s.musicVideoMeta == nil {
				s.musicVideoMeta = make(map[string]musicVideoResolution)
			}
			s.musicVideoMeta[key] = res
			if res.videoID != "" {
				if s.musicVideoByRef == nil {
					s.musicVideoByRef = make(map[string]string)
				}
				s.musicVideoByRef[key] = res.videoID
			}
		}
		s.musicVideoMu.Unlock()

		if res.videoID != "" && s.player != nil && s.player.Snapshot().Path == ref {
			s.emitState(s.Snapshot())
		}
	}()
}

// resolveMusicVideo searches videos for "<title> <artist>" and returns the ID
// of the highest-scoring music video match.
func (s *PlayerService) resolveMusicVideo(ctx context.Context, title, artist string) string {
	return s.resolveMusicVideoForQuery(ctx, musicVideoQuery{title: title, artist: artist})
}

func (s *PlayerService) resolveMusicVideoForQuery(ctx context.Context, q musicVideoQuery) string {
	return s.resolveMusicVideoDetailed(ctx, q).videoID
}

func (s *PlayerService) resolveMusicVideoDetailed(ctx context.Context, q musicVideoQuery) musicVideoResolution {
	q.title = strings.TrimSpace(q.title)
	q.artist = strings.TrimSpace(q.artist)
	q.videoID = ytm.CleanSongID(strings.TrimSpace(q.videoID))
	q.artistID = strings.TrimSpace(q.artistID)
	if q.title == "" || q.artist == "" || s.ytmProv == nil {
		return musicVideoResolution{}
	}

	searchQuery := q.title + " " + q.artist
	s.ytmProv.apiMu.RLock()
	customSearch := s.ytmProv.search
	httpClient := s.ytmProv.http
	s.ytmProv.apiMu.RUnlock()

	var (
		candidates []musicVideoCandidate
		err        error
	)
	if customSearch == nil && httpClient != nil {
		candidates, err = s.searchWebMusicVideos(ctx, httpClient, searchQuery, q.videoID)
	} else {
		candidates, err = s.searchYTMMusicVideos(ctx, searchQuery, q.videoID)
	}
	if err != nil {
		s.logger().Debug(
			"musicvideo: search failed",
			"query", searchQuery,
			"trackID", q.videoID,
			"cached", false,
			"error", err,
		)
		return musicVideoResolution{query: searchQuery}
	}

	found, score := findMusicVideoCandidateScored(candidates, q)
	if found == nil {
		s.logger().Debug(
			"musicvideo: no match",
			"query", searchQuery,
			"trackID", q.videoID,
			"candidates", len(candidates),
			"cached", false,
		)
		return musicVideoResolution{query: searchQuery}
	}
	// Index the winner as a video so the /video/ proxy accepts it without a
	// second media-kind round trip.
	if s.ytm != nil {
		if found.song != nil {
			s.ytm.put(ytmTrack{
				ID:           found.id,
				Title:        found.song.Name,
				Artist:       ytmArtists(found.song.Artists),
				Album:        ytmAlbum(found.song.Album),
				DurationMs:   found.song.DurationMs,
				ThumbnailURL: ytmThumb(found.song.Thumbnail),
				ArtistID:     ytmFirstArtistID(found.song.Artists),
				MediaKind:    ytmMediaVideo,
			})
		} else {
			s.ytm.put(ytmTrack{
				ID:           found.id,
				Title:        found.title,
				Artist:       strings.Join(found.artists, ", "),
				DurationMs:   found.durationMs,
				ThumbnailURL: found.thumbURL,
				ArtistID:     firstNonEmpty(found.artistIDs...),
				MediaKind:    ytmMediaVideo,
			})
		}
	}

	out := musicVideoResolution{
		query:      searchQuery,
		videoID:    found.id,
		title:      found.title,
		artist:     strings.Join(found.artists, ", "),
		mvType:     found.musicVideoType,
		score:      score,
		confidence: musicVideoConfidence(score),
	}
	s.logger().Debug(
		"musicvideo: resolved",
		"query", out.query,
		"trackID", q.videoID,
		"videoID", out.videoID,
		"title", out.title,
		"artist", out.artist,
		"type", out.mvType,
		"score", out.score,
		"confidence", out.confidence,
		"candidates", len(candidates),
		"cached", false,
	)

	return out
}

func (s *PlayerService) searchYTMMusicVideos(ctx context.Context, searchQuery, playingVideoID string) ([]musicVideoCandidate, error) {
	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()

	res, err := s.ytmProv.searchCalls(anon).search(ctx, searchQuery, musicVideoSearchParams, false)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, nil
	}

	var candidates []musicVideoCandidate
	seen := make(map[string]struct{})
	order := 0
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

			if playingVideoID != "" && id == playingVideoID {
				continue
			}
			if song.MusicVideoType == "MUSIC_VIDEO_TYPE_ATV" {
				continue
			}

			thumb := ytmThumb(song.Thumbnail)
			kind := ytmSongMediaKind(song.Type)
			if song.Type == "" && isYTMVideoThumb(thumb) {
				kind = ytmMediaVideo
			}
			if s.ytm != nil {
				s.ytm.put(ytmTrack{
					ID:           id,
					Title:        song.Name,
					Artist:       ytmArtists(song.Artists),
					Album:        ytmAlbum(song.Album),
					DurationMs:   song.DurationMs,
					ThumbnailURL: thumb,
					ArtistID:     ytmFirstArtistID(song.Artists),
					MediaKind:    kind,
				})
			}

			isVideo := kind == ytmMediaVideo || song.MusicVideoType != ""
			if !isVideo {
				continue
			}
			names := make([]string, 0, len(song.Artists))
			artistIDs := make([]string, 0, len(song.Artists))
			for _, a := range song.Artists {
				if a.Name != "" {
					names = append(names, a.Name)
				}
				if a.ID != "" {
					artistIDs = append(artistIDs, a.ID)
				}
			}
			candidates = append(candidates, musicVideoCandidate{
				id:             id,
				title:          song.Name,
				artists:        names,
				artistIDs:      artistIDs,
				musicVideoType: song.MusicVideoType,
				durationMs:     song.DurationMs,
				thumbURL:       thumb,
				order:          order,
				song:           song,
			})
			order++
		}
	}

	return candidates, nil
}

// searchWebMusicVideos queries regular YouTube (WEB client) so candidates
// carry unmasked upload titles (preserving "(Lyrics)", "(Official Music
// Video)", etc.) and actual uploader channel names.
func (s *PlayerService) searchWebMusicVideos(
	ctx context.Context,
	httpClient *http.Client,
	searchQuery string,
	playingVideoID string,
) ([]musicVideoCandidate, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": "2.20240101.00.00",
				"hl":            "en",
			},
		},
		"query":  searchQuery,
		"params": youtubeWebVideosParams,
	})
	if err != nil {
		return nil, err
	}

	url := youtubeWebBaseURL + "/youtubei/v1/search?prettyPrint=false"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", youtubeWebUserAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("yt web search returned %s", resp.Status)
	}

	var parsed struct {
		Contents struct {
			TwoColumnSearchResultsRenderer struct {
				PrimaryContents struct {
					SectionListRenderer struct {
						Contents []struct {
							ItemSectionRenderer struct {
								Contents []struct {
									VideoRenderer *ytWebVideoRenderer `json:"videoRenderer"`
								} `json:"contents"`
							} `json:"itemSectionRenderer"`
						} `json:"contents"`
					} `json:"sectionListRenderer"`
				} `json:"primaryContents"`
			} `json:"twoColumnSearchResultsRenderer"`
		} `json:"contents"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&parsed); err != nil {
		return nil, err
	}

	var candidates []musicVideoCandidate
	seen := make(map[string]struct{})
	order := 0
	for _, sec := range parsed.Contents.TwoColumnSearchResultsRenderer.PrimaryContents.SectionListRenderer.Contents {
		for _, item := range sec.ItemSectionRenderer.Contents {
			vr := item.VideoRenderer
			if vr == nil || vr.VideoID == "" {
				continue
			}
			id := ytm.CleanSongID(vr.VideoID)
			if id == "" || (playingVideoID != "" && id == playingVideoID) {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}

			channelName := joinWebRuns(vr.OwnerText.Runs)
			if strings.HasSuffix(strings.ToLower(strings.TrimSpace(channelName)), " - topic") {
				continue
			}
			title := joinWebRuns(vr.Title.Runs)
			var artistIDs []string
			if len(vr.OwnerText.Runs) > 0 && vr.OwnerText.Runs[0].NavigationEndpoint.BrowseEndpoint.BrowseID != "" {
				artistIDs = []string{vr.OwnerText.Runs[0].NavigationEndpoint.BrowseEndpoint.BrowseID}
			}
			thumb := ""
			if len(vr.Thumbnail.Thumbnails) > 0 {
				thumb = vr.Thumbnail.Thumbnails[len(vr.Thumbnail.Thumbnails)-1].URL
			}
			durationMs := parseWebDurationMs(vr.LengthText.SimpleText)

			var artists []string
			if channelName != "" {
				artists = []string{channelName}
			}
			verifiedArtist := false
			for _, b := range vr.OwnerBadges {
				if b.MetadataBadgeRenderer.Style == "BADGE_STYLE_TYPE_VERIFIED_ARTIST" {
					verifiedArtist = true
					break
				}
			}
			candidates = append(candidates, musicVideoCandidate{
				id:             id,
				title:          title,
				artists:        artists,
				artistIDs:      artistIDs,
				musicVideoType: "WEB_VIDEO",
				verifiedArtist: verifiedArtist,
				durationMs:     durationMs,
				thumbURL:       thumb,
				order:          order,
			})
			order++
		}
	}

	return candidates, nil
}

type ytWebTextRun struct {
	Text               string `json:"text"`
	NavigationEndpoint struct {
		BrowseEndpoint struct {
			BrowseID string `json:"browseId"`
		} `json:"browseEndpoint"`
	} `json:"navigationEndpoint"`
}

type ytWebVideoRenderer struct {
	VideoID   string `json:"videoId"`
	Thumbnail struct {
		Thumbnails []ytm.Thumbnail `json:"thumbnails"`
	} `json:"thumbnail"`
	Title struct {
		Runs []ytWebTextRun `json:"runs"`
	} `json:"title"`
	OwnerText struct {
		Runs []ytWebTextRun `json:"runs"`
	} `json:"ownerText"`
	OwnerBadges []struct {
		MetadataBadgeRenderer struct {
			Style string `json:"style"`
		} `json:"metadataBadgeRenderer"`
	} `json:"ownerBadges"`
	LengthText struct {
		SimpleText string `json:"simpleText"`
	} `json:"lengthText"`
}

func joinWebRuns(runs []ytWebTextRun) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return strings.TrimSpace(b.String())
}

func parseWebDurationMs(s string) int64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var totalSec int64
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		totalSec = totalSec*60 + n
	}
	return totalSec * 1000
}

// findMusicVideoCandidate picks the best music video match for title and artist.
func findMusicVideoCandidate(candidates []musicVideoCandidate, title, artist string) *musicVideoCandidate {
	return findMusicVideoCandidateForQuery(candidates, musicVideoQuery{title: title, artist: artist})
}

func findMusicVideoCandidateForQuery(candidates []musicVideoCandidate, q musicVideoQuery) *musicVideoCandidate {
	found, _ := findMusicVideoCandidateScored(candidates, q)
	return found
}

func findMusicVideoCandidateScored(candidates []musicVideoCandidate, q musicVideoQuery) (*musicVideoCandidate, int) {
	variants := titleVariants(q.title)
	wantArtists := splitArtists(q.artist)
	if len(variants) == 0 || len(wantArtists) == 0 {
		return nil, 0
	}
	rawWantTitle := normalizePhrase(q.title)
	wantArtistNonLatin := hasNonLatinRune(q.artist)

	var (
		best      *musicVideoCandidate
		bestScore int
	)
	for i := range candidates {
		c := &candidates[i]
		if q.videoID != "" && c.id == q.videoID {
			continue
		}
		if c.musicVideoType == "MUSIC_VIDEO_TYPE_ATV" {
			continue
		}
		ct := foldMatch(c.title)
		if ct == "" || !matchesAnyTitleVariant(ct, variants) {
			continue
		}

		artistIDMatch := false
		if q.artistID != "" {
			for _, aid := range c.artistIDs {
				if aid == q.artistID {
					artistIDMatch = true
					break
				}
			}
		}

		artistNameMatch := false
		var candArtists []string
		for _, name := range c.artists {
			candArtists = append(candArtists, splitArtists(name)...)
		}
		for _, wa := range wantArtists {
			for _, ca := range candArtists {
				if strings.Contains(ca, wa) || strings.Contains(wa, ca) {
					artistNameMatch = true
					break
				}
			}
			if artistNameMatch {
				break
			}
		}

		rawCandTitle := normalizePhrase(c.title)
		rawCandArtists := normalizePhrase(strings.Join(c.artists, " "))
		chanNonLatin := hasNonLatinRune(strings.Join(c.artists, " "))

		// Only fall back to title-based or script-based matching on a
		// VERIFIED_ARTIST channel when the channel uses a different script
		// than the track artist (e.g. "ツユ" vs "TUYU"). A same-script
		// channel with a different name (e.g. "oldfrenchguy") is a separate
		// verified artist, not the track's artist.
		artistInTitle := false
		if !artistIDMatch && !artistNameMatch && c.verifiedArtist && chanNonLatin != wantArtistNonLatin {
			for _, wa := range wantArtists {
				if matchesVariantTerm(rawCandTitle, wa) {
					artistInTitle = true
					break
				}
			}
		}

		// Cross-script Official Artist Channels (e.g. track artist "TUYU" vs
		// official YouTube channel "ツユ") do not share ASCII tokens with the
		// track's romanized artist name. Accept them only when the channel
		// carries YouTube's Official Artist badge, scripts differ, duration is
		// plausible, and the video is not a live/cover/lyric variant.
		crossScriptOAC := false
		if !artistIDMatch && !artistNameMatch && !artistInTitle && c.verifiedArtist {
			if chanNonLatin != wantArtistNonLatin && isPlausibleMVDuration(c.durationMs, q.durationMs) {
				if !hasLiveIndicator(rawCandTitle, rawCandArtists, rawWantTitle) &&
					(hasOfficialMVTag(rawCandTitle) || hasVisualizerTag(rawCandTitle) || c.order < 3) {
					crossScriptOAC = true
				}
			}
		}

		if !artistIDMatch && !artistNameMatch && !artistInTitle && !crossScriptOAC {
			continue
		}

		officialArtistChannel := c.verifiedArtist && (artistIDMatch || artistNameMatch || artistInTitle)
		allowOfficialLyric := officialArtistChannel && hasOfficialLyricTag(rawCandTitle)
		if hasDisallowedNonMVVariant(rawCandTitle, rawWantTitle, allowOfficialLyric) {
			continue
		}

		score := scoreMusicVideoCandidate(
			c,
			rawCandTitle,
			rawCandArtists,
			rawWantTitle,
			artistIDMatch,
			artistNameMatch,
			artistInTitle,
			allowOfficialLyric,
			q.durationMs,
		)
		if score < 0 {
			continue
		}
		if best == nil || score > bestScore {
			best = c
			bestScore = score
		}
	}

	return best, bestScore
}

func scoreMusicVideoCandidate(
	c *musicVideoCandidate,
	rawCandTitle, rawCandArtists, rawWantTitle string,
	artistIDMatch, artistNameMatch, artistInTitle, allowOfficialLyric bool,
	wantDurationMs int64,
) int {
	score := 0

	if artistIDMatch {
		score += 120
	}
	if c.verifiedArtist {
		score += 100
	}
	if !artistIDMatch {
		if artistNameMatch {
			score += 60
		} else if artistInTitle {
			score += 40
		}
	}
	if c.musicVideoType == "MUSIC_VIDEO_TYPE_OMV" {
		score += 100
	}

	if hasOfficialMVTag(rawCandTitle) {
		score += 45
	} else if hasVisualizerTag(rawCandTitle) {
		score += 35
	} else if allowOfficialLyric {
		score += 15
	}

	if hasLiveIndicator(rawCandTitle, rawCandArtists, rawWantTitle) {
		score -= 40
	}

	if wantDurationMs > 0 && c.durationMs > 0 {
		diff := c.durationMs - wantDurationMs
		switch {
		case diff >= -15_000 && diff <= 15_000:
			score += 25
		case diff > 15_000 && diff <= 90_000:
			// Official music videos frequently include intro or outro scenes.
			score += 15
		case c.durationMs < wantDurationMs/2 || diff > 240_000:
			score -= 80
		}
	}

	if c.order < 15 {
		score += 15 - c.order
	}

	return score
}

func hasDisallowedNonMVVariant(candTitle, wantTitle string, allowOfficialLyric bool) bool {
	for _, phrase := range nonMVTitlePhrases {
		if allowOfficialLyric && (phrase == "lyric" || phrase == "lyrics") {
			continue
		}
		if containsWordOrPhrase(candTitle, phrase) && !containsWordOrPhrase(wantTitle, phrase) {
			return true
		}
	}
	return false
}

func hasLiveIndicator(candTitle, candArtists, wantTitle string) bool {
	for _, w := range liveVariantWords {
		if containsWordOrPhrase(wantTitle, w) {
			continue
		}
		if containsWordOrPhrase(candTitle, w) || containsWordOrPhrase(candArtists, w) {
			return true
		}
	}
	return false
}

func hasOfficialMVTag(normTitle string) bool {
	for _, tag := range []string{"official music video", "official video", "official mv", "music video", "m v", "mv"} {
		if containsWordOrPhrase(normTitle, tag) {
			return true
		}
	}
	return false
}

func hasVisualizerTag(normTitle string) bool {
	for _, tag := range []string{"official visualizer", "visualizer", "official visualiser", "visualiser"} {
		if containsWordOrPhrase(normTitle, tag) {
			return true
		}
	}
	return false
}

func hasOfficialLyricTag(normTitle string) bool {
	for _, tag := range []string{"official lyric video", "official lyrics video", "official lyric", "official lyrics"} {
		if containsWordOrPhrase(normTitle, tag) {
			return true
		}
	}
	return false
}

// titleVariants expands bilingual or dual-title tracks (e.g.
// "くらべられっ子 - Compared Child") into folded full + per-side variants so an
// official MV titled in only one language still matches.
func titleVariants(raw string) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(s string, minRunes int) {
		f := foldMatch(s)
		if f == "" || len([]rune(f)) < minRunes {
			return
		}
		if _, dup := seen[f]; dup {
			return
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}

	add(raw, 1)
	for _, sep := range []string{" - ", " \u2013 ", " \u2014 ", " / ", " | "} {
		if !strings.Contains(raw, sep) {
			continue
		}
		for _, part := range strings.Split(raw, sep) {
			minRunes := 3
			if hasNonLatinRune(part) {
				minRunes = 2
			}
			add(part, minRunes)
		}
	}
	return out
}

func matchesAnyTitleVariant(candFolded string, variants []string) bool {
	for _, v := range variants {
		if matchesVariantTerm(candFolded, v) || matchesVariantTerm(v, candFolded) {
			return true
		}
	}
	return false
}

func matchesVariantTerm(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	if hasNonLatinRune(needle) {
		return strings.Contains(haystack, needle)
	}
	return containsWordOrPhrase(haystack, needle)
}

func hasNonLatinRune(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

func isPlausibleMVDuration(candMs, wantMs int64) bool {
	if candMs <= 0 || wantMs <= 0 {
		return true
	}
	diff := candMs - wantMs
	return diff >= -20_000 && diff <= 90_000
}

func containsWordOrPhrase(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	return strings.Contains(" "+haystack+" ", " "+needle+" ")
}

// normalizePhrase lowercases raw and collapses punctuation into spaces while
// keeping bracketed tags intact so official/lyric keywords remain visible.
func normalizePhrase(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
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

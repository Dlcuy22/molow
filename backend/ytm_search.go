package backend

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	ytm "github.com/dlcuy22/ytm-go"
	"github.com/dlcuy22/molow/internal/library"
)

// InnerTube WEB_REMIX search filter params for each category tab.
const (
	ytmFilterSongs              = "EgWKAQIIAWoKEAkQBRAKEAMQBA=="
	ytmFilterVideos             = "EgWKAQIQAWoKEAkQChAFEAMQBA=="
	ytmFilterAlbums             = "EgWKAQIYAWoKEAkQChAFEAMQBA=="
	ytmFilterArtists            = "EgWKAQIgAWoKEAkQChAFEAMQBA=="
	ytmFilterFeaturedPlaylists  = "EgeKAQQoADgBagwQDhAKEAMQBRAJEAQ="
	ytmFilterCommunityPlaylists = "EgeKAQQoAEABagoQAxAEEAoQCRAF"
)

// YTMSearchItem is one entry rendered on the dedicated Search page.
type YTMSearchItem struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Ref        string `json:"ref,omitempty"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle,omitempty"`
	Artist     string              `json:"artist,omitempty"`
	ArtistID   string              `json:"artistId,omitempty"`
	Artists    []library.ArtistRef `json:"artists,omitempty"`
	Album      string              `json:"album,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Year       int    `json:"year,omitempty"`
	TrackCount int    `json:"trackCount,omitempty"`
	Explicit   bool   `json:"explicit,omitempty"`
	ImageURL   string `json:"imageUrl,omitempty"`
	Playable   bool   `json:"playable"`
}

// YTMSearchSection groups items of one kind on the Search page "All" tab.
type YTMSearchSection struct {
	Kind  string          `json:"kind"`
	Title string          `json:"title"`
	Items []YTMSearchItem `json:"items"`
}

// YTMSearchPageResult is the payload returned by SearchYTMPage.
type YTMSearchPageResult struct {
	TopResult           *YTMSearchItem     `json:"topResult,omitempty"`
	Sections            []YTMSearchSection `json:"sections"`
	Items               []YTMSearchItem    `json:"items"`
	Continuation        string             `json:"continuation,omitempty"`
	SuggestedCorrection string             `json:"suggestedCorrection,omitempty"`
	DirectURL           bool               `json:"directUrl,omitempty"`
}

// YTMSearchPageMoreResult is one continuation page for a filtered search tab.
type YTMSearchPageMoreResult struct {
	Items        []YTMSearchItem `json:"items"`
	Continuation string          `json:"continuation,omitempty"`
}

// parsedYouTubeTarget identifies a direct YouTube or YouTube Music link pasted
// into the search box. A watch URL with both v= and list= carries both IDs so
// the page can surface the song and the playlist together.
type parsedYouTubeTarget struct {
	VideoID    string
	PlaylistID string
	AlbumID    string
	ArtistID   string
}

func (p parsedYouTubeTarget) valid() bool {
	return p.VideoID != "" || p.PlaylistID != "" || p.AlbumID != "" || p.ArtistID != ""
}

func isValidYouTubeVideoID(id string) bool {
	if len(id) != 11 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isValidYouTubeIDToken(id string) bool {
	if len(id) < 2 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// parseYouTubeURL detects a pasted YouTube/YouTube Music URL or bare prefixed
// playlist/album ID so SearchYTMPage resolves it directly instead of searching.
func parseYouTubeURL(raw string) parsedYouTubeTarget {
	q := strings.TrimSpace(raw)
	if q == "" || strings.ContainsAny(q, " \t\r\n") {
		return parsedYouTubeTarget{}
	}

	// Bare prefixed playlist or album IDs (no scheme needed).
	if strings.HasPrefix(q, "MPREb_") && isValidYouTubeIDToken(q) {
		return parsedYouTubeTarget{AlbumID: q}
	}
	if (strings.HasPrefix(q, "PL") || strings.HasPrefix(q, "VL") || strings.HasPrefix(q, "OLAK5uy_")) && len(q) >= 12 && isValidYouTubeIDToken(q) {
		return parsedYouTubeTarget{PlaylistID: strings.TrimPrefix(q, "VL")}
	}

	lower := strings.ToLower(q)
	if !strings.Contains(lower, "youtu.be") && !strings.Contains(lower, "youtube.com") {
		return parsedYouTubeTarget{}
	}
	normalized := q
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		normalized = "https://" + q
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return parsedYouTubeTarget{}
	}
	host := strings.ToLower(u.Hostname())
	if host != "youtu.be" && host != "youtube.com" && !strings.HasSuffix(host, ".youtube.com") {
		return parsedYouTubeTarget{}
	}

	var out parsedYouTubeTarget
	params := u.Query()
	listParam := strings.TrimSpace(params.Get("list"))
	if listParam != "" && isValidYouTubeIDToken(listParam) {
		out.PlaylistID = strings.TrimPrefix(listParam, "VL")
	}

	segs := make([]string, 0, 4)
	for _, seg := range strings.Split(u.Path, "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}

	if host == "youtu.be" {
		if len(segs) > 0 && isValidYouTubeVideoID(segs[0]) {
			out.VideoID = segs[0]
		}
		return out
	}

	if v := strings.TrimSpace(params.Get("v")); isValidYouTubeVideoID(v) {
		out.VideoID = v
		return out
	}

	if len(segs) >= 2 {
		switch segs[0] {
		case "shorts", "live", "embed":
			if isValidYouTubeVideoID(segs[1]) {
				out.VideoID = segs[1]
				return out
			}
		case "channel":
			if strings.HasPrefix(segs[1], "UC") && len(segs[1]) >= 10 && isValidYouTubeIDToken(segs[1]) {
				out.ArtistID = segs[1]
				return out
			}
		case "browse":
			bid := segs[1]
			if strings.HasPrefix(bid, "MPREb_") && isValidYouTubeIDToken(bid) {
				out.AlbumID = bid
				return out
			}
			if strings.HasPrefix(bid, "UC") && len(bid) >= 10 && isValidYouTubeIDToken(bid) {
				out.ArtistID = bid
				return out
			}
			if strings.HasPrefix(bid, "VL") && len(bid) > 2 && isValidYouTubeIDToken(bid[2:]) {
				out.PlaylistID = bid[2:]
				return out
			}
		}
	}

	return out
}

// SearchYTMPage queries YouTube Music for the dedicated Search page. When query
// is a YouTube or YouTube Music link, it resolves the target directly.
func (s *PlayerService) SearchYTMPage(query, filter string) (YTMSearchPageResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return YTMSearchPageResult{Sections: []YTMSearchSection{}, Items: []YTMSearchItem{}}, nil
	}
	if s.ytmProv == nil {
		return YTMSearchPageResult{}, fmt.Errorf("ytm: provider unavailable")
	}

	ctx, cancel := context.WithTimeout(s.ctx, ytmHTTPTimeout)
	defer cancel()

	if target := parseYouTubeURL(query); target.valid() {
		return s.resolveYouTubeSearchURL(ctx, target)
	}

	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()
	calls := s.ytmProv.searchCalls(anon)
	if calls.search == nil {
		return YTMSearchPageResult{}, fmt.Errorf("ytm: search unavailable")
	}

	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "", "all":
		return s.searchYTMAll(ctx, calls, query)
	case "songs":
		return s.searchYTMFiltered(ctx, calls, query, ytmFilterSongs, "Song")
	case "videos":
		return s.searchYTMFiltered(ctx, calls, query, ytmFilterVideos, "Video")
	case "albums":
		return s.searchYTMFiltered(ctx, calls, query, ytmFilterAlbums, "Album")
	case "artists":
		return s.searchYTMFiltered(ctx, calls, query, ytmFilterArtists, "Artist")
	case "playlists":
		return s.searchYTMPlaylists(ctx, calls, query)
	default:
		return s.searchYTMAll(ctx, calls, query)
	}
}

// SearchYTMPageMore loads the next page of a filtered YouTube Music search tab.
func (s *PlayerService) SearchYTMPageMore(filter, continuation string) (YTMSearchPageMoreResult, error) {
	continuation = strings.TrimSpace(continuation)
	if continuation == "" {
		return YTMSearchPageMoreResult{Items: []YTMSearchItem{}}, nil
	}
	if s.ytmProv == nil {
		return YTMSearchPageMoreResult{}, fmt.Errorf("ytm: provider unavailable")
	}

	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()
	calls := s.ytmProv.searchCalls(anon)
	if calls.searchContinuation == nil {
		return YTMSearchPageMoreResult{Items: []YTMSearchItem{}}, nil
	}

	ctx, cancel := context.WithTimeout(s.ctx, ytmHTTPTimeout)
	defer cancel()

	rawItems, next, err := calls.searchContinuation(ctx, continuation)
	if err != nil {
		return YTMSearchPageMoreResult{}, err
	}

	forcedKind := forcedKindForFilter(filter)
	items := s.mapYTMMediaItems(rawItems, forcedKind)
	return YTMSearchPageMoreResult{
		Items:        items,
		Continuation: next,
	}, nil
}

// YTMSearchSuggestions fetches live query autocomplete suggestions for YTM search.
func (s *PlayerService) YTMSearchSuggestions(query string) ([]string, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 || parseYouTubeURL(query).valid() {
		return []string{}, nil
	}
	if s.ytmProv == nil {
		return []string{}, nil
	}

	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()
	calls := s.ytmProv.searchCalls(anon)
	if calls.searchSuggestions == nil {
		return []string{}, nil
	}

	ctx, cancel := context.WithTimeout(s.ctx, ytmHTTPTimeout)
	defer cancel()

	raw, err := calls.searchSuggestions(ctx, query)
	if err != nil {
		return nil, err
	}

	lowerQuery := strings.ToLower(query)
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, min(len(raw), 10))
	for _, sug := range raw {
		q := strings.TrimSpace(sug.Query)
		if q == "" {
			continue
		}
		key := strings.ToLower(q)
		if key == lowerQuery {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
		if len(out) >= 10 {
			break
		}
	}

	return out, nil
}

func (s *PlayerService) resolveYouTubeSearchURL(ctx context.Context, target parsedYouTubeTarget) (YTMSearchPageResult, error) {
	calls := s.ytmProv.calls()
	var resolved []YTMSearchItem
	var lastErr error

	if target.VideoID != "" {
		if calls.loadSong == nil {
			return YTMSearchPageResult{}, fmt.Errorf("ytm: song loader unavailable")
		}
		song, err := calls.loadSong(ctx, target.VideoID)
		if err != nil {
			lastErr = err
		} else if song != nil && song.ID != "" {
			if item, ok := s.mapYTMMediaItem(song, ""); ok {
				resolved = append(resolved, item)
			}
		}
	}

	if target.AlbumID != "" {
		if calls.loadPlaylist == nil {
			return YTMSearchPageResult{}, fmt.Errorf("ytm: album loader unavailable")
		}
		pl, err := calls.loadPlaylist(ctx, target.AlbumID, nil)
		if err != nil {
			lastErr = err
		} else if pl != nil {
			resolved = append(resolved, s.mapLoadedPlaylistItem(pl, target.AlbumID, "Album"))
		}
	}

	if target.PlaylistID != "" {
		pl, err := s.loadPlaylistOrMix(ctx, calls, target.PlaylistID)
		if err != nil {
			lastErr = err
		} else if pl != nil {
			kind := "Playlist"
			if pl.Type == ytm.PlaylistTypeAlbum {
				kind = "Album"
			}
			resolved = append(resolved, s.mapLoadedPlaylistItem(pl, target.PlaylistID, kind))
		}
	}

	if target.ArtistID != "" {
		if calls.loadArtist == nil {
			return YTMSearchPageResult{}, fmt.Errorf("ytm: artist loader unavailable")
		}
		artist, err := calls.loadArtist(ctx, target.ArtistID)
		if err != nil {
			lastErr = err
		} else if artist != nil {
			id := firstNonEmpty(artist.ID, target.ArtistID)
			thumb := ytmThumb(artist.Thumbnail)
			s.ytm.put(ytmTrack{
				ID:           id,
				Title:        artist.Name,
				ThumbnailURL: thumb,
			})
			resolved = append(resolved, YTMSearchItem{
				Kind:     "Artist",
				ID:       id,
				Title:    firstNonEmpty(artist.Name, id),
				Subtitle: formatSubscribers(artist.SubscriberCount),
				ImageURL: thumb,
				Playable: false,
			})
		}
	}

	if len(resolved) == 0 {
		if lastErr != nil {
			return YTMSearchPageResult{}, lastErr
		}
		return YTMSearchPageResult{}, fmt.Errorf("ytm: could not resolve YouTube link")
	}

	top := resolved[0]
	rest := resolved[1:]
	if rest == nil {
		rest = []YTMSearchItem{}
	}
	return YTMSearchPageResult{
		TopResult: &top,
		Sections:  []YTMSearchSection{},
		Items:     rest,
		DirectURL: true,
	}, nil
}

func (s *PlayerService) loadPlaylistOrMix(ctx context.Context, calls ytmCalls, id string) (*ytm.Playlist, error) {
	if ytm.IsMixID(id) && calls.loadMix != nil {
		return calls.loadMix(ctx, id, nil)
	}
	if calls.loadPlaylist == nil {
		return nil, fmt.Errorf("ytm: playlist loader unavailable")
	}
	return calls.loadPlaylist(ctx, id, nil)
}

func (s *PlayerService) mapLoadedPlaylistItem(pl *ytm.Playlist, fallbackID, kind string) YTMSearchItem {
	id := firstNonEmpty(pl.ID, fallbackID)
	artist := joinYTMArtists(pl.Artists)
	thumb := ytmThumb(pl.Thumbnail)
	for i := range pl.Items {
		song := &pl.Items[i]
		if song.ID == "" {
			continue
		}
		s.indexYTMSong(song, artist, pl.Name, ytmSongMediaKind(song.Type))
		if thumb == "" {
			thumb = ytmThumb(song.Thumbnail)
		}
	}
	count := pl.ItemCount
	if len(pl.Items) > count {
		count = len(pl.Items)
	}
	sub := playlistSubtitle(artist, pl.Year, count, kind)
	s.ytm.put(ytmTrack{
		ID:           id,
		Title:        pl.Name,
		Artist:       artist,
		ThumbnailURL: thumb,
	})
	return YTMSearchItem{
		Kind:       kind,
		ID:         id,
		Title:      firstNonEmpty(pl.Name, id),
		Subtitle:   sub,
		Artist:     artist,
		Year:       pl.Year,
		TrackCount: count,
		ImageURL:   thumb,
		Playable:   false,
	}
}

func (s *PlayerService) searchYTMAll(ctx context.Context, calls ytmCalls, query string) (YTMSearchPageResult, error) {
	var (
		wg       sync.WaitGroup
		sumRes   *ytm.SearchResults
		sumErr   error
		songsRes *ytm.SearchResults
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		sumRes, sumErr = calls.search(ctx, query, "", false)
	}()
	go func() {
		defer wg.Done()
		songsRes, _ = calls.search(ctx, query, ytmFilterSongs, false)
	}()
	wg.Wait()

	if sumErr != nil {
		return YTMSearchPageResult{}, sumErr
	}
	if sumRes == nil {
		return YTMSearchPageResult{Sections: []YTMSearchSection{}, Items: []YTMSearchItem{}}, nil
	}

	var top *YTMSearchItem
	var allItems []YTMSearchItem

	for i, cat := range sumRes.Categories {
		mapped := s.mapYTMMediaItems(cat.Layout.Items, "")
		if i == 0 && len(mapped) == 1 && isTopResultCategory(cat.Layout.Title) {
			candidate := mapped[0]
			top = &candidate
		}
		allItems = append(allItems, mapped...)
	}

	// Merge filtered songs to enrich album and duration metadata on matching IDs
	// and populate the Songs section when the unfiltered response is sparse.
	if songsRes != nil {
		for _, cat := range songsRes.Categories {
			allItems = append(allItems, s.mapYTMMediaItems(cat.Layout.Items, "Song")...)
		}
	}

	deduped := dedupYTMSearchItems(allItems)
	if top != nil {
		for i := range deduped {
			if deduped[i].Kind == top.Kind && deduped[i].ID == top.ID {
				merged := mergeYTMSearchItem(*top, deduped[i])
				top = &merged
				break
			}
		}
		if strings.TrimSpace(top.Title) == "" {
			top = s.hydrateTopResult(ctx, calls, *top)
		}
	}
	if top == nil || strings.TrimSpace(top.Title) == "" {
		top = nil
		for i := range deduped {
			if strings.TrimSpace(deduped[i].Title) != "" {
				first := deduped[i]
				top = &first
				break
			}
		}
	}

	var songs, artists, albums, videos, playlists []YTMSearchItem
	for _, it := range deduped {
		if strings.TrimSpace(it.Title) == "" {
			continue
		}
		if top != nil && it.ID == top.ID && it.Kind == top.Kind {
			continue
		}
		switch it.Kind {
		case "Song":
			songs = append(songs, it)
		case "Artist":
			artists = append(artists, it)
		case "Album":
			albums = append(albums, it)
		case "Video":
			videos = append(videos, it)
		case "Playlist":
			playlists = append(playlists, it)
		}
	}

	sections := make([]YTMSearchSection, 0, 5)
	if len(songs) > 0 {
		sections = append(sections, YTMSearchSection{Kind: "songs", Title: "Songs", Items: songs})
	}
	if len(artists) > 0 {
		sections = append(sections, YTMSearchSection{Kind: "artists", Title: "Artists", Items: artists})
	}
	if len(albums) > 0 {
		sections = append(sections, YTMSearchSection{Kind: "albums", Title: "Albums", Items: albums})
	}
	if len(videos) > 0 {
		sections = append(sections, YTMSearchSection{Kind: "videos", Title: "Videos", Items: videos})
	}
	if len(playlists) > 0 {
		sections = append(sections, YTMSearchSection{Kind: "playlists", Title: "Playlists", Items: playlists})
	}

	return YTMSearchPageResult{
		TopResult:           top,
		Sections:            sections,
		Items:               []YTMSearchItem{},
		SuggestedCorrection: strings.TrimSpace(sumRes.SuggestedCorrection),
	}, nil
}

// hydrateTopResult fills in title and artwork for a Top Result card whose
// BrowseEndpoint item carried only an ID (a known ytm-go parser omission on
// MusicCardShelfRenderer artists and playlists).
func (s *PlayerService) hydrateTopResult(ctx context.Context, calls ytmCalls, item YTMSearchItem) *YTMSearchItem {
	if item.ID == "" {
		return nil
	}
	switch item.Kind {
	case "Artist":
		if calls.loadArtist == nil {
			return nil
		}
		artist, err := calls.loadArtist(ctx, item.ID)
		if err != nil || artist == nil || strings.TrimSpace(artist.Name) == "" {
			return nil
		}
		thumb := firstNonEmpty(ytmThumb(artist.Thumbnail), item.ImageURL)
		item.Title = artist.Name
		item.Subtitle = firstNonEmpty(formatSubscribers(artist.SubscriberCount), item.Subtitle)
		item.ImageURL = thumb
		s.ytm.put(ytmTrack{ID: item.ID, Title: item.Title, ThumbnailURL: thumb})
		return &item
	case "Album", "Playlist":
		pl, err := s.loadPlaylistOrMix(ctx, calls, item.ID)
		if err != nil || pl == nil || strings.TrimSpace(pl.Name) == "" {
			return nil
		}
		hydrated := s.mapLoadedPlaylistItem(pl, item.ID, item.Kind)
		merged := mergeYTMSearchItem(item, hydrated)
		return &merged
	default:
		return nil
	}
}

func (s *PlayerService) searchYTMFiltered(ctx context.Context, calls ytmCalls, query, params, forcedKind string) (YTMSearchPageResult, error) {
	res, err := calls.search(ctx, query, params, false)
	if err != nil {
		return YTMSearchPageResult{}, err
	}
	if res == nil {
		return YTMSearchPageResult{Sections: []YTMSearchSection{}, Items: []YTMSearchItem{}}, nil
	}

	var items []YTMSearchItem
	continuation := ""
	for _, cat := range res.Categories {
		items = append(items, s.mapYTMMediaItems(cat.Layout.Items, forcedKind)...)
		if continuation == "" && cat.Continuation != "" {
			continuation = cat.Continuation
		}
	}

	return YTMSearchPageResult{
		Sections:            []YTMSearchSection{},
		Items:               dedupYTMSearchItems(items),
		Continuation:        continuation,
		SuggestedCorrection: strings.TrimSpace(res.SuggestedCorrection),
	}, nil
}

func (s *PlayerService) searchYTMPlaylists(ctx context.Context, calls ytmCalls, query string) (YTMSearchPageResult, error) {
	var (
		wg      sync.WaitGroup
		featRes *ytm.SearchResults
		featErr error
		commRes *ytm.SearchResults
		commErr error
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		featRes, featErr = calls.search(ctx, query, ytmFilterFeaturedPlaylists, false)
	}()
	go func() {
		defer wg.Done()
		commRes, commErr = calls.search(ctx, query, ytmFilterCommunityPlaylists, false)
	}()
	wg.Wait()

	if featErr != nil && commErr != nil {
		return YTMSearchPageResult{}, commErr
	}

	var combined []YTMSearchItem
	if featRes != nil {
		var feat []YTMSearchItem
		for _, cat := range featRes.Categories {
			feat = append(feat, s.mapYTMMediaItems(cat.Layout.Items, "Playlist")...)
		}
		if len(feat) > 6 {
			feat = feat[:6]
		}
		combined = append(combined, feat...)
	}

	continuation := ""
	correction := ""
	if commRes != nil {
		correction = strings.TrimSpace(commRes.SuggestedCorrection)
		for _, cat := range commRes.Categories {
			combined = append(combined, s.mapYTMMediaItems(cat.Layout.Items, "Playlist")...)
			if continuation == "" && cat.Continuation != "" {
				continuation = cat.Continuation
			}
		}
	}

	return YTMSearchPageResult{
		Sections:            []YTMSearchSection{},
		Items:               dedupYTMSearchItems(combined),
		Continuation:        continuation,
		SuggestedCorrection: correction,
	}, nil
}

func (s *PlayerService) mapYTMMediaItems(raw []ytm.MediaItem, forcedKind string) []YTMSearchItem {
	out := make([]YTMSearchItem, 0, len(raw))
	for _, item := range raw {
		if mapped, ok := s.mapYTMMediaItem(item, forcedKind); ok {
			out = append(out, mapped)
		}
	}
	return out
}

func (s *PlayerService) mapYTMMediaItem(raw ytm.MediaItem, forcedKind string) (YTMSearchItem, bool) {
	switch it := raw.(type) {
	case *ytm.Song:
		if it == nil {
			return YTMSearchItem{}, false
		}
		return s.mapYTMSearchSong(it, forcedKind)
	case ytm.Song:
		return s.mapYTMSearchSong(&it, forcedKind)
	case *ytm.Playlist:
		if it == nil {
			return YTMSearchItem{}, false
		}
		return s.mapYTMSearchPlaylist(it, forcedKind)
	case ytm.Playlist:
		return s.mapYTMSearchPlaylist(&it, forcedKind)
	case *ytm.Artist:
		if it == nil {
			return YTMSearchItem{}, false
		}
		return s.mapYTMSearchArtist(it)
	case ytm.Artist:
		return s.mapYTMSearchArtist(&it)
	default:
		return YTMSearchItem{}, false
	}
}

func (s *PlayerService) mapYTMSearchSong(it *ytm.Song, forcedKind string) (YTMSearchItem, bool) {
	id := ytm.CleanSongID(it.ID)
	if id == "" {
		return YTMSearchItem{}, false
	}
	thumb := ytmThumb(it.Thumbnail)
	isVideo := it.Type == ytm.SongTypeVideo || (it.Type == "" && isYTMVideoThumb(thumb))
	kind := "Song"
	mediaKind := ytmMediaUnknown
	if forcedKind == "Video" || (forcedKind == "" && isVideo) {
		kind = "Video"
		mediaKind = ytmMediaVideo
	} else if forcedKind == "Song" {
		kind = "Song"
	}

	artist := ytmArtists(it.Artists)
	artists := ytmArtistRefs(it.Artists)
	album := ytmAlbum(it.Album)
	artistID := ytmFirstArtistID(it.Artists)
	ref, err := s.ytmScopedRef(id)
	if err != nil {
		ref = ytmRef(id)
	}

	s.ytm.put(ytmTrack{
		ID:           id,
		Title:        it.Name,
		Artist:       artist,
		Artists:      artists,
		Album:        album,
		DurationMs:   it.DurationMs,
		ThumbnailURL: thumb,
		ArtistID:     artistID,
		MediaKind:    mediaKind,
	})

	subParts := make([]string, 0, 2)
	if artist != "" {
		subParts = append(subParts, artist)
	}
	if album != "" && !strings.EqualFold(album, it.Name) {
		subParts = append(subParts, album)
	}

	return YTMSearchItem{
		Kind:       kind,
		ID:         id,
		Ref:        ref,
		Title:      it.Name,
		Subtitle:   strings.Join(subParts, " · "),
		Artist:     artist,
		ArtistID:   artistID,
		Artists:    artists,
		Album:      album,
		DurationMs: it.DurationMs,
		Explicit:   it.IsExplicit,
		ImageURL:   thumb,
		Playable:   true,
	}, true
}

func (s *PlayerService) mapYTMSearchPlaylist(it *ytm.Playlist, forcedKind string) (YTMSearchItem, bool) {
	id := strings.TrimSpace(it.ID)
	if id == "" {
		return YTMSearchItem{}, false
	}
	kind := "Playlist"
	if it.Type == ytm.PlaylistTypeAlbum {
		kind = "Album"
	}
	if forcedKind == "Album" || forcedKind == "Playlist" {
		kind = forcedKind
	}
	artist := ytmArtists(it.Artists)
	thumb := ytmThumb(it.Thumbnail)
	s.ytm.put(ytmTrack{
		ID:           id,
		Title:        it.Name,
		Artist:       artist,
		ThumbnailURL: thumb,
	})

	return YTMSearchItem{
		Kind:       kind,
		ID:         id,
		Title:      it.Name,
		Subtitle:   playlistSubtitle(artist, it.Year, it.ItemCount, kind),
		Artist:     artist,
		Year:       it.Year,
		TrackCount: it.ItemCount,
		ImageURL:   thumb,
		Playable:   false,
	}, true
}

func (s *PlayerService) mapYTMSearchArtist(it *ytm.Artist) (YTMSearchItem, bool) {
	id := strings.TrimSpace(it.ID)
	if id == "" {
		return YTMSearchItem{}, false
	}
	thumb := ytmThumb(it.Thumbnail)
	s.ytm.put(ytmTrack{
		ID:           id,
		Title:        it.Name,
		ThumbnailURL: thumb,
	})
	return YTMSearchItem{
		Kind:     "Artist",
		ID:       id,
		Title:    it.Name,
		Subtitle: formatSubscribers(it.SubscriberCount),
		ImageURL: thumb,
		Playable: false,
	}, true
}

func playlistSubtitle(artist string, year, count int, kind string) string {
	parts := make([]string, 0, 2)
	if artist != "" {
		parts = append(parts, artist)
	}
	if kind == "Album" && year > 0 {
		parts = append(parts, fmt.Sprintf("%d", year))
	} else if count > 0 {
		if count == 1 {
			parts = append(parts, "1 song")
		} else {
			parts = append(parts, fmt.Sprintf("%d songs", count))
		}
	}
	if len(parts) == 0 {
		return kind
	}
	return strings.Join(parts, " · ")
}

func forcedKindForFilter(filter string) string {
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "songs":
		return "Song"
	case "videos":
		return "Video"
	case "albums":
		return "Album"
	case "artists":
		return "Artist"
	case "playlists":
		return "Playlist"
	default:
		return ""
	}
}

func isTopResultCategory(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return lower == "" || strings.Contains(lower, "top result")
}

func dedupYTMSearchItems(items []YTMSearchItem) []YTMSearchItem {
	out := make([]YTMSearchItem, 0, len(items))
	index := make(map[string]int, len(items))
	for _, it := range items {
		key := it.ID
		if key == "" {
			key = it.Kind + "\x00" + it.Title
		}
		if pos, ok := index[key]; ok {
			out[pos] = mergeYTMSearchItem(out[pos], it)
			continue
		}
		index[key] = len(out)
		out = append(out, it)
	}
	return out
}

func mergeYTMSearchItem(dst, src YTMSearchItem) YTMSearchItem {
	if dst.Kind == "Video" && src.Kind == "Song" {
		dst.Kind = src.Kind
	}
	if dst.Title == "" {
		dst.Title = src.Title
	}
	if dst.Artist == "" {
		dst.Artist = src.Artist
	}
	if dst.ArtistID == "" {
		dst.ArtistID = src.ArtistID
	}
	if dst.Album == "" {
		dst.Album = src.Album
	}
	if dst.DurationMs <= 0 {
		dst.DurationMs = src.DurationMs
	}
	if dst.Year == 0 {
		dst.Year = src.Year
	}
	if dst.TrackCount == 0 {
		dst.TrackCount = src.TrackCount
	}
	if !dst.Explicit && src.Explicit {
		dst.Explicit = true
	}
	if dst.ImageURL == "" {
		dst.ImageURL = src.ImageURL
	}
	if dst.Subtitle == "" {
		dst.Subtitle = src.Subtitle
	} else if dst.Kind == "Song" && dst.Album != "" && !strings.Contains(dst.Subtitle, dst.Album) && !strings.EqualFold(dst.Album, dst.Title) {
		if dst.Artist != "" {
			dst.Subtitle = dst.Artist + " · " + dst.Album
		} else {
			dst.Subtitle = dst.Album
		}
	}
	return dst
}

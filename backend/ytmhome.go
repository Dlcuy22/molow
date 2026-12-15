package backend

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	ytm "github.com/dlcuy22/ytm-go"
)

const (
	ytmHomeFetchTimeout = 10 * time.Second
	ytmHomeMaxPages     = 5
)

type ytmHomeCacheEntry struct {
	page   library.Page
	authed bool
}

// Drops the cached home page. The cache is session-static otherwise: it
// lives until explicit refresh, auth flip, or app restart.
func (y *ytmSource) invalidateHomeCache() {
	y.homeMu.Lock()
	y.homeCache = nil
	y.homeMu.Unlock()
}

// Session-static home feed: fetched once, held until explicit refresh.
// Cold fetch blocks up to ytmHomeFetchTimeout, then falls back to catalogue shelves marked DirectFailed.
func (y *ytmSource) homePage(ctx context.Context, limit int) (library.Page, error) {
	client, authed := y.homeClient()

	y.homeMu.Lock()
	entry := y.homeCache
	y.homeMu.Unlock()
	if entry != nil && entry.authed == authed {
		return entry.page, nil
	}

	if client == nil {
		return y.homeFallback(limit)
	}

	y.homeFetchMu.Lock()
	defer y.homeFetchMu.Unlock()

	y.homeMu.Lock()
	entry = y.homeCache
	y.homeMu.Unlock()
	if entry != nil && entry.authed == authed {
		return entry.page, nil
	}

	fetchCtx, cancel := context.WithTimeout(ctx, ytmHomeFetchTimeout)
	defer cancel()

	page, err := y.fetchHomeDirect(fetchCtx, client, authed)
	if err != nil {
		return y.homeFallback(limit)
	}

	y.storeHomeCache(page, authed)
	return page, nil
}

func (y *ytmSource) homeFallback(limit int) (library.Page, error) {
	page, err := y.homeDBFallback(limit)
	if err != nil {
		return library.Page{}, err
	}
	page.DirectFailed = true
	return page, nil
}

func (y *ytmSource) homeClient() (*ytm.Client, bool) {
	if y == nil || y.svc == nil {
		return nil, false
	}
	if client, err := y.svc.ytmAccountClient(y.id); err == nil && client != nil {
		return client, true
	}
	if y.svc.ytmProv != nil {
		return y.svc.ytmProv.client, false
	}
	return nil, false
}

func (y *ytmSource) storeHomeCache(page library.Page, authed bool) {
	y.homeMu.Lock()
	y.homeCache = &ytmHomeCacheEntry{page: page, authed: authed}
	y.homeMu.Unlock()
}

// Explicit home refresh binding. A failed refresh clears the cache and
// returns the catalogue fallback marked DirectFailed.
func (s *PlayerService) RefreshLibraryHome(id string) (library.Page, error) {
	srcAny, ok := s.librarySource(id)
	if !ok {
		return library.Page{}, fmt.Errorf("ytm: unknown library %q", id)
	}
	src, ok := srcAny.(*ytmSource)
	if !ok {
		return library.Page{}, fmt.Errorf("ytm: library %q is not a YouTube Music library", id)
	}
	return src.refreshHome(s.ctx)
}

func (y *ytmSource) refreshHome(ctx context.Context) (library.Page, error) {
	client, authed := y.homeClient()
	if client == nil {
		y.invalidateHomeCache()
		return y.homeFallback(9)
	}

	y.homeFetchMu.Lock()
	defer y.homeFetchMu.Unlock()

	fetchCtx, cancel := context.WithTimeout(ctx, ytmHomeFetchTimeout)
	defer cancel()

	page, err := y.fetchHomeDirect(fetchCtx, client, authed)
	if err != nil {
		y.invalidateHomeCache()
		return y.homeFallback(9)
	}

	y.storeHomeCache(page, authed)
	return page, nil
}

// Pages the home feed up to ytmHomeMaxPages. minRows 0 keeps ytm-go from
// paging on its own so the page cap lives here.
func (y *ytmSource) fetchHomeDirect(ctx context.Context, client *ytm.Client, authed bool) (library.Page, error) {
	var collected []homeLayoutPage
	var token *string
	for page := 0; page < ytmHomeMaxPages; page++ {
		res, err := client.GetSongFeedWithBrowse(ctx, "FEmusic_home", 0, nil, token, authed)
		if err != nil {
			if page == 0 {
				return library.Page{}, err
			}
			break
		}
		for _, layout := range res.Layouts {
			collected = append(collected, homeLayoutPage{layout: layout, page: page})
		}
		if res.Continuation == "" {
			break
		}
		next := res.Continuation
		token = &next
		if homeTargetsComplete(classifyHomeLayouts(collected)) {
			break
		}
	}
	if len(collected) == 0 {
		return library.Page{}, fmt.Errorf("ytm: home feed returned no shelves")
	}

	return library.Page{Shelves: y.mapHomeLayouts(collected)}, nil
}

type homeLayoutPage struct {
	layout ytm.MediaItemLayout
	page   int
}

type parsedHomeLayout struct {
	layout    ytm.MediaItemLayout
	page      int
	browse    string
	hasHeader bool
	numCols   int
	songs     []ytm.Song
	videos    []ytm.Song
	albums    []ytm.Playlist
	playlists []ytm.Playlist
	ordered   []parsedHomeItem
}

// parsedHomeItem preserves server order across kinds (speed dial tiles
// interleave songs, videos, and playlists).
type parsedHomeItem struct {
	song     *ytm.Song
	playlist *ytm.Playlist
}

type homeShelfPicks struct {
	mix       *parsedHomeLayout
	speed     *parsedHomeLayout
	forgotten *parsedHomeLayout
	videos    *parsedHomeLayout
	albums    *parsedHomeLayout
}

func homeTargetsComplete(picks homeShelfPicks) bool {
	return picks.mix != nil && picks.albums != nil && picks.videos != nil && picks.forgotten != nil
}

// Assigns layouts to shelves structurally (item kinds, layout type,
// view-more browse ID). Shelf titles are localized and never matched.
func classifyHomeLayouts(collected []homeLayoutPage) homeShelfPicks {
	parsed := make([]parsedHomeLayout, 0, len(collected))
	for _, c := range collected {
		p := parsedHomeLayout{layout: c.layout, page: c.page, hasHeader: c.layout.HasHeader, numCols: c.layout.NumItemsPerColumn}
		if c.layout.ViewMore != nil {
			p.browse = c.layout.ViewMore.BrowseID
		}
		if p.browse == "" {
			p.browse = c.layout.BrowseID
		}
		for _, item := range c.layout.Items {
			switch it := item.(type) {
			case *ytm.Song:
				if it == nil {
					continue
				}
				switch {
				case it.Type == ytm.SongTypeVideo:
					p.videos = append(p.videos, *it)
					orderedSong := *it
					p.ordered = append(p.ordered, parsedHomeItem{song: &orderedSong})
				case it.Type == ytm.SongTypePodcast:
					continue
				default:
					p.songs = append(p.songs, *it)
					orderedSong := *it
					p.ordered = append(p.ordered, parsedHomeItem{song: &orderedSong})
				}
			case ytm.Song:
				if it.Type == ytm.SongTypeVideo {
					p.videos = append(p.videos, it)
					orderedSong := it
					p.ordered = append(p.ordered, parsedHomeItem{song: &orderedSong})
				} else if it.Type != ytm.SongTypePodcast {
					p.songs = append(p.songs, it)
					orderedSong := it
					p.ordered = append(p.ordered, parsedHomeItem{song: &orderedSong})
				}
			case *ytm.Playlist:
				if it != nil {
					p.playlists = append(p.playlists, *it)
					if it.Type == ytm.PlaylistTypeAlbum {
						p.albums = append(p.albums, *it)
					}
					orderedPlaylist := *it
					p.ordered = append(p.ordered, parsedHomeItem{playlist: &orderedPlaylist})
				}
			case ytm.Playlist:
				p.playlists = append(p.playlists, it)
				if it.Type == ytm.PlaylistTypeAlbum {
					p.albums = append(p.albums, it)
				}
				orderedPlaylist := it
				p.ordered = append(p.ordered, parsedHomeItem{playlist: &orderedPlaylist})
			}
		}
		parsed = append(parsed, p)
	}

	var picks homeShelfPicks
	// Mix tiers: continuation GridAlt with 4 columns first (the web mixes
	// shape), then continuation any-columns, then page-1 equivalents.
	pickMix := func(wantContinuation, wantFour bool) *parsedHomeLayout {
		for i := range parsed {
			p := &parsed[i]
			if wantContinuation && p.page == 0 {
				continue
			}
			if wantFour && p.numCols != 4 {
				continue
			}
			if p.layout.Type == ytm.LayoutTypeGridAlt && len(p.songs) >= 12 && !homeNonMixBrowse(p.browse) {
				return p
			}
		}
		return nil
	}
	for _, tier := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
		if picks.mix = pickMix(tier[0], tier[1]); picks.mix != nil {
			break
		}
	}
	// Speed dial leads page 1 as a grid carousel; accept the headerless
	// shape too. Position matters: lookalikes exist further down.
	for i := range parsed {
		p := &parsed[i]
		isGridCarousel := p.layout.Type == ytm.LayoutTypeGridCarousel
		if p.page == 0 && (isGridCarousel || !p.hasHeader) && p != picks.mix && (len(p.songs) > 0 || len(p.videos) > 0 || len(p.albums) > 0 || len(p.playlists) > 0) {
			picks.speed = p
			break
		}
	}
	// Albums prefer continuation layouts with 4+ album items; single-album
	// page-1 promo shelves must not win the slot.
	for _, wantContinuation := range []bool{true, false} {
		for i := range parsed {
			p := &parsed[i]
			if wantContinuation && p.page == 0 {
				continue
			}
			if len(p.albums) >= 4 && len(p.albums) >= len(p.songs)+len(p.videos) {
				picks.albums = p
				break
			}
		}
		if picks.albums != nil {
			break
		}
	}
	for i := range parsed {
		p := &parsed[i]
		if picks.speed == nil && strings.HasPrefix(p.browse, "FEmusic_listen_again") && len(p.songs) > 0 {
			picks.speed = p
		}
		if picks.forgotten == nil && strings.HasPrefix(p.browse, "FEmusic_forgotten_favorites") && len(p.songs) > 0 {
			picks.forgotten = p
		}
		if picks.videos == nil && len(p.videos) >= 3 && len(p.videos) > len(p.songs) {
			picks.videos = p
		}

	}
	// No forgotten fallback: web sends it as playlist cards, not songs, so
	// a guessed substitute shelf would mislabel unrelated tracks.
	return picks
}

func homeNonMixBrowse(browse string) bool {
	for _, prefix := range []string{"FEmusic_quickpicks", "FEmusic_listen_again", "FEmusic_forgotten_favorites"} {
		if strings.HasPrefix(browse, prefix) {
			return true
		}
	}
	return false
}

type knownHomeTrack struct {
	coverID  string
	thumb    string
	title    string
	artist   string
	album    string
	duration int64
	liked    bool
}

// Fixed-order shelves: mix, speed dial, albums, videos, forgotten.
// Track shelves share one dedup seen-set by video ID.
func (y *ytmSource) mapHomeLayouts(collected []homeLayoutPage) []library.Shelf {
	picks := classifyHomeLayouts(collected)
	seen := make(map[string]struct{})

	mixSongs := dedupHomeSongs(pickSongs(picks.mix), seen)
	mixSeen := make(map[string]struct{}, len(seen))
	for id := range seen {
		mixSeen[id] = struct{}{}
	}
	speedSongs := dedupHomeSongs(append(pickSongs(picks.speed), pickVideoSongs(picks.speed)...), seen)
	forgottenSongs := dedupHomeSongs(pickSongs(picks.forgotten), seen)

	var knownIDs []ytm.Song
	knownIDs = append(knownIDs, mixSongs...)
	knownIDs = append(knownIDs, speedSongs...)
	knownIDs = append(knownIDs, forgottenSongs...)
	if picks.videos != nil {
		knownIDs = append(knownIDs, picks.videos.videos...)
	}
	known := y.knownHomeTracks(knownIDs)

	// Fill the hero's last-column shortfall (the big card consumes one tile
	// slot) with Speed dial tracks not in the mix and with a known artist.
	heroSongs := mixSongs
	if len(mixSongs) > 1 {
		if rem := (len(mixSongs) - 1) % 4; rem != 0 {
			need := 4 - rem
			for _, song := range speedSongs {
				if need == 0 {
					break
				}
				artist := ytmArtists(song.Artists)
				if artist == "" {
					if k, ok := known[ytm.CleanSongID(song.ID)]; ok {
						artist = k.artist
					}
				}
				if artist == "" {
					continue
				}
				heroSongs = append(heroSongs, song)
				need--
			}
		}
	}

	var shelves []library.Shelf
	if len(mixSongs) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "mix", Title: "", Layout: "hero", Kind: "tracks", PlayAll: true,
			Items: y.homeTracks(heroSongs, known),
		})
	}
	if speedItems := y.homeSpeedItems(picks.speed, mixSeen, known); len(speedItems) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "speed_dial", Title: "Speed dial", Layout: "speeddial", Kind: "speeddial", PlayAll: true,
			Items:      y.homeTracks(speedSongs, known),
			SpeedItems: speedItems,
		})
	}
	if picks.albums != nil && len(picks.albums.albums) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "albums", Title: "Albums for you", Layout: "row", Kind: "albums",
			Albums: homeAlbums(picks.albums.albums, y.id),
		})
	}
	if picks.videos != nil && len(picks.videos.videos) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "videos", Title: "Music videos for you", Layout: "row", Kind: "videos",
			Videos: y.homeVideos(picks.videos.videos, known),
		})
	}
	if len(forgottenSongs) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "forgotten", Title: "Forgotten favorites", Layout: "grid2", Kind: "tracks", PlayAll: true,
			Items: y.homeTracks(forgottenSongs, known),
		})
	}
	return shelves
}

func pickSongs(p *parsedHomeLayout) []ytm.Song {
	if p == nil {
		return nil
	}
	return p.songs
}

func pickVideoSongs(p *parsedHomeLayout) []ytm.Song {
	if p == nil {
		return nil
	}
	return p.videos
}

// Speed tiles in server order: song/video lockups become tracks,
// playlist lockups become playlist tiles.
func (y *ytmSource) homeSpeedItems(p *parsedHomeLayout, mixSeen map[string]struct{}, known map[string]knownHomeTrack) []library.SpeedItem {
	if p == nil {
		return nil
	}
	seenTracks := make(map[string]struct{})
	seenPlaylists := make(map[string]struct{})
	var out []library.SpeedItem
	for _, entry := range p.ordered {
		if entry.song != nil {
			id := ytm.CleanSongID(entry.song.ID)
			if id == "" {
				continue
			}
			if _, dup := mixSeen[id]; dup {
				continue
			}
			if _, dup := seenTracks[id]; dup {
				continue
			}
			seenTracks[id] = struct{}{}
			song := *entry.song
			song.ID = id
			track := y.homeTrack(song, known)
			out = append(out, library.SpeedItem{Title: track.Title, Track: &track})
			continue
		}
		if entry.playlist != nil {
			pl := entry.playlist
			if pl.ID == "" {
				continue
			}
			if _, dup := seenPlaylists[pl.ID]; dup {
				continue
			}
			seenPlaylists[pl.ID] = struct{}{}
			playlist := &library.Playlist{
				ID:        pl.ID,
				LibraryID: y.id,
				Name:      pl.Name,
				RemoteID:  pl.ID,
			}
			out = append(out, library.SpeedItem{
				Title:    pl.Name,
				ImageURL: ytmThumb(pl.Thumbnail),
				Playlist: playlist,
			})
		}
	}
	return out
}

func dedupHomeSongs(songs []ytm.Song, seen map[string]struct{}) []ytm.Song {
	out := make([]ytm.Song, 0, len(songs))
	for _, song := range songs {
		id := ytm.CleanSongID(song.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		song.ID = id
		out = append(out, song)
	}
	return out
}

// Batch-reads catalogue rows so known tracks keep local cover/liked state.
// Unknown tracks stay ephemeral: remote thumbnail only, nothing written.
func (y *ytmSource) knownHomeTracks(songs []ytm.Song) map[string]knownHomeTrack {
	out := make(map[string]knownHomeTrack)
	if y.store == nil || len(songs) == 0 {
		return out
	}
	ids := make([]string, 0, len(songs))
	for _, song := range songs {
		if song.ID != "" {
			ids = append(ids, song.ID)
		}
	}
	rows, err := y.store.RemoteTracksByNativeIDs(ids)
	if err != nil {
		return out
	}
	for nativeID, row := range rows {
		ref := library.ScopedRemoteRef(library.KindYTM, y.id, nativeID)
		liked, _ := y.store.Liked(ref)
		if !liked {
			liked, _ = y.store.Liked(library.RemoteRef(library.KindYTM, nativeID))
		}
		out[nativeID] = knownHomeTrack{
			coverID: row.CoverID, thumb: row.ThumbnailURL, title: row.Title,
			artist: row.Artist, album: row.Album, duration: row.DurationMs, liked: liked,
		}
	}
	return out
}

func (y *ytmSource) homeTrack(song ytm.Song, known map[string]knownHomeTrack) library.Track {
	id := ytm.CleanSongID(song.ID)
	thumb := ytmThumb(song.Thumbnail)
	tr := library.Track{
		Ref:        library.ScopedRemoteRef(library.KindYTM, y.id, id),
		LibraryID:  y.id,
		Kind:       library.KindYTM,
		NativeID:   id,
		Title:      song.Name,
		Artist:     ytmArtists(song.Artists),
		Album:      ytmAlbum(song.Album),
		DurationMs: song.DurationMs,
		Flags:      library.FlagPlayable | library.FlagLikeable,
	}
	if k, ok := known[id]; ok {
		tr.Liked = k.liked
		tr.CoverID = k.coverID
		tr.Title = firstNonEmpty(tr.Title, k.title)
		tr.Artist = firstNonEmpty(tr.Artist, k.artist)
		tr.Album = firstNonEmpty(tr.Album, k.album)
		if tr.DurationMs == 0 {
			tr.DurationMs = k.duration
		}
		thumb = firstNonEmpty(thumb, k.thumb)
	}
	if tr.CoverID == "" {
		tr.ImageURL = thumb
	}
	tr.Artist = trimArtistTopic(tr.Artist)
	// Seed the in-memory index (no DB write): queue actions send refs
	// only, so upcoming queue rows take title, artist, and cover from here.
	if y.svc != nil && y.svc.ytm != nil && id != "" {
		kind := ytmMediaUnknown
		if song.Type == ytm.SongTypeVideo || (song.Type == "" && isYTMVideoThumb(thumb)) {
			kind = ytmMediaVideo
		}
		y.svc.ytm.put(ytmTrack{
			ID:           id,
			Title:        tr.Title,
			Artist:       tr.Artist,
			Album:        tr.Album,
			DurationMs:   tr.DurationMs,
			CoverID:      tr.CoverID,
			ThumbnailURL: thumb,
			ArtistID:     ytmFirstArtistID(song.Artists),
			MediaKind:    kind,
		})
	}
	return tr
}

func (y *ytmSource) homeTracks(songs []ytm.Song, known map[string]knownHomeTrack) []library.Track {
	out := make([]library.Track, 0, len(songs))
	for _, song := range songs {
		out = append(out, y.homeTrack(song, known))
	}
	return out
}

func (y *ytmSource) homeVideos(songs []ytm.Song, known map[string]knownHomeTrack) []library.Video {
	out := make([]library.Video, 0, len(songs))
	for _, song := range songs {
		id := ytm.CleanSongID(song.ID)
		if id == "" {
			continue
		}
		tr := y.homeTrack(song, known)
		out = append(out, library.Video{
			ID:           id,
			Title:        tr.Title,
			Subtitle:     tr.Artist,
			DurationMs:   tr.DurationMs,
			ThumbnailURL: firstNonEmpty(ytmThumb(song.Thumbnail), tr.ImageURL),
			CoverID:      tr.CoverID,
			Track:        &tr,
		})
	}
	return out
}

func homeAlbums(playlists []ytm.Playlist, libraryID string) []library.Album {
	out := make([]library.Album, 0, len(playlists))
	for _, pl := range playlists {
		if pl.ID == "" {
			continue
		}
		out = append(out, library.Album{
			ID:        pl.ID,
			LibraryID: libraryID,
			Name:      pl.Name,
			Artist:    ytmArtists(pl.Artists),
			Year:      pl.Year,
			ImageURL:  ytmThumb(pl.Thumbnail),
		})
	}
	return out
}

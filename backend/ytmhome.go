package backend

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	libhome "github.com/dlcuy22/molow/internal/library/home"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

const (
	ytmHomeFetchTimeout = 15 * time.Second
	ytmHomeMaxPages     = 5
	ytmHomeWorkers      = 4
)

type ytmHomeCacheEntry struct {
	page   library.Page
	authed bool
}

type ytmHomeDeps struct {
	getBrowsePage  func(ctx context.Context, browseID string, params *string, cont *string, authed bool) (*ytm.FeedLoadResult, error)
	getSongRelated func(ctx context.Context, songID string) ([]ytm.RelatedGroup, error)
	loadArtist     func(ctx context.Context, artistID string) (*ytm.Artist, error)
	getArtistRadio func(ctx context.Context, artistID string) (*ytm.Playlist, error)
	getGenreTiles  func(ctx context.Context) []ytmGenreTile
	lookupGenre    func(ctx context.Context, artist string) string
}

func (y *ytmSource) resolveHomeDeps(client *ytm.Client) ytmHomeDeps {
	if y.homeDeps != nil {
		return *y.homeDeps
	}
	if y.homeGenres == nil {
		y.homeGenres = newYTMGenreCache()
	}
	httpClient := &http.Client{Timeout: ytmGenreLookupTimeout}
	return ytmHomeDeps{
		getBrowsePage: func(ctx context.Context, browseID string, params *string, cont *string, authed bool) (*ytm.FeedLoadResult, error) {
			return client.GetSongFeedWithBrowse(ctx, browseID, 0, params, cont, authed)
		},
		getSongRelated: func(ctx context.Context, songID string) ([]ytm.RelatedGroup, error) {
			return client.GetSongRelated(ctx, songID)
		},
		loadArtist: func(ctx context.Context, artistID string) (*ytm.Artist, error) {
			return client.LoadArtist(ctx, artistID)
		},
		getArtistRadio: func(ctx context.Context, artistID string) (*ytm.Playlist, error) {
			return client.GetArtistRadio(ctx, artistID, nil)
		},
		getGenreTiles: func(ctx context.Context) []ytmGenreTile {
			return y.homeGenres.getTiles(ctx, httpClient, "")
		},
		lookupGenre: func(ctx context.Context, artist string) string {
			return y.homeGenres.lookupArtistGenre(ctx, httpClient, "", artist)
		},
	}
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

	if client == nil && y.homeDeps == nil {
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

type homeRefresher interface {
	RefreshHome(ctx context.Context) (library.Page, error)
}

// RefreshLibraryHome invalidates any cached home page and rebuilds it now.
func (s *PlayerService) RefreshLibraryHome(id string) (library.Page, error) {
	srcAny, ok := s.librarySource(id)
	if !ok {
		return library.Page{}, fmt.Errorf("library: unknown %q", id)
	}
	if hr, ok := srcAny.(homeRefresher); ok {
		return hr.RefreshHome(s.ctx)
	}
	return srcAny.Feed(s.ctx, "home", "", 9)
}

// RefreshHome refetches the YTM home page and clears cache on failure.
func (y *ytmSource) RefreshHome(ctx context.Context) (library.Page, error) {
	return y.refreshHome(ctx)
}

func (y *ytmSource) refreshHome(ctx context.Context) (library.Page, error) {
	client, authed := y.homeClient()
	if client == nil && y.homeDeps == nil {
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

// fetchHomeDirect pages FEmusic_home and builds Taste-grown rows in parallel,
// then merges personal history and likes ahead of the YTM feed.
func (y *ytmSource) fetchHomeDirect(ctx context.Context, client *ytm.Client, authed bool) (library.Page, error) {
	deps := y.resolveHomeDeps(client)
	rng := libhome.NewClockRNG(29)

	// Sync upstream YTM history (throttled) and fetch FEmusic_home concurrently.
	var (
		collected []homeLayoutPage
		feedErr   error
		wg        sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		var token *string
		for page := 0; page < ytmHomeMaxPages; page++ {
			res, err := deps.getBrowsePage(ctx, "FEmusic_home", nil, token, authed)
			if err != nil {
				if page == 0 {
					feedErr = err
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
	}()

	if authed && y.svc != nil && y.homeDeps == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() {
				_ = y.svc.syncLibraryHistory(y.id, false)
				close(done)
			}()
			select {
			case <-done:
			case <-syncCtx.Done():
			}
		}()
	}
	wg.Wait()

	if feedErr != nil {
		return library.Page{}, feedErr
	}
	if len(collected) == 0 {
		return library.Page{}, fmt.Errorf("ytm: home feed returned no shelves")
	}

	var (
		taste          sqlite.HomeTaste
		playlists      []library.Playlist
		personalAlbums []library.Album
	)
	if y.store != nil {
		if t, err := y.store.HomeTaste(y.id, time.Now()); err == nil {
			taste = t
		}
		if pls, err := y.store.Playlists(y.id); err == nil {
			playlists = pls
		}
		if albs, err := y.store.CatalogueAlbumsRanked(y.id, taste.TopArtists, taste.TopGenres, taste.RecentAlbums, 12); err == nil {
			personalAlbums = albs
		}
	}

	recs := y.fetchYTMTasteRecommendations(ctx, deps, authed, taste, rng)
	return library.Page{Shelves: y.mergeHomeShelves(collected, taste, playlists, personalAlbums, recs, rng)}, nil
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

type ytmTasteRecs struct {
	because     []library.Shelf
	moreLike    []library.Shelf
	genres      []library.Shelf
	newReleases *library.Shelf
}

func (y *ytmSource) fetchYTMTasteRecommendations(ctx context.Context, deps ytmHomeDeps, authed bool, taste sqlite.HomeTaste, rng *rand.Rand) ytmTasteRecs {
	if rng == nil {
		rng = libhome.NewClockRNG(31)
	}
	if len(taste.RankedTracks) == 0 && len(taste.TopArtists) == 0 {
		return ytmTasteRecs{}
	}
	sem := make(chan struct{}, ytmHomeWorkers)
	acquire := func() bool {
		select {
		case sem <- struct{}{}:
			return true
		case <-ctx.Done():
			return false
		}
	}
	release := func() { <-sem }

	seeds := libhome.PickSongSeeds(taste, 4, rng)
	if len(seeds) > 3 {
		seeds = seeds[:3]
	}

	var artistSeeds []sqlite.TasteArtist
	for _, ta := range taste.TopArtists {
		id := ta.ArtistID
		if id == "" {
			id = taste.ArtistIDs[strings.ToLower(ta.Name)]
		}
		if id == "" && y.svc != nil && y.svc.ytm != nil {
			// Best-effort lookup from recently played refs in the in-memory index.
			for _, tr := range taste.RecentTracks {
				if strings.EqualFold(tr.Artist, ta.Name) {
					if idxEntry, ok := y.svc.ytm.lookup(tr.Ref); ok && idxEntry.ArtistID != "" {
						id = idxEntry.ArtistID
						break
					}
				}
			}
		}
		if strings.HasPrefix(id, "UC") {
			ta.ArtistID = id
			artistSeeds = append(artistSeeds, ta)
			if len(artistSeeds) >= 6 {
				break
			}
		}
	}

	var (
		becauseMu  sync.Mutex
		becauseMap = make(map[int]library.Shelf)
		artistsMu  sync.Mutex
		artistList = make([]*ytm.Artist, 0, len(artistSeeds))
		genreRows  []library.Shelf
		wg         sync.WaitGroup
	)

	// 1. Because you like {Song} via GetSongRelated.
	for i, seed := range seeds {
		vid := ytmID(seed.Ref)
		if vid == "" || deps.getSongRelated == nil {
			continue
		}
		wg.Add(1)
		go func(idx int, s library.Track, videoID string) {
			defer wg.Done()
			if !acquire() {
				return
			}
			groups, err := deps.getSongRelated(ctx, videoID)
			release()
			if err != nil {
				return
			}
			var raw []ytm.Song
			for _, grp := range groups {
				for _, it := range grp.Items {
					if song, ok := asYTMSong(it); ok && ytm.CleanSongID(song.ID) != videoID && song.Type != ytm.SongTypeVideo && song.Type != ytm.SongTypePodcast {
						raw = append(raw, song)
					}
				}
			}
			known := y.knownHomeTracks(raw)
			cands := y.homeTracks(raw, known)
			picked := libhome.PickTracks(cands, taste, 12, 2, libhome.NewClockRNG(int64(40+idx)))
			if len(picked) < 4 {
				return
			}
			becauseMu.Lock()
			becauseMap[idx] = library.Shelf{
				ID:      fmt.Sprintf("because_%d", idx),
				Title:   "Because you like " + s.Title,
				Layout:  "grid2",
				Kind:    "tracks",
				PlayAll: true,
				Items:   picked,
			}
			becauseMu.Unlock()
		}(i, seed, vid)
	}

	// 2. Artist pages (shared by New from your artists and More like {Artist}).
	if deps.loadArtist != nil {
		for _, ta := range artistSeeds {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				if !acquire() {
					return
				}
				art, err := deps.loadArtist(ctx, id)
				release()
				if err != nil || art == nil {
					return
				}
				artistsMu.Lock()
				artistList = append(artistList, art)
				artistsMu.Unlock()
			}(ta.ArtistID)
		}
	}

	// 3. Because you listen to {Genre} via iTunes genre + FEmusic_moods_and_genres.
	if deps.getGenreTiles != nil && deps.lookupGenre != nil && deps.getBrowsePage != nil && len(taste.TopArtists) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var tiles []ytmGenreTile
			var genreMu sync.Mutex
			artistGenres := make(map[int]string)

			var gwg sync.WaitGroup
			gwg.Add(1)
			go func() {
				defer gwg.Done()
				if !acquire() {
					return
				}
				t := deps.getGenreTiles(ctx)
				release()
				tiles = t
			}()

			limitArtists := min(len(taste.TopArtists), 8)
			for idx := 0; idx < limitArtists; idx++ {
				gwg.Add(1)
				go func(i int, name string) {
					defer gwg.Done()
					if !acquire() {
						return
					}
					g := deps.lookupGenre(ctx, name)
					release()
					if g != "" {
						genreMu.Lock()
						artistGenres[i] = g
						genreMu.Unlock()
					}
				}(idx, taste.TopArtists[idx].Name)
			}
			gwg.Wait()

			if len(tiles) == 0 {
				return
			}
			tileWeights := make(map[int]int)
			for idx, g := range artistGenres {
				if tileIdx, ok := matchYTMGenreTile(g, tiles); ok {
					tileWeights[tileIdx] += max(1, taste.TopArtists[idx].Plays)
				}
			}
			type weightedTile struct {
				idx    int
				weight int
			}
			var ranked []weightedTile
			for idx, w := range tileWeights {
				ranked = append(ranked, weightedTile{idx: idx, weight: w})
			}
			sort.Slice(ranked, func(i, j int) bool {
				if ranked[i].weight != ranked[j].weight {
					return ranked[i].weight > ranked[j].weight
				}
				return ranked[i].idx < ranked[j].idx
			})
			if len(ranked) > 3 {
				ranked = ranked[:3]
			}

			var rowMu sync.Mutex
			var rwg sync.WaitGroup
			rowMap := make(map[int]library.Shelf)
			for pos, wt := range ranked {
				rwg.Add(1)
				go func(order int, tile ytmGenreTile) {
					defer rwg.Done()
					if !acquire() {
						return
					}
					var paramsPtr *string
					if tile.Params != "" {
						p := tile.Params
						paramsPtr = &p
					}
					res, err := deps.getBrowsePage(ctx, tile.BrowseID, paramsPtr, nil, authed)
					release()
					if err != nil || res == nil {
						return
					}
					var raw []ytm.Song
					for _, layout := range res.Layouts {
						for _, it := range layout.Items {
							if song, ok := asYTMSong(it); ok && song.Type != ytm.SongTypeVideo && song.Type != ytm.SongTypePodcast {
								raw = append(raw, song)
							}
						}
					}
					known := y.knownHomeTracks(raw)
					cands := y.homeTracks(raw, known)
					picked := libhome.PickTracks(cands, taste, 12, 2, libhome.NewClockRNG(int64(70+order)))
					if len(picked) < 4 {
						return
					}
					rowMu.Lock()
					rowMap[order] = library.Shelf{
						ID:      fmt.Sprintf("genre_%d", order),
						Title:   "Because you listen to " + tile.Title,
						Layout:  "grid2",
						Kind:    "tracks",
						PlayAll: true,
						Items:   picked,
					}
					rowMu.Unlock()
				}(pos, tiles[wt.idx])
			}
			rwg.Wait()
			for i := 0; i < len(ranked); i++ {
				if sh, ok := rowMap[i]; ok {
					genreRows = append(genreRows, sh)
				}
			}
		}()
	}
	wg.Wait()

	var out ytmTasteRecs
	for i := 0; i < len(seeds); i++ {
		if sh, ok := becauseMap[i]; ok {
			out.because = append(out.because, sh)
		}
	}
	out.genres = genreRows

	if len(artistList) > 0 {
		out.newReleases = y.buildYTMNewFromArtists(artistList)

		if deps.getArtistRadio != nil {
			shuffled := append([]*ytm.Artist(nil), artistList...)
			libhome.Shuffle(shuffled, rng)
			if len(shuffled) > 3 {
				shuffled = shuffled[:3]
			}
			var mlMu sync.Mutex
			var mlWg sync.WaitGroup
			mlMap := make(map[int]library.Shelf)
			for i, art := range shuffled {
				mlWg.Add(1)
				go func(idx int, a *ytm.Artist) {
					defer mlWg.Done()
					if !acquire() {
						return
					}
					pl, err := deps.getArtistRadio(ctx, a.ID)
					release()
					if err != nil || pl == nil {
						return
					}
					artLower := strings.ToLower(strings.TrimSpace(a.Name))
					var raw []ytm.Song
					for _, s := range pl.Items {
						if s.Type == ytm.SongTypeVideo || s.Type == ytm.SongTypePodcast {
							continue
						}
						sameArtist := false
						for _, sa := range s.Artists {
							if (sa.ID != "" && sa.ID == a.ID) || (artLower != "" && strings.ToLower(strings.TrimSpace(sa.Name)) == artLower) {
								sameArtist = true
								break
							}
						}
						if !sameArtist {
							raw = append(raw, s)
						}
					}
					known := y.knownHomeTracks(raw)
					cands := y.homeTracks(raw, known)
					picked := libhome.PickTracks(cands, taste, 12, 1, libhome.NewClockRNG(int64(80+idx)))
					if len(picked) < 4 {
						return
					}
					mlMu.Lock()
					mlMap[idx] = library.Shelf{
						ID:      fmt.Sprintf("more_like_%d", idx),
						Title:   "More like " + a.Name,
						Layout:  "grid2",
						Kind:    "tracks",
						PlayAll: true,
						Items:   picked,
					}
					mlMu.Unlock()
				}(i, art)
			}
			mlWg.Wait()
			for i := 0; i < len(shuffled); i++ {
				if sh, ok := mlMap[i]; ok {
					out.moreLike = append(out.moreLike, sh)
				}
			}
		}
	}

	return out
}

func (y *ytmSource) buildYTMNewFromArtists(artists []*ytm.Artist) *library.Shelf {
	minYear := time.Now().Year() - 1
	seen := make(map[string]bool)
	var releases []library.Album
	for _, art := range artists {
		for _, layout := range art.Layouts {
			titleLower := strings.ToLower(layout.Title)
			isAlbumShelf := strings.Contains(titleLower, "album") || strings.Contains(titleLower, "single") || strings.Contains(titleLower, "ep")
			taken := 0
			for _, it := range layout.Items {
				pl, ok := asYTMPlaylist(it)
				if !ok || pl.ID == "" {
					continue
				}
				if !isAlbumShelf && pl.Type != ytm.PlaylistTypeAlbum {
					continue
				}
				if pl.Year < minYear || seen[pl.ID] {
					continue
				}
				seen[pl.ID] = true
				artistName := ytmArtists(pl.Artists)
				if artistName == "" {
					artistName = art.Name
				}
				releases = append(releases, library.Album{
					ID:        pl.ID,
					LibraryID: y.id,
					Name:      pl.Name,
					Artist:    artistName,
					Year:      pl.Year,
					ImageURL:  ytmThumb(pl.Thumbnail),
				})
				taken++
				if taken >= 2 {
					break
				}
			}
		}
	}
	if len(releases) < 2 {
		return nil
	}
	sort.SliceStable(releases, func(i, j int) bool {
		return releases[i].Year > releases[j].Year
	})
	if len(releases) > 12 {
		releases = releases[:12]
	}
	return &library.Shelf{
		ID:     "new_from_artists",
		Title:  "New from your artists",
		Layout: "row",
		Kind:   "albums",
		Albums: releases,
	}
}

type extractedHomeFeed struct {
	picks          homeShelfPicks
	mixSongs       []ytm.Song
	mixSeen        map[string]struct{}
	speedSongs     []ytm.Song
	forgottenSongs []ytm.Song
	known          map[string]knownHomeTrack
}

func (y *ytmSource) extractHomeFeedData(collected []homeLayoutPage) extractedHomeFeed {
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

	return extractedHomeFeed{
		picks:          picks,
		mixSongs:       mixSongs,
		mixSeen:        mixSeen,
		speedSongs:     speedSongs,
		forgottenSongs: forgottenSongs,
		known:          y.knownHomeTracks(knownIDs),
	}
}

func (y *ytmSource) mergeHomeShelves(
	collected []homeLayoutPage,
	taste sqlite.HomeTaste,
	playlists []library.Playlist,
	personalAlbums []library.Album,
	recs ytmTasteRecs,
	rng *rand.Rand,
) []library.Shelf {
	feed := y.extractHomeFeedData(collected)
	ytmMixTracks := y.homeTracks(feed.mixSongs, feed.known)
	ytmSpeedTracks := y.homeTracks(feed.speedSongs, feed.known)
	ytmSpeedItems := y.homeSpeedItems(feed.picks.speed, feed.mixSeen, feed.known)
	ytmForgotten := y.homeTracks(feed.forgottenSongs, feed.known)
	var ytmAlbums []library.Album
	if feed.picks.albums != nil {
		ytmAlbums = homeAlbums(feed.picks.albums.albums, y.id)
	}

	if rng == nil {
		rng = libhome.NewClockRNG(61)
	}
	heroBackfill := append(append([]library.Track{}, ytmMixTracks...), ytmSpeedTracks...)
	hero := libhome.BuildHero(taste, heroBackfill, rng)
	heroRefs := make(map[string]bool, len(hero.Items))
	for _, tr := range hero.Items {
		heroRefs[tr.Ref] = true
	}

	var newRelAlbums []library.Album
	if recs.newReleases != nil {
		newRelAlbums = recs.newReleases.Albums
	}
	mergedAlbums := libhome.MergeAlbums(personalAlbums, append(newRelAlbums, ytmAlbums...), 12)
	recentShelf := libhome.BuildRecentlyPlayed(taste, playlists)
	speed := libhome.BuildSpeedDial(taste, playlists, mergedAlbums, ytmSpeedTracks, ytmSpeedItems, heroRefs, recentShelf.SpeedItems, rng)
	mostPlayed := libhome.BuildMostPlayed(taste)
	forgotten := libhome.BuildForgottenFavorites(taste, ytmForgotten)

	recSeen := make(map[string]bool)
	because := libhome.DedupTrackShelves(recs.because, recSeen, 4)
	moreLike := libhome.DedupTrackShelves(recs.moreLike, recSeen, 4)
	genres := libhome.DedupTrackShelves(recs.genres, recSeen, 4)
	recShelves := libhome.InterleaveShelves(because, moreLike, genres, recs.newReleases)

	var shelves []library.Shelf
	if len(hero.Items) > 0 {
		shelves = append(shelves, hero)
	}
	if len(speed.SpeedItems) > 0 {
		shelves = append(shelves, speed)
	}
	if len(recentShelf.SpeedItems) > 0 {
		shelves = append(shelves, recentShelf)
	}
	if len(mostPlayed.Items) > 0 {
		shelves = append(shelves, mostPlayed)
	}
	if len(mergedAlbums) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "albums", Title: "Albums for you", Layout: "row", Kind: "albums", Albums: mergedAlbums,
		})
	}
	shelves = append(shelves, recShelves...)
	if feed.picks.videos != nil && len(feed.picks.videos.videos) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "videos", Title: "Music videos for you", Layout: "row", Kind: "videos",
			Videos: y.homeVideos(feed.picks.videos.videos, feed.known),
		})
	}
	if len(forgotten.Items) > 0 {
		shelves = append(shelves, forgotten)
	}
	return shelves
}

func asYTMSong(item ytm.MediaItem) (ytm.Song, bool) {
	switch v := item.(type) {
	case *ytm.Song:
		if v == nil || v.ID == "" {
			return ytm.Song{}, false
		}
		return *v, true
	case ytm.Song:
		if v.ID == "" {
			return ytm.Song{}, false
		}
		return v, true
	default:
		return ytm.Song{}, false
	}
}

func asYTMPlaylist(item ytm.MediaItem) (ytm.Playlist, bool) {
	switch v := item.(type) {
	case *ytm.Playlist:
		if v == nil || v.ID == "" {
			return ytm.Playlist{}, false
		}
		return *v, true
	case ytm.Playlist:
		if v.ID == "" {
			return ytm.Playlist{}, false
		}
		return v, true
	default:
		return ytm.Playlist{}, false
	}
}

// mapHomeLayouts keeps direct-feed-only mapping for unit tests of raw FEmusic_home layouts.
func (y *ytmSource) mapHomeLayouts(collected []homeLayoutPage) []library.Shelf {
	feed := y.extractHomeFeedData(collected)

	heroSongs := feed.mixSongs
	if len(feed.mixSongs) > 1 {
		if rem := (len(feed.mixSongs) - 1) % 4; rem != 0 {
			need := 4 - rem
			for _, song := range feed.speedSongs {
				if need == 0 {
					break
				}
				artist := ytmArtists(song.Artists)
				if artist == "" {
					if k, ok := feed.known[ytm.CleanSongID(song.ID)]; ok {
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
	if len(feed.mixSongs) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "mix", Title: "", Layout: "hero", Kind: "tracks", PlayAll: true,
			Items: y.homeTracks(heroSongs, feed.known),
		})
	}
	if speedItems := y.homeSpeedItems(feed.picks.speed, feed.mixSeen, feed.known); len(speedItems) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "speed_dial", Title: "Speed dial", Layout: "speeddial", Kind: "speeddial", PlayAll: true,
			Items:      y.homeTracks(feed.speedSongs, feed.known),
			SpeedItems: speedItems,
		})
	}
	if feed.picks.albums != nil && len(feed.picks.albums.albums) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "albums", Title: "Albums for you", Layout: "row", Kind: "albums",
			Albums: homeAlbums(feed.picks.albums.albums, y.id),
		})
	}
	if feed.picks.videos != nil && len(feed.picks.videos.videos) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "videos", Title: "Music videos for you", Layout: "row", Kind: "videos",
			Videos: y.homeVideos(feed.picks.videos.videos, feed.known),
		})
	}
	if len(feed.forgottenSongs) > 0 {
		shelves = append(shelves, library.Shelf{
			ID: "forgotten", Title: "Forgotten favorites", Layout: "grid2", Kind: "tracks", PlayAll: true,
			Items: y.homeTracks(feed.forgottenSongs, feed.known),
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
		Artists:    ytmArtistRefs(song.Artists),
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
			Artists:      tr.Artists,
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
			Artists:   ytmArtistRefs(pl.Artists),
			Year:      pl.Year,
			ImageURL:  ytmThumb(pl.Thumbnail),
		})
	}
	return out
}

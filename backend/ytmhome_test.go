package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

func homeTestSongs(prefix string, count int) []ytm.MediaItem {
	items := make([]ytm.MediaItem, 0, count)
	for i := 0; i < count; i++ {
		items = append(items, &ytm.Song{
			ID:   prefix + string(rune('a'+i)),
			Name: "Song " + prefix,
		})
	}
	return items
}

func TestMapHomeLayoutsOrderTitlesAndDedup(t *testing.T) {
	// Mix: 12 songs m-a..m-l on a GridAlt carousel.
	mix := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeGridAlt, Title: "Song mixes", Items: homeTestSongs("m", 12)}}
	// Speed dial candidate shares its first track with the mix.
	speedItems := append([]ytm.MediaItem{&ytm.Song{ID: "ma", Name: "dup"}}, homeTestSongs("s", 2)...)
	speed := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, ViewMore: &ytm.PageRef{BrowseID: "FEmusic_listen_again"}, Items: speedItems}}
	albums := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, Items: []ytm.MediaItem{
		&ytm.Playlist{ID: "MPREalbum1", Name: "Album One", Type: ytm.PlaylistTypeAlbum},
		&ytm.Playlist{ID: "MPREalbum2", Name: "Album Two", Type: ytm.PlaylistTypeAlbum},
		&ytm.Playlist{ID: "MPREalbum3", Name: "Album Three", Type: ytm.PlaylistTypeAlbum},
		&ytm.Playlist{ID: "MPREalbum4", Name: "Album Four", Type: ytm.PlaylistTypeAlbum},
	}}}
	videoItems := []ytm.MediaItem{
		&ytm.Song{ID: "v1", Name: "Vid 1", Type: ytm.SongTypeVideo},
		&ytm.Song{ID: "v2", Name: "Vid 2", Type: ytm.SongTypeVideo},
		&ytm.Song{ID: "v3", Name: "Vid 3", Type: ytm.SongTypeVideo},
		&ytm.Song{ID: "s9", Name: "Song", Type: ytm.SongTypeSong},
	}
	videos := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, Items: videoItems}}
	// Forgotten arrives on a continuation page and overlaps the mix once.
	forgottenItems := append([]ytm.MediaItem{&ytm.Song{ID: "mb", Name: "dup"}}, homeTestSongs("f", 2)...)
	forgotten := homeLayoutPage{page: 1, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, ViewMore: &ytm.PageRef{BrowseID: "FEmusic_forgotten_favorites"}, Items: forgottenItems}}

	src := &ytmSource{id: "lib1"}
	shelves := src.mapHomeLayouts([]homeLayoutPage{mix, speed, albums, videos, forgotten})

	wantIDs := []string{"mix", "speed_dial", "albums", "videos", "forgotten"}
	if len(shelves) != len(wantIDs) {
		t.Fatalf("shelves = %+v, want %d shelves %v", shelves, len(wantIDs), wantIDs)
	}
	for i, want := range wantIDs {
		if shelves[i].ID != want {
			t.Fatalf("shelf[%d].ID = %q, want %q (order %+v)", i, shelves[i].ID, want, shelves)
		}
	}
	if shelves[0].Title != "" || shelves[0].Layout != "hero" || !shelves[0].PlayAll {
		t.Fatalf("mix shelf = %+v, want hero layout, no title, PlayAll", shelves[0])
	}
	if shelves[1].Title != "Speed dial" || len(shelves[1].Items) != 2 {
		t.Fatalf("speed shelf = %+v, want Speed dial with mix duplicate dropped (2 items)", shelves[1])
	}
	if shelves[2].Title != "Albums for you" || len(shelves[2].Albums) != 4 || shelves[2].Albums[0].ID != "MPREalbum1" {
		t.Fatalf("albums shelf = %+v, want Albums for you with raw album id", shelves[2])
	}
	if shelves[3].Kind != "videos" || len(shelves[3].Videos) != 3 {
		t.Fatalf("videos shelf = %+v, want 3 videos only", shelves[3])
	}
	if shelves[4].Title != "Forgotten favorites" || len(shelves[4].Items) != 2 {
		t.Fatalf("forgotten shelf = %+v, want Forgotten favorites with mix duplicate dropped (2 items)", shelves[4])
	}
	if got := shelves[0].Items[0].Ref; got != "ytm:lib1:ma" {
		t.Fatalf("mix first ref = %q, want scoped ytm:lib1:ma", got)
	}
}

func TestClassifyHomeLayoutsSkipsQuickPicksForMix(t *testing.T) {
	quick := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{
		Type: ytm.LayoutTypeGridAlt, ViewMore: &ytm.PageRef{BrowseID: "FEmusic_quickpicks"}, Items: homeTestSongs("q", 20),
	}}
	mix := homeLayoutPage{page: 1, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeGridAlt, Items: homeTestSongs("m", 12)}}

	picks := classifyHomeLayouts([]homeLayoutPage{quick, mix})
	if picks.mix == nil || len(picks.mix.songs) != 12 || picks.mix.songs[0].ID != "ma" {
		t.Fatalf("mix pick = %+v, want the second GridAlt (12 songs), not quickpicks", picks.mix)
	}
}

func TestClassifyHomeLayoutsNoForgottenFallback(t *testing.T) {
	first := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, Items: homeTestSongs("a", 3)}}
	second := homeLayoutPage{page: 1, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeRow, Items: homeTestSongs("b", 4)}}

	picks := classifyHomeLayouts([]homeLayoutPage{first, second})
	if picks.forgotten != nil {
		t.Fatalf("forgotten pick = %+v, want nil (no guessed substitute shelf)", picks.forgotten)
	}
}

func TestClassifyHomeLayoutsMixPrefersContinuationShelf(t *testing.T) {
	pageOne := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeGridAlt, Items: homeTestSongs("q", 13)}}
	continuation := homeLayoutPage{page: 1, layout: ytm.MediaItemLayout{Type: ytm.LayoutTypeGridAlt, Items: homeTestSongs("m", 20)}}

	picks := classifyHomeLayouts([]homeLayoutPage{pageOne, continuation})
	if picks.mix == nil || picks.mix.page != 1 || len(picks.mix.songs) != 20 {
		t.Fatalf("mix pick = %+v, want the continuation GridAlt (20 songs), not the page-1 shelf", picks.mix)
	}
}

func TestMapHomeLayoutsSpeedDialFromHeaderlessShelf(t *testing.T) {
	// Speed dial arrives as a titled grid carousel whose lockup songs
	// classify by thumbnail aspect; video-type items still render as tiles.
	speedItems := []ytm.MediaItem{
		&ytm.Song{ID: "sv1", Name: "Speed Video 1", Type: ytm.SongTypeVideo},
		&ytm.Song{ID: "sv2", Name: "Speed Video 2", Type: ytm.SongTypeVideo},
		&ytm.Song{ID: "ss1", Name: "Speed Song", Type: ytm.SongTypeSong},
		&ytm.Playlist{ID: "RDTMAKmix1", Name: "Replay Mix", Type: ytm.PlaylistTypeRadio},
	}
	speed := homeLayoutPage{page: 0, layout: ytm.MediaItemLayout{
		Type: ytm.LayoutTypeGridCarousel, HasHeader: true, Title: "Speed dial", Items: speedItems,
	}}
	mix := homeLayoutPage{page: 1, layout: ytm.MediaItemLayout{
		Type: ytm.LayoutTypeGridAlt, HasHeader: true, NumItemsPerColumn: 4, Items: homeTestSongs("m", 20),
	}}

	src := &ytmSource{id: "lib1"}
	shelves := src.mapHomeLayouts([]homeLayoutPage{speed, mix})

	if len(shelves) != 2 {
		t.Fatalf("shelves = %+v, want mix and speed_dial only", shelves)
	}
	if shelves[0].ID != "mix" || shelves[0].Layout != "hero" || len(shelves[0].Items) != 20 {
		t.Fatalf("mix shelf = %+v, want hero with 20 items", shelves[0])
	}
	if shelves[1].ID != "speed_dial" || shelves[1].Title != "Speed dial" || shelves[1].Layout != "speeddial" || shelves[1].Kind != "speeddial" || len(shelves[1].Items) != 3 || len(shelves[1].SpeedItems) != 4 {
		t.Fatalf("speed shelf = %+v, want Speed dial speeddial with 3 track items and 4 speed tiles", shelves[1])
	}
	if shelves[1].SpeedItems[3].Playlist == nil || shelves[1].SpeedItems[3].Playlist.ID != "RDTMAKmix1" {
		t.Fatalf("speed tile 3 = %+v, want Replay Mix playlist tile", shelves[1].SpeedItems[3])
	}
}

func TestHomeTrackSeedsIndexForQueueRows(t *testing.T) {
	svc := &PlayerService{ytm: newYTMIndex()}
	src := &ytmSource{id: "lib1", svc: svc}
	tr := src.homeTrack(ytm.Song{
		ID:         "vid9",
		Name:       "Song Nine",
		Artists:    []ytm.Artist{{Name: "Sān-Z - Topic", ID: "UC1"}},
		Thumbnail:  ytm.NewThumbnailProviderFromURL("https://example.com/cover.jpg"),
		DurationMs: 180000,
	}, nil)
	got, ok := svc.ytm.lookup(tr.Ref)
	if !ok || got.Title != "Song Nine" || got.ArtistID != "UC1" || got.ThumbnailURL == "" || got.coverID() == "" {
		t.Fatalf("seeded index entry = %+v (ok=%v), want title/artist/thumbnail for queue rows", got, ok)
	}
}

func TestYTMGenresLookupAndTileMatching(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/itunes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"artistName": "Other", "primaryGenreName": "Pop"},
					{"artistName": "NMIXX", "primaryGenreName": "K-Pop"},
				},
			})
		case "/browse":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"contents": map[string]any{
					"singleColumnBrowseResultsRenderer": map[string]any{
						"tabs": []map[string]any{{
							"tabRenderer": map[string]any{
								"content": map[string]any{
									"sectionListRenderer": map[string]any{
										"contents": []map[string]any{
											{
												"gridRenderer": map[string]any{
													"items": []map[string]any{
														{"musicNavigationButtonRenderer": map[string]any{
															"buttonText":   map[string]any{"runs": []map[string]any{{"text": "Workout"}}},
															"clickCommand": map[string]any{"browseEndpoint": map[string]any{"browseId": "FEmusic_mood", "params": "m1"}},
														}},
													},
												},
											},
											{
												"gridRenderer": map[string]any{
													"items": []map[string]any{
														{"musicNavigationButtonRenderer": map[string]any{
															"buttonText":   map[string]any{"runs": []map[string]any{{"text": "Pop"}}},
															"clickCommand": map[string]any{"browseEndpoint": map[string]any{"browseId": "FEmusic_genre", "params": "g_pop"}},
														}},
														{"musicNavigationButtonRenderer": map[string]any{
															"buttonText":   map[string]any{"runs": []map[string]any{{"text": "K-Pop"}}},
															"clickCommand": map[string]any{"browseEndpoint": map[string]any{"browseId": "FEmusic_genre", "params": "g_kpop"}},
														}},
													},
												},
											},
										},
									},
								},
							},
						}},
					},
				},
			})
		}
	}))
	defer srv.Close()

	cache := newYTMGenreCache()
	genre := cache.lookupArtistGenre(context.Background(), srv.Client(), srv.URL+"/itunes", "NMIXX")
	if genre != "K-Pop" {
		t.Fatalf("lookupArtistGenre = %q, want K-Pop", genre)
	}
	tiles := cache.getTiles(context.Background(), srv.Client(), srv.URL)
	if len(tiles) != 2 {
		t.Fatalf("getTiles = %+v, want 2 genre tiles (not mood grid)", tiles)
	}
	idx, ok := matchYTMGenreTile(genre, tiles)
	if !ok || tiles[idx].Title != "K-Pop" {
		t.Fatalf("matchYTMGenreTile = (%d, %v), want K-Pop", idx, ok)
	}
}

func TestYTMHomeHistoryFirstMergeAndTasteRows(t *testing.T) {
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	lib, err := store.AddLibrary(library.Library{ID: "ytm_acc", Kind: library.KindYTM, Name: "YTM"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tid, err := store.UpsertRemoteTrack(lib.ID, library.KindYTM, sqlite.TrackRow{
		NativeID: "hist1", Title: "Played Track", Artist: "FavArtist", ArtistID: "UCfav1",
		Album: "Fav LP", DurationMs: 200_000, ThumbnailURL: "https://covers/hist1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordPlay(sqlite.PlayEvent{
		TrackID: tid, LibraryID: lib.ID, Ref: "ytm:ytm_acc:hist1",
		Title: "Played Track", Artist: "FavArtist", Album: "Fav LP",
		StartedAt: now.Add(-10 * time.Minute).Unix(), PlayedMs: 120_000, Completed: true,
	}); err != nil {
		t.Fatal(err)
	}

	makeSongs := func(prefix string, count int, artist string) []ytm.MediaItem {
		items := make([]ytm.MediaItem, 0, count)
		for i := 0; i < count; i++ {
			items = append(items, &ytm.Song{
				ID:      fmt.Sprintf("%s%d", prefix, i),
				Name:    fmt.Sprintf("%s %d", prefix, i),
				Artists: []ytm.Artist{{Name: fmt.Sprintf("%s%d", artist, i), ID: fmt.Sprintf("UC%s%d", artist, i)}},
			})
		}
		return items
	}

	svc := &PlayerService{ctx: context.Background(), ytm: newYTMIndex(), libStore: store}
	src := newYTMSource(svc, store, lib.ID)
	src.homeDeps = &ytmHomeDeps{
		getBrowsePage: func(_ context.Context, browseID string, _ *string, _ *string, _ bool) (*ytm.FeedLoadResult, error) {
			if browseID == "FEmusic_home" {
				return &ytm.FeedLoadResult{
					Layouts: []ytm.MediaItemLayout{
						{Type: ytm.LayoutTypeGridCarousel, HasHeader: true, Title: "Speed dial", Items: makeSongs("sp", 6, "FeedArtist")},
						{Type: ytm.LayoutTypeGridAlt, HasHeader: true, NumItemsPerColumn: 4, Items: makeSongs("mx", 20, "MixArtist")},
						{Type: ytm.LayoutTypeRow, Items: []ytm.MediaItem{
							&ytm.Playlist{ID: "MPREfeed1", Name: "Feed LP 1", Type: ytm.PlaylistTypeAlbum},
							&ytm.Playlist{ID: "MPREfeed2", Name: "Feed LP 2", Type: ytm.PlaylistTypeAlbum},
							&ytm.Playlist{ID: "MPREfeed3", Name: "Feed LP 3", Type: ytm.PlaylistTypeAlbum},
							&ytm.Playlist{ID: "MPREfeed4", Name: "Feed LP 4", Type: ytm.PlaylistTypeAlbum},
						}},
					},
				}, nil
			}
			// Genre browse row.
			return &ytm.FeedLoadResult{
				Layouts: []ytm.MediaItemLayout{{Items: makeSongs("gn", 6, "GenreBand")}},
			}, nil
		},
		getSongRelated: func(_ context.Context, _ string) ([]ytm.RelatedGroup, error) {
			return []ytm.RelatedGroup{{Title: "You might also like", Items: makeSongs("rel", 6, "RelArtist")}}, nil
		},
		loadArtist: func(_ context.Context, id string) (*ytm.Artist, error) {
			return &ytm.Artist{
				ID:   id,
				Name: "FavArtist",
				Layouts: []ytm.ArtistLayout{{
					Title: "Albums",
					Items: []ytm.MediaItem{
						&ytm.Playlist{ID: "MPREnew1", Name: "Fresh Release 1", Year: now.Year(), Type: ytm.PlaylistTypeAlbum},
						&ytm.Playlist{ID: "MPREnew2", Name: "Fresh Release 2", Year: now.Year() - 1, Type: ytm.PlaylistTypeAlbum},
					},
				}},
			}, nil
		},
		getArtistRadio: func(_ context.Context, _ string) (*ytm.Playlist, error) {
			var songs []ytm.Song
			for i := 0; i < 6; i++ {
				songs = append(songs, ytm.Song{
					ID:      fmt.Sprintf("rad%d", i),
					Name:    fmt.Sprintf("Radio %d", i),
					Artists: []ytm.Artist{{Name: fmt.Sprintf("Peer%d", i), ID: fmt.Sprintf("UCpeer%d", i)}},
				})
			}
			return &ytm.Playlist{ID: "RARTUCfav1", Items: songs}, nil
		},
		getGenreTiles: func(context.Context) []ytmGenreTile {
			return []ytmGenreTile{{Title: "Electronic", BrowseID: "FEmusic_genre", Params: "elec"}}
		},
		lookupGenre: func(_ context.Context, artist string) string {
			if artist == "FavArtist" {
				return "Electronic"
			}
			return ""
		},
	}

	page, err := src.homePage(context.Background(), 9)
	if err != nil {
		t.Fatalf("homePage: %v", err)
	}
	byID := make(map[string]library.Shelf)
	for _, s := range page.Shelves {
		byID[s.ID] = s
	}

	hero, ok := byID["mix"]
	if !ok || len(hero.Items) != 21 || hero.Items[0].Ref != "ytm:ytm_acc:hist1" {
		t.Fatalf("hero = %+v, want 21 items led by played track ytm:ytm_acc:hist1", hero)
	}
	speed, ok := byID["speed_dial"]
	if !ok {
		t.Fatalf("missing speed_dial shelf")
	}
	recent, ok := byID["recently_played"]
	if !ok {
		t.Fatalf("missing recently_played shelf")
	}
	recentRefs := make(map[string]bool)
	recentAlbs := make(map[string]bool)
	recentPls := make(map[string]bool)
	for _, item := range recent.SpeedItems {
		switch {
		case item.Track != nil:
			recentRefs[item.Track.Ref] = true
		case item.Album != nil:
			recentAlbs[item.Album.ID] = true
		case item.Playlist != nil:
			recentPls[item.Playlist.ID] = true
		}
	}
	for _, item := range speed.SpeedItems {
		switch {
		case item.Track != nil && recentRefs[item.Track.Ref]:
			t.Fatalf("speed_dial duplicated recently_played track %q", item.Track.Ref)
		case item.Album != nil && recentAlbs[item.Album.ID]:
			t.Fatalf("speed_dial duplicated recently_played album %q", item.Album.ID)
		case item.Playlist != nil && recentPls[item.Playlist.ID]:
			t.Fatalf("speed_dial duplicated recently_played playlist %q", item.Playlist.ID)
		}
	}
	if mp, ok := byID["most_played"]; !ok || !mp.Ranked || len(mp.Items) != 1 {
		t.Fatalf("most_played = %+v, want ranked shelf", mp)
	}
	if albs, ok := byID["albums"]; !ok || len(albs.Albums) == 0 || albs.Albums[0].Name != "Fav LP" {
		t.Fatalf("albums = %+v, want personal Fav LP leading Albums for you", albs)
	}
	if _, ok := byID["because_0"]; !ok {
		t.Fatalf("missing Because you like shelf")
	}
	if _, ok := byID["more_like_0"]; !ok {
		t.Fatalf("missing More like shelf")
	}
	if _, ok := byID["genre_0"]; !ok {
		t.Fatalf("missing Because you listen to genre shelf")
	}
	if nr, ok := byID["new_from_artists"]; !ok || len(nr.Albums) != 2 {
		t.Fatalf("new_from_artists = %+v, want 2 fresh albums", nr)
	}
}

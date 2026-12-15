package backend

import (
	"testing"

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
	if tr.Artist != "Sān-Z" {
		t.Fatalf("track artist = %q, want %q", tr.Artist, "Sān-Z")
	}
	got, ok := svc.ytm.lookup(tr.Ref)
	if !ok || got.Title != "Song Nine" || got.Artist != "Sān-Z" || got.ArtistID != "UC1" || got.ThumbnailURL == "" || got.coverID() == "" {
		t.Fatalf("seeded index entry = %+v (ok=%v), want title/artist/thumbnail for queue rows", got, ok)
	}
}

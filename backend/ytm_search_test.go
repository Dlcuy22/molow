package backend

import (
	"context"
	"errors"
	"sync"
	"testing"

	ytm "github.com/dlcuy22/ytm-go"
)

func TestParseYouTubeURL(t *testing.T) {
	cases := []struct {
		in       string
		video    string
		playlist string
		album    string
		artist   string
	}{
		{in: "https://music.youtube.com/watch?v=J7p4bzqLvCw&si=abc", video: "J7p4bzqLvCw"},
		{in: "https://www.youtube.com/watch?v=J7p4bzqLvCw&list=PL1234567890", video: "J7p4bzqLvCw", playlist: "PL1234567890"},
		{in: "https://youtu.be/J7p4bzqLvCw?t=12", video: "J7p4bzqLvCw"},
		{in: "https://youtube.com/shorts/J7p4bzqLvCw", video: "J7p4bzqLvCw"},
		{in: "https://music.youtube.com/playlist?list=PLabcdef12345", playlist: "PLabcdef12345"},
		{in: "https://music.youtube.com/browse/VLPLabcdef12345", playlist: "PLabcdef12345"},
		{in: "https://music.youtube.com/browse/MPREb_abc123", album: "MPREb_abc123"},
		{in: "https://music.youtube.com/channel/UClYV6hHlupm_S_ObS1W-DYw", artist: "UClYV6hHlupm_S_ObS1W-DYw"},
		{in: "PLabcdef12345", playlist: "PLabcdef12345"},
		{in: "MPREb_abc123", album: "MPREb_abc123"},
		{in: "blinding lights"},
		{in: "https://example.com/watch?v=J7p4bzqLvCw"},
	}

	for _, tc := range cases {
		got := parseYouTubeURL(tc.in)
		if got.VideoID != tc.video || got.PlaylistID != tc.playlist || got.AlbumID != tc.album || got.ArtistID != tc.artist {
			t.Errorf("parseYouTubeURL(%q) = %+v, want video=%q playlist=%q album=%q artist=%q",
				tc.in, got, tc.video, tc.playlist, tc.album, tc.artist)
		}
	}
}

func TestSearchYTMPageAllAndFilters(t *testing.T) {
	svc := newPlayerService()
	var (
		mu         sync.Mutex
		seenParams []string
	)
	svc.ytmProv.search = func(_ context.Context, query, params string, _ bool) (*ytm.SearchResults, error) {
		mu.Lock()
		seenParams = append(seenParams, params)
		mu.Unlock()
		switch params {
		case "":
			return &ytm.SearchResults{
				SuggestedCorrection: "tuyu",
				Categories: []ytm.SearchCategory{
					{
						Layout: ytm.MediaItemLayout{
							Title: "Top result",
							Items: []ytm.MediaItem{
								&ytm.Artist{ID: "UCtuyu", Name: "TUYU", SubscriberCount: 1_200_000},
							},
						},
					},
					{
						Layout: ytm.MediaItemLayout{
							Title: "Albums",
							Items: []ytm.MediaItem{
								&ytm.Playlist{ID: "MPREb_1", Name: "I'll put you in misery", Type: ytm.PlaylistTypeAlbum, Year: 2021},
							},
						},
					},
				},
			}, nil
		case ytmFilterSongs:
			return &ytm.SearchResults{
				Categories: []ytm.SearchCategory{
					{
						Continuation: "next-songs-tok",
						Layout: ytm.MediaItemLayout{
							Title: "Songs",
							Items: []ytm.MediaItem{
								&ytm.Song{
									ID:         "song1",
									Name:       "Compared Child",
									Artists:    []ytm.Artist{{ID: "UCtuyu", Name: "TUYU"}},
									Album:      &ytm.Playlist{Name: "It's Raining After All"},
									DurationMs: 214000,
								},
							},
						},
					},
				},
			}, nil
		case ytmFilterFeaturedPlaylists:
			return &ytm.SearchResults{
				Categories: []ytm.SearchCategory{
					{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
						&ytm.Playlist{ID: "PLfeat", Name: "Featured TUYU", ItemCount: 12},
					}}},
				},
			}, nil
		case ytmFilterCommunityPlaylists:
			return &ytm.SearchResults{
				Categories: []ytm.SearchCategory{
					{
						Continuation: "next-pl-tok",
						Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
							&ytm.Playlist{ID: "PLfeat", Name: "Featured TUYU", ItemCount: 12},
							&ytm.Playlist{ID: "PLcomm", Name: "Community TUYU", ItemCount: 25},
						}},
					},
				},
			}, nil
		default:
			return &ytm.SearchResults{}, nil
		}
	}

	allRes, err := svc.SearchYTMPage("tyu", "all")
	if err != nil {
		t.Fatalf("SearchYTMPage(all): %v", err)
	}
	if allRes.SuggestedCorrection != "tuyu" {
		t.Fatalf("SuggestedCorrection = %q, want tuyu", allRes.SuggestedCorrection)
	}
	if allRes.TopResult == nil || allRes.TopResult.ID != "UCtuyu" || allRes.TopResult.Kind != "Artist" {
		t.Fatalf("TopResult = %+v, want Artist UCtuyu", allRes.TopResult)
	}
	if len(allRes.Sections) != 2 || allRes.Sections[0].Kind != "songs" || allRes.Sections[1].Kind != "albums" {
		t.Fatalf("Sections = %+v, want songs then albums", allRes.Sections)
	}

	songsRes, err := svc.SearchYTMPage("tuyu", "songs")
	if err != nil {
		t.Fatalf("SearchYTMPage(songs): %v", err)
	}
	if len(songsRes.Items) != 1 || songsRes.Items[0].ID != "song1" || songsRes.Continuation != "next-songs-tok" {
		t.Fatalf("songsRes = %+v", songsRes)
	}

	plRes, err := svc.SearchYTMPage("tuyu", "playlists")
	if err != nil {
		t.Fatalf("SearchYTMPage(playlists): %v", err)
	}
	if len(plRes.Items) != 2 || plRes.Items[0].ID != "PLfeat" || plRes.Items[1].ID != "PLcomm" || plRes.Continuation != "next-pl-tok" {
		t.Fatalf("plRes = %+v", plRes)
	}
	if len(seenParams) < 5 {
		t.Fatalf("expected search calls for all, songs, playlists; saw %v", seenParams)
	}
}

func TestSearchYTMPageHydratesNamelessTopArtistCard(t *testing.T) {
	svc := newPlayerService()
	svc.ytmProv.search = func(_ context.Context, _ string, params string, _ bool) (*ytm.SearchResults, error) {
		if params != "" {
			return &ytm.SearchResults{}, nil
		}
		return &ytm.SearchResults{
			Categories: []ytm.SearchCategory{
				{
					Layout: ytm.MediaItemLayout{
						Title: "Top result",
						Items: []ytm.MediaItem{
							&ytm.Artist{ID: "UCtuyu", Name: ""},
						},
					},
				},
			},
		}, nil
	}
	svc.ytmProv.loadArtist = func(_ context.Context, id string) (*ytm.Artist, error) {
		return &ytm.Artist{
			ID:              id,
			Name:            "TUYU",
			SubscriberCount: 1_400_000,
			Thumbnail:       ytm.NewThumbnailProviderFromURL("https://example.test/tuyu.jpg"),
		}, nil
	}

	res, err := svc.SearchYTMPage("tuyu", "all")
	if err != nil {
		t.Fatalf("SearchYTMPage: %v", err)
	}
	if res.TopResult == nil || res.TopResult.Title != "TUYU" || res.TopResult.Subtitle != "1.40M subscribers" {
		t.Fatalf("TopResult = %+v, want hydrated TUYU", res.TopResult)
	}
}

func TestSearchYTMPageDirectURLResolution(t *testing.T) {
	svc := newPlayerService()
	svc.ytmProv.search = func(context.Context, string, string, bool) (*ytm.SearchResults, error) {
		t.Fatal("text search must not run for a direct YouTube URL")
		return nil, nil
	}
	svc.ytmProv.loadSong = func(_ context.Context, id string) (*ytm.Song, error) {
		return &ytm.Song{
			ID:         id,
			Name:       "Direct Song",
			Artists:    []ytm.Artist{{ID: "UC1", Name: "Direct Artist"}},
			DurationMs: 185000,
		}, nil
	}
	svc.ytmProv.loadPlaylist = func(_ context.Context, id string, _ *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		return &ytm.Playlist{
			ID:        id,
			Name:      "Direct Playlist",
			ItemCount: 2,
			Items: []ytm.Song{
				{ID: "vidA", Name: "Track A", DurationMs: 100000},
			},
		}, nil
	}

	res, err := svc.SearchYTMPage("https://music.youtube.com/watch?v=J7p4bzqLvCw&list=PL1234567890", "all")
	if err != nil {
		t.Fatalf("SearchYTMPage(url): %v", err)
	}
	if !res.DirectURL {
		t.Fatal("DirectURL = false, want true")
	}
	if res.TopResult == nil || res.TopResult.ID != "J7p4bzqLvCw" || res.TopResult.Title != "Direct Song" {
		t.Fatalf("TopResult = %+v", res.TopResult)
	}
	if len(res.Items) != 1 || res.Items[0].Kind != "Playlist" || res.Items[0].ID != "PL1234567890" {
		t.Fatalf("Items = %+v", res.Items)
	}

	svc.ytmProv.loadSong = func(context.Context, string) (*ytm.Song, error) {
		return nil, errors.New("video unavailable")
	}
	if _, err := svc.SearchYTMPage("https://youtu.be/J7p4bzqLvCw", "all"); err == nil {
		t.Fatal("expected error for broken YouTube link")
	}
}

func TestSearchYTMPageMoreAndSuggestions(t *testing.T) {
	svc := newPlayerService()
	svc.ytmProv.searchContinuation = func(_ context.Context, tok string) ([]ytm.MediaItem, string, error) {
		if tok != "tok1" {
			t.Fatalf("token = %q, want tok1", tok)
		}
		return []ytm.MediaItem{
			&ytm.Song{ID: "s2", Name: "Page Two Song", DurationMs: 120000},
		}, "tok2", nil
	}
	svc.ytmProv.searchSuggestions = func(_ context.Context, q string) ([]ytm.SearchSuggestion, error) {
		return []ytm.SearchSuggestion{
			{Query: q},
			{Query: "tuyu compared child"},
			{Query: "TUYU Compared Child"},
			{Query: "tuyu raining"},
		}, nil
	}

	more, err := svc.SearchYTMPageMore("songs", "tok1")
	if err != nil {
		t.Fatalf("SearchYTMPageMore: %v", err)
	}
	if len(more.Items) != 1 || more.Items[0].ID != "s2" || more.Continuation != "tok2" {
		t.Fatalf("more = %+v", more)
	}

	sugs, err := svc.YTMSearchSuggestions("tuyu")
	if err != nil {
		t.Fatalf("YTMSearchSuggestions: %v", err)
	}
	if len(sugs) != 2 || sugs[0] != "tuyu compared child" || sugs[1] != "tuyu raining" {
		t.Fatalf("suggestions = %v", sugs)
	}

	urlSugs, err := svc.YTMSearchSuggestions("https://youtu.be/J7p4bzqLvCw")
	if err != nil || len(urlSugs) != 0 {
		t.Fatalf("URL suggestions = %v, err=%v; want empty", urlSugs, err)
	}
}

func TestSessionStateSearchHistoryPerLibrary(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	svc := newPlayerService()
	svc.state = defaultSessionState()

	if err := svc.SetSearchHistory("ytm:1", []string{"  tuyu ", "TUYU", "yoasobi", ""}); err != nil {
		t.Fatalf("SetSearchHistory(ytm:1): %v", err)
	}
	if err := svc.SetSearchHistory("local:1", []string{"nujabes"}); err != nil {
		t.Fatalf("SetSearchHistory(local:1): %v", err)
	}

	reloaded := loadSessionState(quietLog)
	ytmHist := reloaded.SearchHistory["ytm:1"]
	if len(ytmHist) != 2 || ytmHist[0] != "tuyu" || ytmHist[1] != "yoasobi" {
		t.Fatalf("ytm:1 history = %v, want [tuyu yoasobi]", ytmHist)
	}
	localHist := reloaded.SearchHistory["local:1"]
	if len(localHist) != 1 || localHist[0] != "nujabes" {
		t.Fatalf("local:1 history = %v, want [nujabes]", localHist)
	}

	svc.pruneSearchHistory("ytm:1")
	afterPrune := loadSessionState(quietLog)
	if _, exists := afterPrune.SearchHistory["ytm:1"]; exists {
		t.Fatalf("ytm:1 history still present after prune: %v", afterPrune.SearchHistory)
	}
	if len(afterPrune.SearchHistory["local:1"]) != 1 {
		t.Fatalf("local:1 history lost after pruning ytm:1: %v", afterPrune.SearchHistory)
	}
}

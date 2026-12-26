package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	ytm "github.com/dlcuy22/ytm-go"
)

func TestFoldMatchStripsBracketedTags(t *testing.T) {
	if got := foldMatch("Blinding Lights (Official Music Video) [4K]"); got != "blinding lights" {
		t.Fatalf("foldMatch = %q, want %q", got, "blinding lights")
	}
}

func TestFindMusicVideoCandidatePrefersOfficial(t *testing.T) {
	candidates := []musicVideoCandidate{
		{id: "ugc1", title: "Song (Official Music Video)", artists: []string{"Artist"}, musicVideoType: "MUSIC_VIDEO_TYPE_UGC"},
		{id: "omv1", title: "Song", artists: []string{"Artist"}, musicVideoType: "MUSIC_VIDEO_TYPE_OMV"},
		{id: "live1", title: "Song (Live)", artists: []string{"Artist"}, musicVideoType: "MUSIC_VIDEO_TYPE_UGC"},
	}
	found := findMusicVideoCandidate(candidates, "Song", "Artist")
	if found == nil || found.id != "omv1" {
		t.Fatalf("found = %+v, want omv1", found)
	}
}

func TestFindMusicVideoCandidateFallsBackToFirstMatch(t *testing.T) {
	candidates := []musicVideoCandidate{
		{id: "live1", title: "Song (Live)", artists: []string{"Artist"}, musicVideoType: "MUSIC_VIDEO_TYPE_UGC"},
		{id: "other1", title: "Different Tune", artists: []string{"Artist"}, musicVideoType: "MUSIC_VIDEO_TYPE_OMV"},
	}
	found := findMusicVideoCandidate(candidates, "Song", "Artist")
	if found == nil || found.id != "live1" {
		t.Fatalf("found = %+v, want live1", found)
	}
}

func TestFindMusicVideoCandidateMatchesFoldedCredits(t *testing.T) {
	candidates := []musicVideoCandidate{
		{id: "v1", title: "song", artists: []string{"A & B"}, musicVideoType: "MUSIC_VIDEO_TYPE_UGC"},
	}
	found := findMusicVideoCandidate(candidates, "Song (Official Music Video)", "A feat. B")
	if found == nil || found.id != "v1" {
		t.Fatalf("found = %+v, want v1", found)
	}
	if got := findMusicVideoCandidate(candidates, "Song", "Someone Else"); got != nil {
		t.Fatalf("wrong-artist match = %+v, want nil", got)
	}
}

func TestResolveMusicVideoSearchesVideosAndPrefersOfficial(t *testing.T) {
	svc := newPlayerService()
	var gotQuery string
	svc.ytmProv.search = func(_ context.Context, query, params string, _ bool) (*ytm.SearchResults, error) {
		gotQuery = query
		if params != musicVideoSearchParams {
			t.Fatalf("search params = %q, want the videos filter %q", params, musicVideoSearchParams)
		}
		return &ytm.SearchResults{Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Song{ID: "ugc1", Name: "My Song (Official Music Video)", Artists: []ytm.Artist{{Name: "My Artist"}}, Type: ytm.SongTypeVideo, MusicVideoType: "MUSIC_VIDEO_TYPE_UGC"},
				&ytm.Song{ID: "omv1", Name: "My Song", Artists: []ytm.Artist{{Name: "My Artist"}}, Type: ytm.SongTypeVideo, MusicVideoType: "MUSIC_VIDEO_TYPE_OMV"},
				&ytm.Song{ID: "song1", Name: "My Song", Artists: []ytm.Artist{{Name: "My Artist"}}, Type: ytm.SongTypeSong, MusicVideoType: "MUSIC_VIDEO_TYPE_ATV"},
			}}},
		}}, nil
	}

	if got := svc.resolveMusicVideo(context.Background(), "My Song", "My Artist"); got != "omv1" {
		t.Fatalf("resolveMusicVideo = %q, want omv1", got)
	}
	if gotQuery != "My Song My Artist" {
		t.Fatalf("query = %q, want title and artist", gotQuery)
	}
	if got := svc.resolveMusicVideo(context.Background(), "My Song", "Wrong Artist"); got != "" {
		t.Fatalf("wrong-artist resolve = %q, want empty", got)
	}
}

func TestResolveMusicVideoSkipsSelfAndStaticATV(t *testing.T) {
	svc := newPlayerService()
	svc.ytmProv.search = func(_ context.Context, _, _ string, _ bool) (*ytm.SearchResults, error) {
		return &ytm.SearchResults{Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				// Same videoID as playing track (static Art Track resurfacing in search).
				&ytm.Song{
					ID:             "nlrtXy7_Ros",
					Name:           "Dämonisch",
					Artists:        []ytm.Artist{{ID: "UCtuyu", Name: "TUYU"}},
					Type:           ytm.SongTypeVideo,
					MusicVideoType: "MUSIC_VIDEO_TYPE_OMV",
				},
				// Different ID but explicitly tagged ATV even with SongTypeVideo.
				&ytm.Song{
					ID:             "atvCopy1234",
					Name:           "Dämonisch",
					Artists:        []ytm.Artist{{ID: "UCtuyu", Name: "TUYU"}},
					Type:           ytm.SongTypeVideo,
					MusicVideoType: "MUSIC_VIDEO_TYPE_ATV",
				},
				// Real MV.
				&ytm.Song{
					ID:             "realMV12345",
					Name:           "Dämonisch (Official Music Video)",
					Artists:        []ytm.Artist{{ID: "UCtuyu", Name: "TUYU"}},
					Type:           ytm.SongTypeVideo,
					MusicVideoType: "MUSIC_VIDEO_TYPE_OMV",
				},
			}}},
		}}, nil
	}

	got := svc.resolveMusicVideoForQuery(context.Background(), musicVideoQuery{
		videoID:  "nlrtXy7_Ros",
		title:    "Dämonisch",
		artist:   "TUYU",
		artistID: "UCtuyu",
	})
	if got != "realMV12345" {
		t.Fatalf("resolveMusicVideoForQuery = %q, want realMV12345", got)
	}
}

func TestFindMusicVideoCandidatePrefersArtistChannelAndRejectsLyrics(t *testing.T) {
	candidates := []musicVideoCandidate{
		{
			id:             "lyric1",
			title:          "Malcolm Todd - Earrings (Lyrics)",
			artists:        []string{"Malcolm Todd"},
			artistIDs:      []string{"UClatinhype"},
			musicVideoType: "MUSIC_VIDEO_TYPE_UGC",
			durationMs:     152_000,
			order:          0,
		},
		{
			id:             "reupload1",
			title:          "Malcolm Todd - Earrings",
			artists:        []string{"Malcolm Todd"},
			artistIDs:      []string{"UClatinhype"},
			musicVideoType: "MUSIC_VIDEO_TYPE_UGC",
			durationMs:     152_000,
			order:          1,
		},
		{
			id:             "officialVis1",
			title:          "Malcolm Todd - Earrings (Official Visualizer)",
			artists:        []string{"Malcolm Todd"},
			artistIDs:      []string{"UCmalcolmtodd"},
			musicVideoType: "MUSIC_VIDEO_TYPE_UGC",
			durationMs:     152_000,
			order:          2,
		},
	}

	found := findMusicVideoCandidateForQuery(candidates, musicVideoQuery{
		videoID:    "BI9HQCzpDgQ",
		title:      "Earrings",
		artist:     "Malcolm Todd",
		artistID:   "UCmalcolmtodd",
		durationMs: 152_000,
	})
	if found == nil || found.id != "officialVis1" {
		t.Fatalf("found = %+v, want officialVis1", found)
	}

	// Lyric-only candidate must not be selected when the song title does not ask for lyrics.
	onlyLyrics := findMusicVideoCandidateForQuery(candidates[:1], musicVideoQuery{
		videoID:  "BI9HQCzpDgQ",
		title:    "Earrings",
		artist:   "Malcolm Todd",
		artistID: "UCmalcolmtodd",
	})
	if onlyLyrics != nil {
		t.Fatalf("onlyLyrics = %+v, want nil", onlyLyrics)
	}
}

func TestFindMusicVideoCandidateMatchesDoubleTitlesAndCrossScriptOAC(t *testing.T) {
	candidates := []musicVideoCandidate{
		{
			id:             "olWvy0PiLfA",
			title:          "ツユ - くらべられっ子 MV",
			artists:        []string{"ツユ"},
			artistIDs:      []string{"UCB2tP2QfRG7hTra0KTOtTBg"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     217_000,
			order:          0,
		},
		{
			id:             "4TmzJzGXbB4",
			title:          "ツユ - くらべられっ子 (TUYU Remix) MV",
			artists:        []string{"ツユ"},
			artistIDs:      []string{"UCB2tP2QfRG7hTra0KTOtTBg"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     217_000,
			order:          1,
		},
		{
			id:             "q0JspIJmFO4",
			title:          "Compared Child (TUYU) English Cover",
			artists:        []string{"rachie"},
			artistIDs:      []string{"UCRbsmnDTHD9"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     216_000,
			order:          2,
		},
	}

	found, score := findMusicVideoCandidateScored(candidates, musicVideoQuery{
		videoID:    "YvBhUmyk3I0",
		title:      "くらべられっ子 - Compared Child",
		artist:     "TUYU",
		artistID:   "UCZkClY03Vnv-X9qMnEHzxHQ",
		durationMs: 215_000,
	})
	if found == nil || found.id != "olWvy0PiLfA" {
		t.Fatalf("found = %+v, want olWvy0PiLfA", found)
	}
	if musicVideoConfidence(score) != "high" {
		t.Fatalf("score = %d (%s), want high", score, musicVideoConfidence(score))
	}

	underKids := []musicVideoCandidate{
		{
			id:             "TBoBfT-_sfM",
			title:          "TUYU - Under Kids MV",
			artists:        []string{"ツユ"},
			artistIDs:      []string{"UCB2tP2QfRG7hTra0KTOtTBg"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     207_000,
			order:          0,
		},
	}
	found2, score2 := findMusicVideoCandidateScored(underKids, musicVideoQuery{
		videoID:    "nFNA6UbjdCA",
		title:      "アンダーキッズ - Under Kids",
		artist:     "TUYU",
		artistID:   "UCZkClY03Vnv-X9qMnEHzxHQ",
		durationMs: 205_000,
	})
	if found2 == nil || found2.id != "TBoBfT-_sfM" {
		t.Fatalf("found2 = %+v, want TBoBfT-_sfM", found2)
	}
	if musicVideoConfidence(score2) != "high" {
		t.Fatalf("score2 = %d (%s), want high", score2, musicVideoConfidence(score2))
	}
}

func TestFindMusicVideoCandidatePrefersOfficialLyricOverLiveAndBlocksFanLyrics(t *testing.T) {
	candidates := []musicVideoCandidate{
		{
			id:             "0x-g7hOYgco",
			title:          "Tarot - .Feast | Lirik Lagu",
			artists:        []string{"Indolirik"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: false,
			durationMs:     290_000,
			order:          0,
		},
		{
			id:             "w8pjAV8u2OE",
			title:          ".Feast - Tarot (Official Lyric Video)",
			artists:        []string{".Feast"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     307_000,
			order:          1,
		},
		{
			id:             "wSvTE3VhDLA",
			title:          ".Feast & Company - Tarot (Live at Doeta Festival)",
			artists:        []string{".Feast"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: false,
			durationMs:     620_000,
			order:          5,
		},
	}

	found, score := findMusicVideoCandidateScored(candidates, musicVideoQuery{
		videoID:    "iLOq3u5LH0U",
		title:      "Tarot",
		artist:     ".Feast",
		durationMs: 289_000,
	})
	if found == nil || found.id != "w8pjAV8u2OE" {
		t.Fatalf("found = %+v, want w8pjAV8u2OE", found)
	}
	if musicVideoConfidence(score) != "high" {
		t.Fatalf("score = %d (%s), want high", score, musicVideoConfidence(score))
	}

	// Negative-scoring live clip alone must be rejected.
	onlyBadLive, _ := findMusicVideoCandidateScored(candidates[2:], musicVideoQuery{
		videoID:    "iLOq3u5LH0U",
		title:      "Tarot",
		artist:     ".Feast",
		durationMs: 289_000,
	})
	if onlyBadLive != nil {
		t.Fatalf("onlyBadLive = %+v, want nil", onlyBadLive)
	}
}

func TestFindMusicVideoCandidatePenalizesLiveChannelAndScoresWebMVHigh(t *testing.T) {
	sheAndHim := []musicVideoCandidate{
		{
			id:             "pyGU-UudvrM",
			title:          "She & Him - I Thought I Saw Your Face Today (Official Lyric Video)",
			artists:        []string{"SheandHimOfficial"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     171_000,
			order:          0,
		},
		{
			id:             "WCtdrYbtMRs",
			title:          "She & Him - I Thought I Saw Your Face Today",
			artists:        []string{"Jimmy Kimmel Live and SheandHimOfficial"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: false,
			durationMs:     211_000,
			order:          3,
		},
	}
	found, score := findMusicVideoCandidateScored(sheAndHim, musicVideoQuery{
		videoID:    "HJstyRBLqBQ",
		title:      "I Thought I Saw Your Face Today",
		artist:     "She & Him",
		durationMs: 171_000,
	})
	if found == nil || found.id != "pyGU-UudvrM" {
		t.Fatalf("found = %+v, want pyGU-UudvrM", found)
	}
	if musicVideoConfidence(score) != "high" {
		t.Fatalf("score = %d (%s), want high", score, musicVideoConfidence(score))
	}
}

func TestSearchWebMusicVideosParsesBadgesDurationAndSkipsTopic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"contents": {
				"twoColumnSearchResultsRenderer": {
					"primaryContents": {
						"sectionListRenderer": {
							"contents": [{
								"itemSectionRenderer": {
									"contents": [
										{
											"videoRenderer": {
												"videoId": "topic123456",
												"title": {"runs": [{"text": "Love Me Not"}]},
												"ownerText": {"runs": [{"text": "Ravyn Lenae - Topic"}]},
												"lengthText": {"simpleText": "3:33"}
											}
										},
										{
											"videoRenderer": {
												"videoId": "cswfR85D7jM",
												"title": {"runs": [{"text": "Ravyn Lenae - Love Me Not (Official Music Video)"}]},
												"ownerText": {"runs": [{"text": "Ravyn Lenae", "navigationEndpoint": {"browseEndpoint": {"browseId": "UCtgNg5yx"}}}]},
												"ownerBadges": [{"metadataBadgeRenderer": {"style": "BADGE_STYLE_TYPE_VERIFIED_ARTIST"}}],
												"lengthText": {"simpleText": "3:39"}
											}
										}
									]
								}
							}]
						}
					}
				}
			}
		}`))
	}))
	t.Cleanup(srv.Close)

	prev := youtubeWebBaseURL
	youtubeWebBaseURL = srv.URL
	t.Cleanup(func() { youtubeWebBaseURL = prev })

	svc := newPlayerService()
	svc.ytmProv.http = srv.Client()
	svc.ytmProv.search = nil

	res := svc.resolveMusicVideoDetailed(context.Background(), musicVideoQuery{
		videoID:    "HfpR4tAmI7E",
		title:      "Love Me Not",
		artist:     "Ravyn Lenae",
		durationMs: 213_000,
	})
	if res.videoID != "cswfR85D7jM" {
		t.Fatalf("videoID = %q, want cswfR85D7jM", res.videoID)
	}
	if res.confidence != "high" {
		t.Fatalf("confidence = %q (score=%d), want high", res.confidence, res.score)
	}
}

func TestFindMusicVideoCandidateRejectsOtherVerifiedArtistsAndInstrumentCovers(t *testing.T) {
	candidates := []musicVideoCandidate{
		{
			id:             "Q0vRWD2dcc4",
			title:          "Would be nice if you grow up one day. - TUYU | いつかオトナになれるといいね。- ツユ | Piano",
			artists:        []string{"oldfrenchguy"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     178_000,
			order:          0,
		},
		{
			id:             "otherArtist1",
			title:          "TUYU - いつかオトナになれるといいね。",
			artists:        []string{"SomeOtherVerifiedPianist"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     175_000,
			order:          1,
		},
		{
			id:             "pianoOnArtistChan",
			title:          "ツユ - いつかオトナになれるといいね。 | Piano",
			artists:        []string{"ツユ"},
			musicVideoType: "WEB_VIDEO",
			verifiedArtist: true,
			durationMs:     175_000,
			order:          2,
		},
	}

	found, _ := findMusicVideoCandidateScored(candidates, musicVideoQuery{
		videoID:    "krbn8Lk27lQ",
		title:      "いつかオトナになれるといいね。 - I Hope You Can Be an Adult Someday.",
		artist:     "TUYU",
		durationMs: 175_000,
	})
	if found != nil {
		t.Fatalf("found = %+v, want nil (must reject other verified Latin channels and piano uploads)", found)
	}
}

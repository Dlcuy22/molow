package backend

import (
	"context"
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

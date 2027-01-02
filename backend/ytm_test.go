package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo/core"
	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/molo/provider"
	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

// fixtureBytes serves the engine's 2 s stereo WebM/Opus file, which is what
// proves the provider hands the engine something the WebM reader accepts.
func fixtureBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(engineFixture(t, "decode/testdata/webm_stereo_2s.webm"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	return data
}

// mediaServer serves the fixture on every path and records whether the request
// carried the Range header the provider must send.
func mediaServer(t *testing.T) (*httptest.Server, *atomic.Bool) {
	t.Helper()
	data := fixtureBytes(t)
	var ranged atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			ranged.Store(true)
		}
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)

	return srv, &ranged
}

// ytmStreams builds a stream response pointing at url.
func ytmStreams(url string, expires time.Time) *ytm.Streams {
	return &ytm.Streams{
		VideoID:    "abc123",
		Title:      "Stream Title",
		Author:     "Stream Author",
		DurationMs: 2000,
		Formats: []ytm.StreamFormat{{
			Itag:      251,
			MimeType:  `audio/webm; codecs="opus"`,
			Codec:     ytm.CodecOpus,
			URL:       url,
			ExpiresAt: expires,
		}},
	}
}

func TestYTMRefRoundTrip(t *testing.T) {
	if got := ytmRef("MPEDabc123"); got != "ytm:abc123" {
		t.Fatalf("ytmRef = %q, want ytm:abc123", got)
	}
	if got := ytmID("ytm:abc123"); got != "abc123" {
		t.Fatalf("ytmID = %q, want abc123", got)
	}
	if !isYTMRef("ytm:abc") || isYTMRef("/m/a.opus") {
		t.Fatal("isYTMRef misclassifies a reference")
	}
}

var _ provider.AudioProvider = (*ytmProvider)(nil)

func TestYTMProviderMatchAndName(t *testing.T) {
	p := newYTMProvider(newYTMIndex(), nil, false, nil)
	if !p.Match("ytm:x") || p.Match("/m/a.opus") {
		t.Fatal("Match misclassifies a reference")
	}
}

// TestYTMProviderOpenDecodes proves the whole path: a reference resolves to a
// source whose Opener produces a decoder that reads real audio.
func TestYTMProviderOpenDecodes(t *testing.T) {
	srv, ranged := mediaServer(t)

	index := newYTMIndex()
	index.put(ytmTrack{ID: "abc123", Title: "Catalogue Title", Artist: "Catalogue Artist", Album: "Catalogue Album"})
	p := &ytmProvider{
		index: index,
		http:  srv.Client(),
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return ytmStreams(srv.URL+"/media", time.Now().Add(time.Hour)), nil
		},
	}

	src, err := p.Open(context.Background(), "ytm:abc123")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.Local {
		t.Fatal("a remote source must not be marked Local")
	}
	if src.Opener == nil {
		t.Fatal("Open returned no Opener")
	}
	// The catalogue copy wins over the stream copy, because it carries the
	// album the stream response does not.
	if src.Meta.Tags.Title != "Catalogue Title" || src.Meta.Tags.Album != "Catalogue Album" {
		t.Fatalf("meta = %+v, want the catalogue title and album", src.Meta.Tags)
	}

	// The probe reports the catalogue duration in the engine's frame domain.
	info, err := src.Probe(core.DurationProbe)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if want := int64(2 * ytmSampleRate); info.TotalFrames != want {
		t.Fatalf("TotalFrames = %d, want %d", info.TotalFrames, want)
	}

	dec, err := src.Opener(make(chan struct{}))
	if err != nil {
		t.Fatalf("Opener: %v", err)
	}
	defer dec.Close()

	if got := dec.Info().Format; got != core.CanonicalFormat {
		t.Fatalf("decoder format = %+v, want canonical", got)
	}
	buf := make([]float32, 4800)
	if n, err := dec.ReadFrames(buf); err != nil || n == 0 {
		t.Fatalf("ReadFrames = (%d, %v), want audio", n, err)
	}
	if !ranged.Load() {
		t.Fatal("the media request did not carry a Range header")
	}
}

// TestYTMProviderReResolvesExpiredURL pins the seek-correctness rule: a signed
// URL that has expired is replaced by a fresh one before the bytes are fetched,
// because the streamer calls the opener again on a seek.
func TestYTMProviderReResolvesExpiredURL(t *testing.T) {
	srv, _ := mediaServer(t)

	var calls atomic.Int32
	p := &ytmProvider{
		index: newYTMIndex(),
		http:  srv.Client(),
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			if calls.Add(1) == 1 {
				// A dead URL: fetching it would fail the open.
				return ytmStreams(srv.URL+"/expired", time.Now().Add(-time.Hour)), nil
			}

			return ytmStreams(srv.URL+"/fresh", time.Now().Add(time.Hour)), nil
		},
	}

	src, err := p.Open(context.Background(), "ytm:abc123")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	dec, err := src.Opener(make(chan struct{}))
	if err != nil {
		t.Fatalf("Opener: %v", err)
	}
	defer dec.Close()

	if got := calls.Load(); got != 2 {
		t.Fatalf("resolve calls = %d, want 2 (one at open, one on expiry)", got)
	}
}

// shrinkRefusedWaits keeps refusal-retry tests off the real backoff clock.
func shrinkRefusedWaits(t *testing.T) {
	t.Helper()
	waits, cooldown := ytmRefusedWaits, ytmRefusedCooldown
	ytmRefusedWaits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	ytmRefusedCooldown = 5 * time.Millisecond
	t.Cleanup(func() { ytmRefusedWaits, ytmRefusedCooldown = waits, cooldown })
}

// TestYTMProviderRecoversFromARefusedStream pins the reason a 403 is not fatal:
// the first retry re-resolves under the same visitor and the track plays, so
// no session rotation (and no app restart) is needed for a one-off refusal.
func TestYTMProviderRecoversFromARefusedStream(t *testing.T) {
	shrinkRefusedWaits(t)
	var refused, served atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/refused" {
			refused.Store(true)
			w.WriteHeader(http.StatusForbidden)

			return
		}
		served.Store(true)
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = w.Write(fixtureBytes(t))
	}))
	t.Cleanup(srv.Close)

	var rotations atomic.Int32
	var resolves atomic.Int32
	p := &ytmProvider{
		index: newYTMIndex(),
		http:  srv.Client(),
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			// The first URL is the refused one; the retry mints the other.
			if resolves.Add(1) == 1 {
				return ytmStreams(srv.URL+"/refused", time.Now().Add(time.Hour)), nil
			}

			return ytmStreams(srv.URL+"/media", time.Now().Add(time.Hour)), nil
		},
		rotate: func() { rotations.Add(1) },
	}

	src, err := p.Open(context.Background(), "ytm:abc123")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	dec, err := src.Opener(make(chan struct{}))
	if err != nil {
		t.Fatalf("Opener after a refused stream: %v", err)
	}
	defer dec.Close()

	if n, err := dec.ReadFrames(make([]float32, 4800)); err != nil || n == 0 {
		t.Fatalf("ReadFrames = (%d, %v), want audio after the retry", n, err)
	}
	if !refused.Load() || !served.Load() {
		t.Fatalf("refused = %v, served = %v; want one of each", refused.Load(), served.Load())
	}
	if got := rotations.Load(); got != 0 {
		t.Fatalf("session rotations = %d, want 0 (same-visitor retry served it)", got)
	}
	if got := resolves.Load(); got != 2 {
		t.Fatalf("resolve calls = %d, want 2 (the first, then the retry)", got)
	}
}

// TestYTMProviderKeepsTheSessionAfterRefusedRetries checks the bound: paced
// retries with one rotation on the last attempt, so a persistent refusal
// fails the track instead of spinning through visitors.
func TestYTMProviderKeepsTheSessionAfterRefusedRetries(t *testing.T) {
	shrinkRefusedWaits(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)

	var rotations atomic.Int32
	p := &ytmProvider{
		index: newYTMIndex(),
		http:  srv.Client(),
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return ytmStreams(srv.URL+"/refused", time.Now().Add(time.Hour)), nil
		},
		rotate: func() { rotations.Add(1) },
	}

	src, err := p.Open(context.Background(), "ytm:abc123")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := src.Opener(make(chan struct{})); !errors.Is(err, errYTMRefused) {
		t.Fatalf("Opener = %v, want the refusal", err)
	}
	if got := rotations.Load(); got != 1 {
		t.Fatalf("session rotations = %d, want exactly 1", got)
	}
	if got := hits.Load(); got != 4 {
		t.Fatalf("media requests = %d, want 4 (the first, two same-visitor retries, one rotated retry)", got)
	}
}

// TestRefusedRecoveryIsSharedAcrossDownloads pins the generation sharing: a
// download refused on a URL minted before another download's recovery reuses
// that recovery (a plain re-resolve, no wait, no second rotation).
func TestRefusedRecoveryIsSharedAcrossDownloads(t *testing.T) {
	shrinkRefusedWaits(t)
	var rotations, renews atomic.Int32
	p := &ytmProvider{rotate: func() { rotations.Add(1) }}
	renew := func() (string, time.Time, error) {
		if renews.Add(1) == 1 {
			return "first", time.Now().Add(time.Hour), nil
		}

		return "second", time.Now().Add(time.Hour), nil
	}

	seen := p.refuseGeneration()
	last := len(ytmRefusedWaits) - 1
	first, _, err := p.recoverRefusedAttempt(context.Background(), nil, seen, last, renew)
	if err != nil {
		t.Fatalf("first recovery: %v", err)
	}
	second, _, err := p.recoverRefusedAttempt(context.Background(), nil, seen, last, renew)
	if err != nil {
		t.Fatalf("shared recovery: %v", err)
	}
	if first != "first" || second != "second" {
		t.Fatalf("urls = %q, %q, want first then a re-resolve", first, second)
	}
	if got := rotations.Load(); got != 1 {
		t.Fatalf("session rotations = %d, want 1 (the stale generation must not rotate again)", got)
	}
}

// TestYTMProviderRotateIdentityKeepsTheAccount pins the swap: recovery builds a
// new client with a fresh visitor, but a signed-in session has to survive it,
// because only playback goes out anonymously.
func TestYTMProviderRotateIdentityKeepsTheAccount(t *testing.T) {
	auth := &ytm.AuthState{Cookie: "SID=abc"}
	refused := ytm.NewClient()
	refused.SetAuth(auth)

	p := newYTMProvider(newYTMIndex(), nil, false, nil)
	p.installClient(refused)
	p.rotateIdentity()

	if p.client == refused {
		t.Fatal("rotateIdentity kept the refused client")
	}
	if got := p.client.Auth(); got != auth {
		t.Fatalf("new client auth = %v, want the account carried over", got)
	}
}

// TestYTMQueueRowUsesCatalogueTitle pins the row behaviour that keeps the
// palette from showing a raw "ytm:..." reference as a title.
func TestYTMQueueRowUsesCatalogueTitle(t *testing.T) {
	index := newYTMIndex()
	row := ytmQueueRow(0, "ytm:abc123", 0, index)
	if row.Title != "" || row.Name != "" {
		t.Fatalf("unresolved row = %+v, want empty title and name", row)
	}
	if row.Path != "ytm:abc123" {
		t.Fatalf("row.Path = %q, want the reference", row.Path)
	}

	index.put(ytmTrack{ID: "abc123", Title: "Real Title", Artist: "Real Artist"})
	row = ytmQueueRow(0, "ytm:abc123", 0, index)
	if row.Title != "Real Title" || row.Name != "Real Title" {
		t.Fatalf("resolved row = %+v, want the catalogue title", row)
	}
}

func TestYTMResultsSongsFirstAndLabelled(t *testing.T) {
	album := &ytm.Playlist{ID: "MPREalbum", Name: "The Album", Type: ytm.PlaylistTypeAlbum}
	res := &ytm.SearchResults{
		Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Artist{ID: "UCartist", Name: "An Artist"},
			}}},
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Song{
					ID: "MPEDsong1", Name: "First Song",
					Artists: []ytm.Artist{{Name: "A"}, {Name: "B"}},
					Album:   album, DurationMs: 210000, IsExplicit: true,
					Type: ytm.SongTypeSong,
				},
				&ytm.Song{ID: "vid1", Name: "A Video", Type: ytm.SongTypeVideo},
				// A duplicate of the first song, as a second shelf can repeat.
				&ytm.Song{ID: "MPEDsong1", Name: "First Song", Type: ytm.SongTypeSong},
				// The same video id offered as a video by another shelf: one
				// identity, so it must not appear twice.
				&ytm.Song{ID: "MPEDsong1", Name: "First Song (Video)", Type: ytm.SongTypeVideo},
				album,
			}}},
		},
	}

	got := ytmResults(res)
	if len(got) != 4 {
		t.Fatalf("results = %d, want 4 (duplicate dropped)", len(got))
	}
	if got[0].Kind != "Song" || got[0].VideoID != "song1" || !got[0].Playable {
		t.Fatalf("first result = %+v, want the song first and playable", got[0])
	}
	if got[0].Artist != "A, B" {
		t.Fatalf("artist = %q, want %q", got[0].Artist, "A, B")
	}
	if got[0].Album != "The Album" || !got[0].Explicit || got[0].DurationMs != 210000 {
		t.Fatalf("song fields = %+v", got[0])
	}
	// A video is playable, but it sorts after every song.
	if got[1].Kind != "Video" || !got[1].Playable {
		t.Fatalf("second result = %+v, want the video", got[1])
	}
	// Non-playable kinds follow the playable ones, in catalogue order.
	if got[2].Kind != "Artist" || got[2].Playable {
		t.Fatalf("third result = %+v, want a non-playable artist", got[2])
	}
	if got[3].Kind != "Album" || got[3].Playable {
		t.Fatalf("fourth result = %+v, want a non-playable album", got[3])
	}
}

// TestSearchYTMSongsCachesAndIndexes drives the service's search through a fake
// client and asserts the two things the palette depends on: the result order
// and the catalogue entry a later queue row reads.
// TestSearchCallsAnonymousSkipsSignedInClient pins the Stream toggle: with
// anonymous search on, the palette reads off the public client even when a
// signed-in default client exists; off, it goes back to that client.
func TestYTMArtistAvatarCoverResolvesAndCaches(t *testing.T) {
	art, err := artwork.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := newPlayerService()
	svc.art = art
	svc.ytmProv.art = art
	svc.ytmProv.loadArtist = func(context.Context, string) (*ytm.Artist, error) {
		return &ytm.Artist{ID: "UCavatar", Name: "Avatar Artist", Thumbnail: ytm.NewThumbnailProviderFromURL("https://example.test/avatar.png")}, nil
	}
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(testPNGBytes(t, 0x10, 0x20, 0x30))
	}))
	t.Cleanup(imgSrv.Close)
	svc.ytmProv.http = imgSrv.Client()
	// Point the browse result at the local image server.
	svc.ytmProv.loadArtist = func(context.Context, string) (*ytm.Artist, error) {
		return &ytm.Artist{ID: "UCavatar", Name: "Avatar Artist", Thumbnail: ytm.NewThumbnailProviderFromURL(imgSrv.URL + "/avatar.png")}, nil
	}

	id := svc.YTMArtistAvatarCover("UCavatar")
	if id == "" {
		t.Fatal("YTMArtistAvatarCover = \"\", want a cover id")
	}
	if !art.Has(id) {
		t.Fatalf("cover %q not in artwork store", id)
	}
	if got := svc.YTMArtistAvatarCover("UCavatar"); got != id {
		t.Fatalf("second resolve = %q, want cached %q", got, id)
	}
	if got := svc.YTMArtistAvatarCover(""); got != "" {
		t.Fatalf("empty browse id = %q, want \"\"", got)
	}
}

func TestResolveYTMArtistIDMatchesRequestedCredit(t *testing.T) {
	svc := newPlayerService()
	defer svc.cancel()

	ref := "ytm:ibjWftkJrd4"
	svc.ytm.put(ytmTrack{
		ID:       "ibjWftkJrd4",
		Title:    "Mesmerizer",
		Artist:   "32ki, Hatsune Miku, Kasane Teto",
		ArtistID: "UC32ki",
		Artists: []library.ArtistRef{
			{Name: "32ki", ID: "UC32ki"},
			{Name: "Hatsune Miku", ID: "UCmiku"},
			{Name: "Kasane Teto", ID: "UCteto"},
		},
	})

	if got := svc.resolveYTMArtistID(context.Background(), ref, "Hatsune Miku"); got != "UCmiku" {
		t.Fatalf("Hatsune Miku id = %q, want UCmiku", got)
	}
	if got := svc.resolveYTMArtistID(context.Background(), ref, "Kasane Teto"); got != "UCteto" {
		t.Fatalf("Kasane Teto id = %q, want UCteto", got)
	}
	if got := svc.resolveYTMArtistID(context.Background(), ref, ""); got != "UC32ki" {
		t.Fatalf("empty name id = %q, want UC32ki", got)
	}
}

func TestSearchCallsAnonymousSkipsSignedInClient(t *testing.T) {
	p := newYTMProvider(newYTMIndex(), nil, false, nil)
	signedIn := ytm.NewClient()
	signedIn.SetAuth(&ytm.AuthState{Cookie: "SID=account"})
	p.defaultClient = func() *ytm.Client { return signedIn }

	anon := p.searchCalls(true)
	if anon.search == nil {
		t.Fatal("anonymous searchCalls has no search fn")
	}
	if p.client == signedIn || p.client.Auth() != nil {
		t.Fatal("anonymous setup unexpectedly carries the signed-in client")
	}
	// The public client's Search is the method value on p.client, not on the
	// signed-in one, so the anonymous surface must differ from the authed one.
	authed := p.searchCalls(false)
	if authed.search == nil {
		t.Fatal("authenticated searchCalls has no search fn")
	}
}

func TestSearchYTMSongsCachesAndIndexes(t *testing.T) {
	svc := newPlayerService()
	var calls atomic.Int32
	svc.ytmProv.search = func(context.Context, string, string, bool) (*ytm.SearchResults, error) {
		calls.Add(1)

		return &ytm.SearchResults{Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Song{ID: "s1", Name: "A Song", Artists: []ytm.Artist{{Name: "X"}}},
			}}},
		}}, nil
	}

	first, err := svc.SearchYTMSongs("a song")
	if err != nil {
		t.Fatalf("SearchYTMSongs: %v", err)
	}
	if len(first) != 1 || first[0].Title != "A Song" || !first[0].Playable {
		t.Fatalf("results = %+v", first)
	}
	// The catalogue entry exists before the track is ever played, so a queue
	// row added now already has a title.
	if row := ytmQueueRow(0, "ytm:s1", 0, svc.ytm); row.Title != "A Song" {
		t.Fatalf("row = %+v, want the catalogue title", row)
	}

	if _, err := svc.SearchYTMSongs("a song"); err != nil {
		t.Fatalf("cached search: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("search calls = %d, want 1 (the second is cached)", got)
	}

	if got, err := svc.SearchYTMSongs("   "); err != nil || got != nil {
		t.Fatalf("blank search = (%v, %v), want (nil, nil)", got, err)
	}
}

// TestSearchYTMSongsIndexesEveryKind pins the contract the palette's artwork
// reads: a hit that cannot be played is still indexed, because its cover is
// served by reference and an album shelf drawn without its cover reads as a
// broken row rather than as what it is.
func TestSearchYTMSongsIndexesEveryKind(t *testing.T) {
	svc := newPlayerService()
	thumb := &ytm.ThumbnailProvider{UrlA: "https://example.test/album.jpg"}
	svc.ytmProv.search = func(context.Context, string, string, bool) (*ytm.SearchResults, error) {
		return &ytm.SearchResults{Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Playlist{ID: "MPREalbum", Name: "An Album", Type: ytm.PlaylistTypeAlbum, Thumbnail: thumb},
			}}},
		}}, nil
	}

	got, err := svc.SearchYTMSongs("an album")
	if err != nil {
		t.Fatalf("SearchYTMSongs: %v", err)
	}
	if len(got) != 1 || got[0].Playable {
		t.Fatalf("results = %+v, want one non-playable album", got)
	}

	// The cover is asked for by reference, so the entry has to exist even
	// though the row can never be played.
	track, ok := svc.ytm.lookup("ytm:MPREalbum")
	if !ok {
		t.Fatal("a non-playable hit was not indexed, so its cover has no source")
	}
	if track.ThumbnailURL != thumb.UrlA {
		t.Fatalf("thumbnail url = %q, want %q", track.ThumbnailURL, thumb.UrlA)
	}
}

// TestSearchYTMSongsDetectsCardShelfVideoAndDefersSongLock verifies that a
// MusicCardShelfRenderer Top Result with empty Song.Type and a /vi/ video
// still URL is classified as Video, while a SongTypeSong hit stays unknown in
// the cache until InnerTube confirms whether it is a song or a video.
func TestSearchYTMSongsDetectsCardShelfVideoAndDefersSongLock(t *testing.T) {
	svc := newPlayerService()
	videoThumb := ytm.NewThumbnailProviderFromURL("https://i.ytimg.com/vi/0VOhIR3bnXY/hq720.jpg?sqp=x")
	songThumb := ytm.NewThumbnailProviderFromURL("https://yt3.googleusercontent.com/abc=w512-h512-l90-rj")
	svc.ytmProv.search = func(context.Context, string, string, bool) (*ytm.SearchResults, error) {
		return &ytm.SearchResults{Categories: []ytm.SearchCategory{
			{Layout: ytm.MediaItemLayout{Items: []ytm.MediaItem{
				&ytm.Song{ID: "0VOhIR3bnXY", Name: "Card Video", Thumbnail: videoThumb},
				&ytm.Song{ID: "fNiVZZSg3r4", Name: "Real Song", Type: ytm.SongTypeSong, Thumbnail: songThumb},
			}}},
		}}, nil
	}

	got, err := svc.SearchYTMSongs("orang baru lebe gacor")
	if err != nil {
		t.Fatalf("SearchYTMSongs: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("results = %d, want 2", len(got))
	}
	if got[0].VideoID != "fNiVZZSg3r4" || got[0].Kind != "Song" {
		t.Fatalf("first result = %+v, want song first", got[0])
	}
	if got[1].VideoID != "0VOhIR3bnXY" || got[1].Kind != "Video" {
		t.Fatalf("second result = %+v, want Video label on /vi/ top result", got[1])
	}
	if !svc.trackHasVideo("ytm:0VOhIR3bnXY") {
		t.Fatal("trackHasVideo(ytm:0VOhIR3bnXY) = false, want true")
	}
	if tr, ok := svc.ytm.lookup("ytm:fNiVZZSg3r4"); !ok || tr.MediaKind != ytmMediaUnknown {
		t.Fatalf("song cache MediaKind = %q (ok=%v), want empty until InnerTube verifies", tr.MediaKind, ok)
	}
}

// TestPreviewAllowsYTMAndRefusesUnsupportedRemoteRefs pins the preview guard:
// local and YouTube Music tracks can be auditioned, while unsupported remote
// schemes and empty refs fail without pausing playback.
func TestPreviewAllowsYTMAndRefusesUnsupportedRemoteRefs(t *testing.T) {
	main := newFakePlayer()
	second := newFakePlayer()
	svc := newPlayerService()
	defer svc.cancel()
	svc.player = main

	pv := newPreviewer(svc, second)
	pv.fadeMs = 0
	pv.start()
	defer pv.close()
	svc.preview = pv

	if err := svc.PreviewStart("navidrome:lib:1"); err == nil {
		t.Fatal("PreviewStart on an unsupported remote ref must fail")
	}
	if err := svc.PreviewStart(""); err == nil {
		t.Fatal("PreviewStart with no path must fail")
	}
	if err := svc.PreviewStart("ytm:abc123"); err != nil {
		t.Fatalf("PreviewStart on ytm ref failed: %v", err)
	}
	waitForCall(t, second, "play:ytm:abc123")
}

// TestYTMQueueCommandsQueueTheReference proves the two palette commands hand
// the engine the provider reference and nothing else, and that "play next" is
// an insert rather than a queue replacement.
func TestYTMQueueCommandsQueueTheReference(t *testing.T) {
	// With nothing playing there is no "next", so Enter starts the track.
	fp := newFakePlayer()
	svc := newPlayerService()
	svc.player = fp

	if err := svc.InsertNextYTM("MPEDabc123"); err != nil {
		t.Fatalf("InsertNextYTM: %v", err)
	}
	if got := fp.callsSnapshot(); len(got) == 0 || got[len(got)-1] != "insertAndPlay:ytm:abc123" {
		t.Fatalf("calls = %v, want insertAndPlay:ytm:abc123", got)
	}

	// With a track playing, Enter inserts after it instead of cutting it off.
	fp = newFakePlayer()
	if err := fp.Play("/m/a.opus"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	svc = newPlayerService()
	svc.player = fp
	if err := svc.InsertNextYTM("abc123"); err != nil {
		t.Fatalf("InsertNextYTM: %v", err)
	}
	if got := fp.callsSnapshot(); len(got) == 0 || got[len(got)-1] != "insert:ytm:abc123" {
		t.Fatalf("calls = %v, want insert:ytm:abc123", got)
	}

	// Shift+Enter appends without starting.
	fp = newFakePlayer()
	svc = newPlayerService()
	svc.player = fp
	if err := svc.AppendYTM("abc123"); err != nil {
		t.Fatalf("AppendYTM: %v", err)
	}
	if got := fp.callsSnapshot(); len(got) == 0 || got[len(got)-1] != "insert:ytm:abc123" {
		t.Fatalf("calls = %v, want insert:ytm:abc123", got)
	}

	if err := svc.InsertNextYTM(""); err == nil {
		t.Fatal("InsertNextYTM with no id must fail")
	}
	if err := svc.AppendYTM(""); err == nil {
		t.Fatal("AppendYTM with no id must fail")
	}

	// QueueAndPlayYTM starts when idle and splices + advances when live, preserving queue.
	fp = newFakePlayer()
	svc = newPlayerService()
	svc.player = fp
	if err := svc.QueueAndPlayYTM("abc123"); err != nil {
		t.Fatalf("QueueAndPlayYTM idle: %v", err)
	}
	if got := fp.callsSnapshot(); len(got) == 0 || got[len(got)-1] != "insertAndPlay:ytm:abc123" {
		t.Fatalf("QueueAndPlayYTM idle calls = %v, want insertAndPlay:ytm:abc123", got)
	}

	fp = newFakePlayer()
	if err := fp.PlayQueue([]string{"/m/a.opus", "/m/b.opus"}); err != nil {
		t.Fatalf("PlayQueue: %v", err)
	}
	if err := fp.Play("/m/a.opus"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	fp.resetCalls()
	svc = newPlayerService()
	svc.player = fp
	if err := svc.QueueAndPlayYTM("abc123"); err != nil {
		t.Fatalf("QueueAndPlayYTM live: %v", err)
	}
	wantCalls := []string{"insert:ytm:abc123", "next"}
	if got := fp.callsSnapshot(); len(got) != 2 || got[0] != wantCalls[0] || got[1] != wantCalls[1] {
		t.Fatalf("QueueAndPlayYTM live calls = %v, want %v", got, wantCalls)
	}
	wantQueue := []string{"/m/a.opus", "ytm:abc123", "/m/b.opus"}
	if got := fp.Queue(); len(got) != 3 || got[0] != wantQueue[0] || got[1] != wantQueue[1] || got[2] != wantQueue[2] {
		t.Fatalf("QueueAndPlayYTM queue = %v, want %v", got, wantQueue)
	}
	if err := svc.QueueAndPlayYTM(""); err == nil {
		t.Fatal("QueueAndPlayYTM with no id must fail")
	}
}

// TestYTMPlaylistIDParsesURLAndBareID pins the input shapes the palette can hand
// over: the share URL a listener copies, a browse id, and a bare id.
func TestYTMPlaylistIDParsesURLAndBareID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://music.youtube.com/playlist?list=PLdirQjL5RyWE&si=DyvjQqw8h-cm07fx", "PLdirQjL5RyWE"},
		{"https://music.youtube.com/playlist?list=PLabc-123&si=x", "PLabc-123"},
		{"PLdirQjL5RyWE", "PLdirQjL5RyWE"},
		{"VLPLdirQjL5RyWE", "VLPLdirQjL5RyWE"},
		{"MPREb_album", "MPREb_album"},
		{"MPSPplaylist", "playlist"},
		{"  PLspace  ", "PLspace"},
		{"", ""},
	}
	for _, c := range cases {
		if got := ytmPlaylistID(c.in); got != c.want {
			t.Errorf("ytmPlaylistID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestYTMPlaylistResultsFlattensAndDedupes pins the row shape a playlist add
// caches: songs with credits, order preserved, a repeated id kept once.
func TestYTMPlaylistResultsFlattensAndDedupes(t *testing.T) {
	album := &ytm.Playlist{Name: "The Album"}
	pl := &ytm.Playlist{
		Name: "My Mix",
		Items: []ytm.Song{
			{ID: "MPEDone", Name: "One", Artists: []ytm.Artist{{Name: "A"}}, DurationMs: 1000, Album: album},
			{ID: "two", Name: "Two", Artists: []ytm.Artist{{Name: "B"}}},
			{ID: "MPEDone", Name: "One (repeat)", Artists: []ytm.Artist{{Name: "A"}}},
			{ID: "", Name: "No id"},
		},
	}

	got := ytmPlaylistResults(pl)
	if len(got) != 2 {
		t.Fatalf("results = %d, want 2 (duplicate and blank dropped)", len(got))
	}
	if got[0].VideoID != "one" || got[0].Title != "One" || !got[0].Playable {
		t.Fatalf("first = %+v, want the cleaned, playable song", got[0])
	}
	if got[0].Artist != "A" || got[0].Album != "The Album" {
		t.Fatalf("first credits = %+v", got[0])
	}
	if got[1].VideoID != "two" {
		t.Fatalf("second = %+v, want order preserved", got[1])
	}
}

// TestAddYTMPlaylistQueuesEveryTrack drives the service's playlist add through a
// fake catalogue and asserts both halves: the queue receives one reference per
// track in order, and the catalogue index is filled so a row has a title before
// anything plays.
func TestAddYTMPlaylistQueuesEveryTrack(t *testing.T) {
	fp := newFakePlayer()
	svc := newPlayerService()
	svc.player = fp
	svc.ytmProv.loadPlaylist = func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		return &ytm.Playlist{Name: "Mix", Items: []ytm.Song{
			{ID: "s1", Name: "One"},
			{ID: "s2", Name: "Two"},
		}}, nil
	}

	if err := svc.AddYTMPlaylist("PLabc"); err != nil {
		t.Fatalf("AddYTMPlaylist: %v", err)
	}
	if got := fp.Queue(); len(got) != 2 || got[0] != "ytm:s1" || got[1] != "ytm:s2" {
		t.Fatalf("queue = %v, want [ytm:s1 ytm:s2]", got)
	}
	if row := ytmQueueRow(0, "ytm:s1", 0, svc.ytm); row.Title != "One" {
		t.Fatalf("row = %+v, want the catalogue title cached before play", row)
	}

	if err := svc.AddYTMPlaylist(""); err == nil {
		t.Fatal("AddYTMPlaylist with no id must fail")
	}
}

// TestAddYTMPlaylistFollowsContinuation proves a paged playlist is walked to the
// end, so a long list is not silently cut to its first page.
func TestAddYTMPlaylistFollowsContinuation(t *testing.T) {
	fp := newFakePlayer()
	svc := newPlayerService()
	svc.player = fp
	calls := 0
	svc.ytmProv.loadPlaylist = func(_ context.Context, _ string, cont *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		calls++
		if cont == nil {
			return &ytm.Playlist{
				Items:        []ytm.Song{{ID: "s1", Name: "One"}},
				Continuation: &ytm.BuiltInContinuation{Token: "next"},
			}, nil
		}

		return &ytm.Playlist{Items: []ytm.Song{{ID: "s2", Name: "Two"}}}, nil
	}

	if err := svc.AddYTMPlaylist("PLabc"); err != nil {
		t.Fatalf("AddYTMPlaylist: %v", err)
	}
	if calls != 2 {
		t.Fatalf("loadPlaylist calls = %d, want 2 (one page, one continuation)", calls)
	}
	if got := fp.Queue(); len(got) != 2 || got[1] != "ytm:s2" {
		t.Fatalf("queue = %v, want the continuation track included", got)
	}
}

// TestAddYTMPlaylistRoutesMixToTheQueue proves a shared mix URL is resolved
// through the watch-next queue, because the browse endpoint refuses that id
// type. The mix pages are walked with the same continuation as a playlist.
func TestAddYTMPlaylistRoutesMixToTheQueue(t *testing.T) {
	fp := newFakePlayer()
	svc := newPlayerService()
	svc.player = fp

	var browseCalls, mixCalls int
	svc.ytmProv.loadPlaylist = func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		browseCalls++

		return &ytm.Playlist{Items: []ytm.Song{{ID: "browsed", Name: "Wrong"}}}, nil
	}
	svc.ytmProv.loadMix = func(_ context.Context, id string, cont *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		mixCalls++
		if id != "RDLoK17z6xDwI" {
			t.Fatalf("id = %q, want the bare mix id", id)
		}
		if cont == nil {
			return &ytm.Playlist{
				Items:        []ytm.Song{{ID: "m1", Name: "One"}},
				Continuation: &ytm.BuiltInContinuation{Token: "next", Type: ytm.ContinuationMix, ItemID: id},
			}, nil
		}

		return &ytm.Playlist{Items: []ytm.Song{{ID: "m2", Name: "Two"}}}, nil
	}

	if err := svc.AddYTMPlaylist("https://youtube.com/playlist?list=RDLoK17z6xDwI&playnext=1&si=u_vWY0M06j3qXxv4"); err != nil {
		t.Fatalf("AddYTMPlaylist: %v", err)
	}
	if browseCalls != 0 {
		t.Fatalf("loadPlaylist calls = %d, want the mix path only", browseCalls)
	}
	if mixCalls != 2 {
		t.Fatalf("loadMix calls = %d, want the continuation page too", mixCalls)
	}
	if got := fp.Queue(); len(got) != 2 || got[0] != "ytm:m1" || got[1] != "ytm:m2" {
		t.Fatalf("queue = %v, want [ytm:m1 ytm:m2]", got)
	}
}

// TestAddYTMPlaylistKeepsPlainListsOnBrowse pins the other half of the split: a
// PL id still goes to the browse endpoint, not to the queue.
func TestAddYTMPlaylistKeepsPlainListsOnBrowse(t *testing.T) {
	fp := newFakePlayer()
	svc := newPlayerService()
	svc.player = fp

	var browseCalls, mixCalls int
	svc.ytmProv.loadPlaylist = func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		browseCalls++

		return &ytm.Playlist{Items: []ytm.Song{{ID: "s1", Name: "One"}}}, nil
	}
	svc.ytmProv.loadMix = func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
		mixCalls++

		return &ytm.Playlist{Items: []ytm.Song{{ID: "wrong", Name: "Wrong"}}}, nil
	}

	if err := svc.AddYTMPlaylist("PLabc"); err != nil {
		t.Fatalf("AddYTMPlaylist: %v", err)
	}
	if browseCalls != 1 || mixCalls != 0 {
		t.Fatalf("calls = browse %d, mix %d, want browse 1, mix 0", browseCalls, mixCalls)
	}
	if got := fp.Queue(); len(got) != 1 || got[0] != "ytm:s1" {
		t.Fatalf("queue = %v, want [ytm:s1]", got)
	}
}

func TestYTMProviderTrackCacheHitSkipsNetworkAndSeeks(t *testing.T) {
	data := fixtureBytes(t)
	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)

	cacheDir := t.TempDir()
	tc, err := trackcache.Open(cacheDir, int64(len(data)*4))
	if err != nil {
		t.Fatal(err)
	}

	var resolveCalls atomic.Int32
	index := newYTMIndex()
	index.put(ytmTrack{ID: "cached1", Title: "Cached Song", Artist: "Artist", DurationMs: 2000})
	p := &ytmProvider{
		index:    index,
		tracks:   tc,
		http:     srv.Client(),
		seamless: true,
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			resolveCalls.Add(1)

			return ytmStreams(srv.URL+"/media", time.Now().Add(time.Hour)), nil
		},
	}

	// First play resolves and downloads once, populating trackcache.
	src1, err := p.Open(context.Background(), "ytm:cached1")
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	upgrade, err := src1.Upgrade(context.Background())
	if err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	dec1, err := upgrade(nil)
	if err != nil {
		t.Fatalf("upgrade decode: %v", err)
	}
	_ = dec1.Close()

	// Wait briefly for the post-finish Put goroutine to commit.
	deadline := time.Now().Add(2 * time.Second)
	for !tc.Has("cached1") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !tc.Has("cached1") {
		t.Fatal("completed stream was not written to trackcache")
	}
	meta, ok := tc.Meta("cached1")
	if !ok || meta.Ref != "ytm:cached1" || meta.Title != "Cached Song" {
		t.Fatalf("cached pair = (%+v, %v), want the played ref and title", meta, ok)
	}
	if resolveCalls.Load() != 1 || httpHits.Load() != 1 {
		t.Fatalf("first play calls = (resolve %d, http %d), want (1, 1)", resolveCalls.Load(), httpHits.Load())
	}

	// Second play hits disk with zero network resolve or HTTP calls, and
	// exposes native decode.Seeker.
	src2, err := p.Open(context.Background(), "ytm:cached1")
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	if src2.Upgrade != nil {
		t.Fatal("cached source should not need Upgrade")
	}
	dec2, err := src2.Opener(nil)
	if err != nil {
		t.Fatalf("cached Opener: %v", err)
	}
	seeker, ok := dec2.(decode.Seeker)
	if !ok {
		t.Fatal("cached decoder does not preserve decode.Seeker")
	}
	if err := seeker.SeekFrame(24000); err != nil {
		t.Fatalf("SeekFrame: %v", err)
	}
	pcm := make([]float32, 1024)
	n, err := dec2.ReadFrames(pcm)
	if err != nil || n == 0 {
		t.Fatalf("ReadFrames = (%d, %v), want frames > 0", n, err)
	}
	if err := dec2.Close(); err != nil {
		t.Fatalf("Close cached decoder: %v", err)
	}
	if resolveCalls.Load() != 1 || httpHits.Load() != 1 {
		t.Fatalf("second play hit network: resolve=%d http=%d", resolveCalls.Load(), httpHits.Load())
	}
	// Closing the decoder released the pin, so Clear removes the file cleanly.
	if err := tc.Clear(); err != nil {
		t.Fatalf("Clear after Close: %v", err)
	}
	if tc.Has("cached1") {
		t.Fatal("cached1 remained pinned after decoder Close")
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "meta", "cached1.json")); !os.IsNotExist(err) {
		t.Fatal("Clear left the pair behind")
	}
}

func TestPreviewYTMUsesCacheAndSkipsPersistOnMiss(t *testing.T) {
	data := fixtureBytes(t)
	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)

	cacheDir := t.TempDir()
	tc, err := trackcache.Open(cacheDir, int64(len(data)*8))
	if err != nil {
		t.Fatal(err)
	}
	if err := tc.Put("prev_hit", data); err != nil {
		t.Fatal(err)
	}

	var resolveCalls atomic.Int32
	index := newYTMIndex()
	index.put(ytmTrack{ID: "prev_hit", Title: "Cached Preview", Artist: "Artist", DurationMs: 2000})
	index.put(ytmTrack{ID: "prev_miss", Title: "Uncached Preview", Artist: "Artist", DurationMs: 2000})
	p := &ytmProvider{
		index:    index,
		tracks:   tc,
		http:     srv.Client(),
		seamless: true,
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			resolveCalls.Add(1)

			return ytmStreams(srv.URL+"/media", time.Now().Add(time.Hour)), nil
		},
	}
	previewProv := previewAudioProvider{inner: p}

	// 1. Cache hit under preview reads directly from trackcache with zero network calls.
	hitSrc, err := previewProv.Open(context.Background(), "ytm:prev_hit")
	if err != nil {
		t.Fatalf("preview cache hit Open: %v", err)
	}
	hitDec, err := hitSrc.Opener(nil)
	if err != nil {
		t.Fatalf("preview cache hit Opener: %v", err)
	}
	pcm := make([]float32, 512)
	if n, rerr := hitDec.ReadFrames(pcm); rerr != nil || n == 0 {
		t.Fatalf("preview cache hit ReadFrames = (%d, %v), want frames > 0", n, rerr)
	}
	_ = hitDec.Close()
	if resolveCalls.Load() != 0 || httpHits.Load() != 0 {
		t.Fatalf("preview cache hit touched network: resolve=%d http=%d", resolveCalls.Load(), httpHits.Load())
	}

	// 2. Cache miss under preview downloads and even completes Upgrade, yet does
	//    not persist to trackcache and removes any temp file on Close.
	missSrc, err := previewProv.Open(context.Background(), "ytm:prev_miss")
	if err != nil {
		t.Fatalf("preview cache miss Open: %v", err)
	}
	stop := make(chan struct{})
	missOpenerDec, err := missSrc.Opener(stop)
	if err != nil {
		t.Fatalf("preview cache miss Opener: %v", err)
	}
	upFn, err := missSrc.Upgrade(context.Background())
	if err != nil {
		t.Fatalf("preview cache miss Upgrade: %v", err)
	}
	upDec, err := upFn(nil)
	if err != nil {
		t.Fatalf("preview cache miss upgrade opener: %v", err)
	}
	_ = missOpenerDec.Close()
	_ = upDec.Close()
	close(stop)
	time.Sleep(50 * time.Millisecond)
	if tc.Has("prev_miss") {
		t.Fatal("preview stream was persisted to trackcache")
	}
	if left, _ := filepath.Glob(filepath.Join(cacheDir, "*.tmp*")); len(left) != 0 {
		t.Fatalf("preview temp files left behind: %v", left)
	}

	// 3. Normal playback without Upgrade does not persist; with Upgrade it caches.
	noUpSrc, err := p.Open(context.Background(), "ytm:prev_miss")
	if err != nil {
		t.Fatalf("normal no-upgrade Open: %v", err)
	}
	noUpStop := make(chan struct{})
	noUpDec, err := noUpSrc.Opener(noUpStop)
	if err != nil {
		t.Fatalf("normal no-upgrade Opener: %v", err)
	}
	if n, rerr := noUpDec.ReadFrames(pcm); rerr != nil || n == 0 {
		t.Fatalf("normal no-upgrade ReadFrames = (%d, %v)", n, rerr)
	}
	_ = noUpDec.Close()
	close(noUpStop)
	time.Sleep(50 * time.Millisecond)
	if tc.Has("prev_miss") {
		t.Fatal("un-upgraded normal playback persisted to trackcache")
	}

	fullSrc, err := p.Open(context.Background(), "ytm:prev_miss")
	if err != nil {
		t.Fatalf("normal full Open: %v", err)
	}
	fullStop := make(chan struct{})
	fullDec, err := fullSrc.Opener(fullStop)
	if err != nil {
		t.Fatalf("normal full Opener: %v", err)
	}
	fullUpFn, err := fullSrc.Upgrade(context.Background())
	if err != nil {
		t.Fatalf("normal full Upgrade: %v", err)
	}
	fullUpDec, err := fullUpFn(nil)
	if err != nil {
		t.Fatalf("normal full upgrade opener: %v", err)
	}
	_ = fullDec.Close()
	_ = fullUpDec.Close()
	close(fullStop)

	deadline := time.Now().Add(2 * time.Second)
	for !tc.Has("prev_miss") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !tc.Has("prev_miss") {
		t.Fatal("upgraded normal playback was not persisted to trackcache")
	}
}

func TestYTMProviderAbortedDownloadDoesNotCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	tc, err := trackcache.Open(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	p := &ytmProvider{
		index:    newYTMIndex(),
		tracks:   tc,
		http:     srv.Client(),
		seamless: true,
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return ytmStreams(srv.URL+"/fail", time.Now().Add(time.Hour)), nil
		},
	}

	src, err := p.Open(context.Background(), "ytm:broken1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := src.Upgrade(context.Background()); err == nil {
		t.Fatal("expected failed download error")
	}
	if tc.Has("broken1") || tc.Stats().Count != 0 {
		t.Fatalf("failed download polluted trackcache: %+v", tc.Stats())
	}
}

func TestYTMIndexPutPreservesDurationAndTrackCacheHitProbesFromFile(t *testing.T) {
	data := fixtureBytes(t)
	tc, err := trackcache.Open(t.TempDir(), int64(len(data)*4))
	if err != nil {
		t.Fatal(err)
	}
	if err := tc.Put("cached_zero_dur", data); err != nil {
		t.Fatal(err)
	}

	index := newYTMIndex()
	index.put(ytmTrack{ID: "cached_zero_dur", Title: "Song", Artist: "Artist", DurationMs: 180000})
	// A later put with DurationMs == 0 (e.g. search hit or stale hydrateSongMeta)
	// must not erase the known duration.
	index.put(ytmTrack{ID: "cached_zero_dur", Album: "Album", DurationMs: 0})
	if got, _ := index.lookup("ytm:cached_zero_dur"); got.DurationMs != 180000 {
		t.Fatalf("DurationMs after zero-duration put = %d, want 180000", got.DurationMs)
	}

	// Even when a cached track has no duration in ytmIndex at all (e.g. after a
	// restart or from a search hit that carried DurationMs == 0), Open on a
	// trackcache hit must populate Source.Probe from the cached WebM file.
	freshIndex := newYTMIndex()
	freshIndex.put(ytmTrack{ID: "cached_zero_dur", Title: "Song", Artist: "Artist", DurationMs: 0})
	p := &ytmProvider{
		index:    freshIndex,
		tracks:   tc,
		seamless: true,
	}

	src, err := p.Open(context.Background(), "ytm:cached_zero_dur")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.Probe == nil {
		t.Fatal("cached source has nil Probe when DurationMs == 0")
	}
	dec, err := src.Opener(nil)
	if err != nil {
		t.Fatalf("Opener: %v", err)
	}
	defer dec.Close()

	info, err := src.Probe(core.DurationProbe)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.TotalFrames <= 0 {
		t.Fatalf("probed TotalFrames = %d, want > 0 from cached WebM file", info.TotalFrames)
	}
	if got, _ := freshIndex.lookup("ytm:cached_zero_dur"); got.DurationMs <= 0 {
		t.Fatalf("DurationMs in index after cached open = %d, want > 0", got.DurationMs)
	}
}

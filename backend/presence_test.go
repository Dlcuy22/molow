package backend

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/discordrpc"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

// TestPresenceTrackRemoteCarriesBothButtons pins the remote mapping: the title
// is the details line, the artist the state line, the album is the cover
// tooltip, and the two links point at the track and the project.
func TestPresenceTrackRemoteCarriesBothButtons(t *testing.T) {
	snap := Snapshot{
		Path:     "ytm:abc123",
		Title:    "A Song",
		Artist:   "An Artist",
		Album:    "An Album",
		Duration: 200000,
	}

	got := presenceTrack(snap, "https://cover", "https://avatar")

	if got.Title != "A Song" || got.Artist != "An Artist" {
		t.Fatalf("title/artist = %q/%q, want the track's", got.Title, got.Artist)
	}
	if got.LargeImage != "https://cover" || got.SmallImage != "https://avatar" {
		t.Fatalf("images = %q/%q, want the supplied urls", got.LargeImage, got.SmallImage)
	}
	if got.LargeText != "An Album" || got.SmallText != "An Artist" {
		t.Fatalf("tooltips = %q/%q, want album/artist", got.LargeText, got.SmallText)
	}
	if got.DurationMs != 200000 {
		t.Fatalf("DurationMs = %d, want 200000", got.DurationMs)
	}
	if got.ActivityType != 2 {
		t.Fatalf("ActivityType = %d, want 2 (Listening)", got.ActivityType)
	}
	if len(got.Buttons) != 2 {
		t.Fatalf("buttons = %d, want 2", len(got.Buttons))
	}
	if got.Buttons[0].URL != "https://music.youtube.com/watch?v=abc123" {
		t.Fatalf("listen url = %q", got.Buttons[0].URL)
	}
}

// TestPresenceTrackLocalHasNoListenButton pins the local case: a file has no
// watch page, so only the project link is offered.
func TestPresenceTrackLocalHasNoListenButton(t *testing.T) {
	snap := Snapshot{Path: "/music/a.opus", Title: "Local", Artist: "Me"}

	got := presenceTrack(snap, "", "")

	if len(got.Buttons) != 1 {
		t.Fatalf("buttons = %d, want 1", len(got.Buttons))
	}
	if got.Buttons[0].URL != projectURL {
		t.Fatalf("button url = %q, want the project url", got.Buttons[0].URL)
	}
}

// TestTrimArtistTopic pins the suffix rule across the shapes it must handle.
func TestTrimArtistTopic(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"kessoku band - Topic", "kessoku band"},
		{"kessoku band - topic", "kessoku band"},
		{"  kessoku band - Topic  ", "kessoku band"},
		{"kessoku band", "kessoku band"},
		{"Eve", "Eve"},
		// A real name that merely contains the word is left alone.
		{"Topic", "Topic"},
		{"A Topic Band", "A Topic Band"},
		// A name that is only the suffix would trim to empty, so it is kept.
		{"- Topic", "- Topic"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := trimArtistTopic(tc.in); got != tc.want {
			t.Errorf("trimArtistTopic(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestAlbumForCachesTheLookup pins the album resolver: it calls the watch
// endpoint once, caches the name, and does not call again.
func TestAlbumForCachesTheLookup(t *testing.T) {
	index := newYTMIndex()
	index.put(ytmTrack{ID: "abc123", Title: "A Song", Artist: "An Artist"})

	calls := 0
	p := &ytmProvider{
		index: index,
		loadSong: func(_ context.Context, _ string) (*ytm.Song, error) {
			calls++

			return &ytm.Song{ID: "abc123", Album: &ytm.Playlist{Name: "An Album"}}, nil
		},
	}

	if got := p.albumFor(context.Background(), "ytm:abc123"); got != "An Album" {
		t.Fatalf("albumFor = %q, want An Album", got)
	}
	if got := p.albumFor(context.Background(), "ytm:abc123"); got != "An Album" {
		t.Fatalf("second albumFor = %q, want An Album", got)
	}
	if calls != 1 {
		t.Fatalf("loadSong calls = %d, want 1 (cached)", calls)
	}
}

// TestYtmFirstArtistIDSkipsBlanks pins the avatar key: the first credit with an
// id wins, so an unnamed credit before it does not blank the lookup.
func TestYtmFirstArtistIDSkipsBlanks(t *testing.T) {
	if got := ytmFirstArtistID(nil); got != "" {
		t.Fatalf("empty = %q, want \"\"", got)
	}

	artists := []ytm.Artist{{Name: "No Id"}, {ID: "UC123", Name: "Has Id"}}
	if got := ytmFirstArtistID(artists); got != "UC123" {
		t.Fatalf("first id = %q, want UC123", got)
	}
}

// TestDiscordEnabledRoundTrips pins the persistence: the choice survives a
// restart through the settings document, and a fresh install defaults to off.
func TestDiscordEnabledRoundTrips(t *testing.T) {
	isolateConfig(t)

	if loadAppSettings(quietLog, "loaded").Discord.Enabled {
		t.Fatal("default should be off")
	}

	def := defaultAppSettings()
	def.Discord.Enabled = true
	if err := saveAppSettings(quietLog, def); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !loadAppSettings(quietLog, "reloaded").Discord.Enabled {
		t.Fatal("enabled state did not persist")
	}

	def.Discord.Enabled = false
	if err := saveAppSettings(quietLog, def); err != nil {
		t.Fatalf("save off: %v", err)
	}
	if loadAppSettings(quietLog, "reloaded").Discord.Enabled {
		t.Fatal("disabled state did not persist")
	}
}

type fakePresenceManager struct {
	mu           sync.Mutex
	updates      []discordrpc.TrackInfo
	clears       int
	starts       int
	stops        int
	disconnected bool
	onStart      func()
	onStop       func()
}

func (f *fakePresenceManager) Start() {
	f.mu.Lock()
	f.disconnected = false
	f.starts++
	hook := f.onStart
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
}
func (f *fakePresenceManager) Stop() {
	f.mu.Lock()
	f.disconnected = true
	f.stops++
	hook := f.onStop
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
}
func (f *fakePresenceManager) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return !f.disconnected
}
func (f *fakePresenceManager) Clear() {
	f.mu.Lock()
	f.clears++
	f.mu.Unlock()
}
func (f *fakePresenceManager) Update(info discordrpc.TrackInfo) {
	f.mu.Lock()
	f.updates = append(f.updates, info)
	f.mu.Unlock()
}
func (f *fakePresenceManager) snapshot() []discordrpc.TrackInfo {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]discordrpc.TrackInfo(nil), f.updates...)
}
func (f *fakePresenceManager) stats() (starts, stops, clears int, connected bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.starts, f.stops, f.clears, !f.disconnected
}

// TestSyncPresenceStreamedUsesCachedLinksWithoutPlaceholder pins the hot path:
// when a streamed track's cover URL and artist avatar are already cached, the
// very first presence update carries both links and never flashes default assets.
func TestSyncPresenceStreamedUsesCachedLinksWithoutPlaceholder(t *testing.T) {
	index := newYTMIndex()
	index.put(ytmTrack{
		ID:           "vid1",
		Title:        "Mesmerizer",
		Artist:       "32ki",
		Album:        "Mesmerizer",
		ThumbnailURL: "https://lh3.googleusercontent.com/cover",
		ArtistID:     "UCartist1",
	})
	prov := &ytmProvider{
		index:   index,
		artists: newYTMArtistIndex(),
	}
	prov.artists.put("UCartist1", "https://lh3.googleusercontent.com/avatar")

	mgr := &fakePresenceManager{}
	svc := &PlayerService{
		ctx:     context.Background(),
		ytm:     index,
		ytmProv: prov,
		presence: presenceState{
			enabled: true,
			manager: mgr,
		},
	}

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "ytm:vid1",
		Title:  "Mesmerizer",
		Artist: "32ki",
		Album:  "Mesmerizer",
	})
	svc.presence.wg.Wait()

	updates := mgr.snapshot()
	if len(updates) != 1 {
		t.Fatalf("updates = %d, want 1 (%+v)", len(updates), updates)
	}
	if updates[0].LargeImage != "https://lh3.googleusercontent.com/cover" || updates[0].SmallImage != "https://lh3.googleusercontent.com/avatar" {
		t.Fatalf("assets = %q / %q, want cached direct links", updates[0].LargeImage, updates[0].SmallImage)
	}
}

// TestSyncPresenceStreamedHydratesFromSQLiteAfterRestart verifies a catalogued
// YTM track played after restart restores its persisted thumbnail_url and
// artist_id without calling loadSong or sending default assets.
func TestSyncPresenceStreamedHydratesFromSQLiteAfterRestart(t *testing.T) {
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddLibrary(library.Library{
		ID: "local:ytm", Kind: library.KindLocal, Name: "Imported",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertRemoteTrack("local:ytm", library.KindYTM, sqlite.TrackRow{
		NativeID:     "vid2",
		Title:        "Mesmerizer",
		Artist:       "32ki",
		Album:        "Mesmerizer",
		ThumbnailURL: "https://lh3.googleusercontent.com/persisted",
		ArtistID:     "UCartist2",
	}); err != nil {
		t.Fatal(err)
	}

	loadSongCalls := 0
	index := newYTMIndex()
	prov := &ytmProvider{
		index:   index,
		artists: newYTMArtistIndex(),
		loadSong: func(context.Context, string) (*ytm.Song, error) {
			loadSongCalls++
			return nil, errors.New("unexpected loadSong")
		},
	}
	prov.artists.put("UCartist2", "https://lh3.googleusercontent.com/avatar2")

	mgr := &fakePresenceManager{}
	svc := &PlayerService{
		ctx:      context.Background(),
		ytm:      index,
		ytmProv:  prov,
		libStore: store,
		presence: presenceState{
			enabled: true,
			manager: mgr,
		},
	}
	prov.catalogTrack = svc.catalogYTMTrack

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "ytm:vid2",
		Title:  "Mesmerizer",
		Artist: "32ki",
		Album:  "Mesmerizer",
	})
	svc.presence.wg.Wait()

	if loadSongCalls != 0 {
		t.Fatalf("loadSong called %d times, want 0", loadSongCalls)
	}
	updates := mgr.snapshot()
	if len(updates) != 1 {
		t.Fatalf("updates = %d, want 1 (%+v)", len(updates), updates)
	}
	if updates[0].LargeImage != "https://lh3.googleusercontent.com/persisted" || updates[0].SmallImage != "https://lh3.googleusercontent.com/avatar2" {
		t.Fatalf("assets = %q / %q", updates[0].LargeImage, updates[0].SmallImage)
	}
}

// TestSyncPresenceStreamedPreMigrationHydratesWithoutPlaceholder verifies a
// pre-migration catalogued YTM track (missing thumbnail_url/artist_id) skips
// the empty placeholder, hydrates all fields in one loadSong call, backfills
// SQLite, and publishes real artwork.
func TestSyncPresenceStreamedPreMigrationHydratesWithoutPlaceholder(t *testing.T) {
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.AddLibrary(library.Library{
		ID: "local:ytm", Kind: library.KindLocal, Name: "Imported",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertRemoteTrack("local:ytm", library.KindYTM, sqlite.TrackRow{
		NativeID: "vid3",
		Title:    "Mesmerizer",
		Artist:   "32ki",
	}); err != nil {
		t.Fatal(err)
	}

	loadSongCalls := 0
	index := newYTMIndex()
	prov := &ytmProvider{
		index:   index,
		artists: newYTMArtistIndex(),
		loadSong: func(context.Context, string) (*ytm.Song, error) {
			loadSongCalls++
			return &ytm.Song{
				ID:        "vid3",
				Thumbnail: &ytm.ThumbnailProvider{UrlA: "https://lh3.googleusercontent.com/hydrated"},
				Artists:   []ytm.Artist{{ID: "UCartist3", Name: "32ki"}},
				Album:     &ytm.Playlist{Name: "Mesmerizer EP"},
			}, nil
		},
		loadArtist: func(context.Context, string) (*ytm.Artist, error) {
			return &ytm.Artist{
				ID:        "UCartist3",
				Thumbnail: &ytm.ThumbnailProvider{UrlA: "https://lh3.googleusercontent.com/avatar3"},
			}, nil
		},
	}

	mgr := &fakePresenceManager{}
	svc := &PlayerService{
		ctx:      context.Background(),
		ytm:      index,
		ytmProv:  prov,
		libStore: store,
		presence: presenceState{
			enabled: true,
			manager: mgr,
		},
	}
	prov.catalogTrack = svc.catalogYTMTrack
	prov.saveRemoteMeta = svc.backfillYTMTrackMeta

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "ytm:vid3",
		Title:  "Mesmerizer",
		Artist: "32ki",
	})
	svc.presence.wg.Wait()

	if loadSongCalls != 1 {
		t.Fatalf("loadSong called %d times, want 1", loadSongCalls)
	}
	updates := mgr.snapshot()
	if len(updates) != 1 {
		t.Fatalf("updates = %d, want 1 (no placeholder send): %+v", len(updates), updates)
	}
	u := updates[0]
	if u.LargeImage != "https://lh3.googleusercontent.com/hydrated" || u.SmallImage != "https://lh3.googleusercontent.com/avatar3" || u.LargeText != "Mesmerizer EP" {
		t.Fatalf("update = %+v", u)
	}

	meta, ok, err := store.TrackRemoteMeta("ytm:vid3")
	if err != nil || !ok || meta.ThumbnailURL != "https://lh3.googleusercontent.com/hydrated" || meta.ArtistID != "UCartist3" {
		t.Fatalf("SQLite backfill = (%+v, %v, %v)", meta, ok, err)
	}
}

// TestSyncPresenceStreamedFallbackStillAvoidsDefaultLargeAsset verifies that
// even if loadSong fails offline, a streamed track falls back to YouTube's
// deterministic thumbnail URL rather than the default application icon.
func TestSyncPresenceStreamedFallbackStillAvoidsDefaultLargeAsset(t *testing.T) {
	index := newYTMIndex()
	prov := &ytmProvider{
		index:   index,
		artists: newYTMArtistIndex(),
		loadSong: func(context.Context, string) (*ytm.Song, error) {
			return nil, errors.New("offline")
		},
	}

	mgr := &fakePresenceManager{}
	svc := &PlayerService{
		ctx:     context.Background(),
		ytm:     index,
		ytmProv: prov,
		presence: presenceState{
			enabled: true,
			manager: mgr,
		},
	}

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "ytm:INnieyJ_QPE",
		Title:  "Mesmerizer",
		Artist: "32ki",
	})
	svc.presence.wg.Wait()

	updates := mgr.snapshot()
	if len(updates) != 1 {
		t.Fatalf("updates = %d, want 1 (%+v)", len(updates), updates)
	}
	want := "https://i.ytimg.com/vi/INnieyJ_QPE/hqdefault.jpg"
	if updates[0].LargeImage != want {
		t.Fatalf("LargeImage = %q, want %q", updates[0].LargeImage, want)
	}
}

func TestSyncPresenceUpgradesVideoStillURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/vi/vidHD/maxresdefault.jpg" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	index := newYTMIndex()
	index.put(ytmTrack{
		ID:             "vidHD",
		Title:          "Video Track",
		Artist:         "Artist",
		ThumbnailURL:   srv.URL + "/vi/vidHD/hqdefault.jpg?sqp=signed",
		ArtistID:       "UC1",
		ArtistThumbURL: "https://lh3.googleusercontent.com/avatar1",
		AlbumLoaded:    true,
	})
	prov := &ytmProvider{
		index:   index,
		artists: newYTMArtistIndex(),
		http:    srv.Client(),
	}
	mgr := &fakePresenceManager{}
	svc := &PlayerService{
		ctx:     context.Background(),
		ytm:     index,
		ytmProv: prov,
		presence: presenceState{
			enabled: true,
			manager: mgr,
		},
	}

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "ytm:vidHD",
		Title:  "Video Track",
		Artist: "Artist",
	})
	svc.presence.wg.Wait()

	updates := mgr.snapshot()
	if len(updates) == 0 {
		t.Fatal("expected at least one presence update")
	}
	want := srv.URL + "/vi/vidHD/maxresdefault.jpg"
	if got := updates[len(updates)-1].LargeImage; got != want {
		t.Fatalf("final LargeImage = %q, want %q", got, want)
	}
}

func newIdleTestService(mgr presenceManager, now *time.Time) *PlayerService {
	index := newYTMIndex()
	index.put(ytmTrack{
		ID:             "vid1",
		Title:          "Track A",
		Artist:         "Artist A",
		Album:          "Album A",
		ThumbnailURL:   "https://lh3.googleusercontent.com/cover1",
		ArtistID:       "UC1",
		ArtistThumbURL: "https://lh3.googleusercontent.com/avatar1",
		AlbumLoaded:    true,
	})
	index.put(ytmTrack{
		ID:             "vid2",
		Title:          "Track B",
		Artist:         "Artist B",
		Album:          "Album B",
		ThumbnailURL:   "https://lh3.googleusercontent.com/cover2",
		ArtistID:       "UC2",
		ArtistThumbURL: "https://lh3.googleusercontent.com/avatar2",
		AlbumLoaded:    true,
	})

	return &PlayerService{
		ctx: context.Background(),
		ytm: index,
		presence: presenceState{
			enabled: true,
			manager: mgr,
			now:     func() time.Time { return *now },
		},
	}
}

func TestSyncPresenceIdleDisconnectsAndReconnectsOnPlay(t *testing.T) {
	now := time.Date(2026, 11, 26, 4, 0, 0, 0, time.UTC)
	mgr := &fakePresenceManager{}
	svc := newIdleTestService(mgr, &now)

	trackA := Snapshot{State: "playing", Path: "ytm:vid1", Title: "Track A", Artist: "Artist A", Album: "Album A"}
	svc.syncPresence(trackA)
	svc.presence.wg.Wait()
	if got := len(mgr.snapshot()); got != 1 {
		t.Fatalf("initial updates = %d, want 1", got)
	}

	pausedA := trackA
	pausedA.State = "paused"
	svc.syncPresence(pausedA)

	now = now.Add(4*time.Minute + 59*time.Second)
	svc.syncPresence(pausedA)
	svc.presence.wg.Wait()
	if _, stops, _, _ := mgr.stats(); stops != 0 {
		t.Fatalf("stops before timeout = %d, want 0", stops)
	}
	if st := svc.DiscordStatus(); !st.Enabled || !st.Connected {
		t.Fatalf("status before timeout = %+v, want enabled & connected", st)
	}

	now = now.Add(1 * time.Second)
	svc.syncPresence(pausedA)
	svc.presence.wg.Wait()
	if _, stops, clears, _ := mgr.stats(); stops != 1 || clears != 1 {
		t.Fatalf("stops/clears at timeout = %d/%d, want 1/1", stops, clears)
	}
	if st := svc.DiscordStatus(); !st.Enabled || st.Connected {
		t.Fatalf("status after timeout = %+v, want enabled & disconnected", st)
	}

	now = now.Add(1 * time.Minute)
	svc.syncPresence(pausedA)
	svc.presence.wg.Wait()
	if _, stops, _, _ := mgr.stats(); stops != 1 {
		t.Fatalf("duplicate stops while idle = %d, want 1", stops)
	}

	now = now.Add(1 * time.Minute)
	svc.syncPresence(trackA)
	svc.presence.wg.Wait()
	if starts, stops, _, connected := mgr.stats(); starts != 1 || stops != 1 || !connected {
		t.Fatalf("stats after play = starts=%d stops=%d connected=%v, want 1/1/true", starts, stops, connected)
	}
	if st := svc.DiscordStatus(); !st.Enabled || !st.Connected {
		t.Fatalf("status after play = %+v, want enabled & connected", st)
	}
	if got := len(mgr.snapshot()); got != 2 {
		t.Fatalf("updates after reconnect = %d, want 2", got)
	}
}

func TestSyncPresenceResumeResetsIdleTimer(t *testing.T) {
	now := time.Date(2026, 11, 26, 4, 0, 0, 0, time.UTC)
	mgr := &fakePresenceManager{}
	svc := newIdleTestService(mgr, &now)

	playing := Snapshot{State: "playing", Path: "ytm:vid1", Title: "Track A", Artist: "Artist A"}
	paused := playing
	paused.State = "paused"

	svc.syncPresence(playing)
	svc.syncPresence(paused)

	now = now.Add(4 * time.Minute)
	svc.syncPresence(playing)

	now = now.Add(1 * time.Minute)
	svc.syncPresence(paused)

	now = now.Add(4*time.Minute + 59*time.Second)
	svc.syncPresence(paused)
	svc.presence.wg.Wait()
	if _, stops, _, _ := mgr.stats(); stops != 0 {
		t.Fatalf("stops before second timeout = %d, want 0", stops)
	}

	now = now.Add(1 * time.Second)
	svc.syncPresence(paused)
	svc.presence.wg.Wait()
	if _, stops, _, _ := mgr.stats(); stops != 1 {
		t.Fatalf("stops at second timeout = %d, want 1", stops)
	}
}

func TestSyncPresenceStoppedIdleDisconnectsAndReconnectsOnNewTrack(t *testing.T) {
	now := time.Date(2026, 11, 26, 4, 0, 0, 0, time.UTC)
	mgr := &fakePresenceManager{}
	svc := newIdleTestService(mgr, &now)

	svc.syncPresence(Snapshot{State: "playing", Path: "ytm:vid1", Title: "Track A", Artist: "Artist A"})
	svc.syncPresence(Snapshot{State: "stopped"})

	now = now.Add(5 * time.Minute)
	svc.syncPresence(Snapshot{State: "stopped"})
	svc.presence.wg.Wait()
	if _, stops, _, _ := mgr.stats(); stops != 1 {
		t.Fatalf("stops after stopped idle = %d, want 1", stops)
	}

	svc.syncPresence(Snapshot{State: "playing", Path: "ytm:vid2", Title: "Track B", Artist: "Artist B"})
	svc.presence.wg.Wait()
	if starts, _, _, connected := mgr.stats(); starts != 1 || !connected {
		t.Fatalf("stats after new track = starts=%d connected=%v, want 1/true", starts, connected)
	}
	updates := mgr.snapshot()
	if len(updates) != 2 || updates[1].Title != "Track B" {
		t.Fatalf("updates = %+v, want Track B as second update", updates)
	}
}

func TestSyncPresenceIdleDisconnectAndPlaySerializeLifecycle(t *testing.T) {
	now := time.Date(2026, 11, 26, 4, 0, 0, 0, time.UTC)
	var inFlight atomic.Int32
	var overlapped atomic.Bool
	stopStarted := make(chan struct{})
	var stopOnce sync.Once

	mgr := &fakePresenceManager{
		onStop: func() {
			if inFlight.Add(1) != 1 {
				overlapped.Store(true)
			}
			stopOnce.Do(func() { close(stopStarted) })
			time.Sleep(20 * time.Millisecond)
			inFlight.Add(-1)
		},
		onStart: func() {
			if inFlight.Add(1) != 1 {
				overlapped.Store(true)
			}
			inFlight.Add(-1)
		},
	}
	svc := newIdleTestService(mgr, &now)

	playing := Snapshot{State: "playing", Path: "ytm:vid1", Title: "Track A", Artist: "Artist A"}
	paused := playing
	paused.State = "paused"

	svc.syncPresence(playing)
	svc.syncPresence(paused)

	now = now.Add(5 * time.Minute)
	svc.syncPresence(paused)
	<-stopStarted
	svc.syncPresence(playing)
	svc.presence.wg.Wait()

	if overlapped.Load() {
		t.Fatal("Stop and Start overlapped")
	}
	if starts, stops, _, connected := mgr.stats(); starts != 1 || stops != 1 || !connected {
		t.Fatalf("stats = starts=%d stops=%d connected=%v, want 1/1/true", starts, stops, connected)
	}
	if got := len(mgr.snapshot()); got != 2 {
		t.Fatalf("updates = %d, want 2", got)
	}
}

func TestSyncPresenceStopDiscordPreventsReconnectOnPlay(t *testing.T) {
	now := time.Date(2026, 11, 26, 4, 0, 0, 0, time.UTC)
	mgr := &fakePresenceManager{}
	svc := newIdleTestService(mgr, &now)

	playing := Snapshot{State: "playing", Path: "ytm:vid1", Title: "Track A", Artist: "Artist A"}
	paused := playing
	paused.State = "paused"

	svc.syncPresence(playing)
	svc.syncPresence(paused)
	now = now.Add(5 * time.Minute)
	svc.syncPresence(paused)
	svc.presence.wg.Wait()

	svc.stopDiscord()
	svc.syncPresence(playing)
	svc.presence.wg.Wait()

	if starts, _, _, _ := mgr.stats(); starts != 0 {
		t.Fatalf("starts after stopDiscord = %d, want 0", starts)
	}
	if st := svc.DiscordStatus(); st.Enabled || st.Connected {
		t.Fatalf("status after stopDiscord = %+v, want disabled & disconnected", st)
	}
}

type fakeImageUploader struct {
	mu      sync.Mutex
	byRaw   int
	byID    int
	lastID  string
	lastRaw []byte
	url     string
	err     error
}

func (f *fakeImageUploader) GetImageURL(_ context.Context, raw []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byRaw++
	f.lastRaw = append([]byte(nil), raw...)

	return f.url, f.err
}

func (f *fakeImageUploader) GetImageURLByID(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID++
	f.lastID = id

	return f.url, f.err
}

func testCoverBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 0xaa, G: 0x44, B: 0x88, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode cover: %v", err)
	}

	return buf.Bytes()
}

// TestSyncPresenceLocalFallsBackToResolveMetaWhenSnapshotCoverEmpty verifies
// that when a local track starts and the engine has not yet populated
// Meta.Tags.Cover on TrackChanged, presence still resolves the embedded cover
// from disk and uploads it.
func TestSyncPresenceLocalFallsBackToResolveMetaWhenSnapshotCoverEmpty(t *testing.T) {
	cover := testCoverBytes(t)
	fp := newFakePlayer()
	fp.mu.Lock()
	fp.state = molo.Playing
	fp.path = "/music/track.flac"
	fp.meta = meta.Meta{Path: "/music/track.flac"}
	fp.mu.Unlock()

	mgr := &fakePresenceManager{}
	up := &fakeImageUploader{url: "https://tmpfiles.org/dl/123/art.jpg"}
	resolveCalls := 0
	svc := &PlayerService{
		ctx:    context.Background(),
		player: fp,
		presence: presenceState{
			enabled:  true,
			manager:  mgr,
			uploader: up,
			resolveMeta: func(_ context.Context, path string) (*meta.Meta, error) {
				resolveCalls++
				return &meta.Meta{
					Path: path,
					Tags: meta.Tags{Cover: cover},
				}, nil
			},
		},
	}

	svc.syncPresence(Snapshot{
		State:  "playing",
		Path:   "/music/track.flac",
		Title:  "Obscure",
		Artist: "TUYU",
	})
	svc.presence.wg.Wait()

	if resolveCalls != 1 {
		t.Fatalf("resolveMeta calls = %d, want 1", resolveCalls)
	}
	if up.byRaw != 1 || !bytes.Equal(up.lastRaw, cover) {
		t.Fatalf("upload byRaw=%d len=%d, want 1 with cover bytes", up.byRaw, len(up.lastRaw))
	}
	updates := mgr.snapshot()
	if len(updates) != 2 {
		t.Fatalf("updates = %d, want 2 (%+v)", len(updates), updates)
	}
	if updates[0].LargeImage != "" {
		t.Fatalf("first LargeImage = %q, want empty placeholder", updates[0].LargeImage)
	}
	if updates[1].LargeImage != "https://tmpfiles.org/dl/123/art.jpg" {
		t.Fatalf("second LargeImage = %q, want uploaded url", updates[1].LargeImage)
	}
}

// TestSyncPresenceLocalUsesCachedArtworkStoreByCoverID verifies that when
// CoverID is already cached in the artwork store, presence uploads directly by
// ID without waiting on engine tags or re-reading the audio file.
func TestSyncPresenceLocalUsesCachedArtworkStoreByCoverID(t *testing.T) {
	art, err := artwork.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := art.Put(testCoverBytes(t))
	if err != nil {
		t.Fatal(err)
	}

	fp := newFakePlayer()
	fp.mu.Lock()
	fp.state = molo.Playing
	fp.path = "/music/cached.flac"
	fp.meta = meta.Meta{Path: "/music/cached.flac"}
	fp.mu.Unlock()

	mgr := &fakePresenceManager{}
	up := &fakeImageUploader{url: "https://tmpfiles.org/dl/456/art.jpg"}
	svc := &PlayerService{
		ctx:    context.Background(),
		player: fp,
		art:    art,
		presence: presenceState{
			enabled:  true,
			manager:  mgr,
			uploader: up,
			resolveMeta: func(context.Context, string) (*meta.Meta, error) {
				t.Fatal("resolveMeta should not be called when CoverID is cached")
				return nil, nil
			},
		},
	}

	svc.syncPresence(Snapshot{
		State:   "playing",
		Path:    "/music/cached.flac",
		Title:   "Cached",
		Artist:  "TUYU",
		CoverID: id,
	})
	svc.presence.wg.Wait()

	if up.byID != 1 || up.lastID != id || up.byRaw != 0 {
		t.Fatalf("uploader counts byID=%d (%q) byRaw=%d, want 1 (%q) / 0", up.byID, up.lastID, up.byRaw, id)
	}
	updates := mgr.snapshot()
	if len(updates) != 2 || updates[1].LargeImage != "https://tmpfiles.org/dl/456/art.jpg" {
		t.Fatalf("updates = %+v, want uploaded url on second update", updates)
	}
}

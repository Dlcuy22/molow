package backend

import (
	"context"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

func historyTestService(t *testing.T) (*PlayerService, *sqlite.Store) {
	t.Helper()
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.AddLibrary(library.Library{
		ID: "local:ytm", Kind: library.KindLocal, Name: "Imported",
	}); err != nil {
		t.Fatal(err)
	}
	svc := &PlayerService{
		ctx:             context.Background(),
		ytm:             newYTMIndex(),
		libStore:        store,
		sources:         newAudioRouter(),
		activeLibraryID: "local:ytm",
		appSettings:     defaultAppSettings(),
	}
	return svc, store
}

func TestRecordHistoryPlayLinksCatalogueTrack(t *testing.T) {
	svc, store := historyTestService(t)
	if _, err := store.UpsertRemoteTrack("local:ytm", library.KindYTM, sqlite.TrackRow{
		NativeID: "vid2", Title: "Mesmerizer", Artist: "32ki", Album: "Mesmerizer",
		ThumbnailURL: "https://example.com/thumb.jpg",
	}); err != nil {
		t.Fatal(err)
	}

	svc.ytm.put(ytmTrack{
		ID: "vid2", Title: "Mesmerizer", ThumbnailURL: "https://example.com/thumb.jpg",
	})
	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:vid2", Title: "Mesmerizer", Artist: "32ki", Album: "Mesmerizer",
		DurationMs: 240_000,
	}, 120_000, time.Now())

	page, total, err := store.HistoryPage("local:ytm", 10, 0)
	if err != nil || total != 1 || len(page) != 1 {
		t.Fatalf("history = %+v total %d err %v, want one row", page, total, err)
	}
	ev := page[0]
	if ev.TrackID == 0 {
		t.Fatalf("event not linked to catalogue track: %+v", ev)
	}
	if !ev.Completed {
		t.Fatalf("120s of 240s should complete: %+v", ev)
	}
	if ev.ImageURL != "https://example.com/thumb.jpg" {
		t.Fatalf("image_url = %q, want catalogue thumbnail", ev.ImageURL)
	}
}

func TestRecordHistoryPlayUpsertsMissingRemoteTrack(t *testing.T) {
	svc, store := historyTestService(t)

	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:newvid", Title: "Fresh", Artist: "Someone", DurationMs: 180_000,
	}, 60_000, time.Now())

	page, total, err := store.HistoryPage("local:ytm", 10, 0)
	if err != nil || total != 1 || len(page) != 1 {
		t.Fatalf("history = %+v total %d err %v, want one row", page, total, err)
	}
	if page[0].TrackID == 0 || page[0].Title != "Fresh" {
		t.Fatalf("event = %+v, want linked Fresh track", page[0])
	}
	if _, ok, err := store.TrackIDForRef("ytm:newvid"); err != nil || !ok {
		t.Fatalf("upserted track lookup = %v %v, want found", ok, err)
	}
}

func TestRecordHistoryPlayBelowThresholdSkips(t *testing.T) {
	svc, store := historyTestService(t)

	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:vid2", Title: "Skip", DurationMs: 180_000,
	}, historyMinPlayedMs-1, time.Now())

	if _, total, err := store.HistoryPage("", 10, 0); err != nil || total != 0 {
		t.Fatalf("total = %d err %v, want no rows below threshold", total, err)
	}
}

func TestPlaybackTrackerFinalizesHistoryOnTrackChange(t *testing.T) {
	svc, store := historyTestService(t)
	startedAt := time.Now().Add(-2 * time.Minute)
	svc.playbackObs.histRef = "ytm:vid2"
	svc.playbackObs.histStartedAt = startedAt
	svc.playbackObs.histListenedMs = 90_000
	svc.playbackObs.histMeta = historyTrackMeta{
		Ref: "ytm:vid2", Title: "Mesmerizer", Artist: "32ki", DurationMs: 240_000,
	}
	svc.playbackObs.lastRef = "ytm:vid2"

	svc.syncPlaybackObserver(Snapshot{
		State: "playing", Path: "ytm:vid3", Title: "Next", Duration: 180_000,
	})

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, total, err := store.HistoryPage("", 10, 0)
		if err == nil && total == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("history total = %d err %v, want the finalized play", total, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPlaybackTrackerPausedHistoryDoesNotAccumulate(t *testing.T) {
	svc, _ := historyTestService(t)
	svc.appSettings.Playback.PauseListenHistory = true
	svc.playbackObs.histRef = "ytm:vid2"
	svc.playbackObs.histListenedMs = 10_000
	svc.playbackObs.histLastTick = time.Now().Add(-time.Second)
	svc.playbackObs.lastRef = "ytm:vid2"
	svc.playbackObs.histMeta = historyTrackMeta{Ref: "ytm:vid2", Title: "Mesmerizer"}

	svc.syncPlaybackObserver(Snapshot{
		State: "playing", Path: "ytm:vid2", Title: "Mesmerizer", Duration: 240_000,
	})

	if got := svc.playbackObs.histListenedMs; got != 10_000 {
		t.Fatalf("listened = %d, want unchanged while history paused", got)
	}
}

func TestParseHistoryBucket(t *testing.T) {
	// Thursday 17 Dec 2026 in local time.
	now := time.Date(2026, 12, 17, 15, 30, 0, 0, time.Local)
	cases := []struct {
		label string
		want  string
		ok    bool
	}{
		{"Today", "2026-12-17", true},
		{"Yesterday", "2026-12-16", true},
		{"This week", "2026-12-14", true},
		{"Last week", "2026-12-07", true},
		{"This month", "2026-12-01", true},
		{"Last month", "2026-11-01", true},
		{"This year", "2026-01-01", true},
		{"Last year", "2025-01-01", true},
		{"3 days ago", "2026-12-14", true},
		{"2 weeks ago", "2026-11-30", true},
		{"5 hours ago", "2026-12-17", true},
		{"January 2026", "2026-01-01", true},
		{"jan 2025", "2025-01-01", true},
		{"Next week", "", false},
		{"", "", false},
		{"garbage", "", false},
	}
	for _, tc := range cases {
		got, ok := parseHistoryBucket(tc.label, now)
		if ok != tc.ok {
			t.Errorf("%q ok = %v, want %v", tc.label, ok, tc.ok)
			continue
		}
		if ok && got.Format("2006-01-02") != tc.want {
			t.Errorf("%q = %s, want %s", tc.label, got.Format("2006-01-02"), tc.want)
		}
	}
}

func historyImportService(t *testing.T) (*PlayerService, *sqlite.Store) {
	t.Helper()
	svc, store := historyTestService(t)
	if _, err := store.AddLibrary(library.Library{
		ID: "ytm_acc123", Kind: library.KindYTM, Name: "YT",
	}); err != nil {
		t.Fatal(err)
	}
	src := &ytmSource{svc: svc, store: store, id: "ytm_acc123"}
	svc.libs = map[string]library.Source{"ytm_acc123": src}
	svc.activeLibraryID = "ytm_acc123"
	return svc, store
}

func TestSyncLibraryHistoryImportsCompletePage(t *testing.T) {
	svc, store := historyImportService(t)
	calls := 0
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.getHistory = func(context.Context) ([]ytm.HistoryEntry, bool, error) {
			calls++
			return []ytm.HistoryEntry{
				{Song: ytm.Song{ID: "vid1", Name: "One", Artists: []ytm.Artist{{Name: "Artist A"}}, DurationMs: 200_000}, PlayedText: "Today", FeedbackToken: "tok1"},
				{Song: ytm.Song{ID: "vid2", Name: "Two", Artists: []ytm.Artist{{Name: "Artist B"}}}, PlayedText: "This week", FeedbackToken: "tok2"},
				{Song: ytm.Song{ID: "vid3", Name: "Three"}, PlayedText: "nonsense label", FeedbackToken: "tok3"},
			}, true, nil
		}
	}

	if err := svc.syncLibraryHistory("ytm_acc123", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	page, total, err := store.HistoryPage("", 10, 0)
	if err != nil || total != 2 || len(page) != 2 {
		t.Fatalf("history = %+v total %d err %v, want 2 imported rows", page, total, err)
	}
	if page[0].Ref != "ytm:ytm_acc123:vid1" || page[0].RemoteToken != "tok1" || page[0].RemoteOrder != 0 {
		t.Fatalf("newest row = %+v, want vid1 tok1 order 0", page[0])
	}
	if page[1].RemoteToken != "tok2" || page[1].RemoteOrder != -1 || page[1].RemoteLabel != "This week" {
		t.Fatalf("second row = %+v, want vid2 tok2 order -1", page[1])
	}
	if page[0].Origin != "ytm" || page[0].Artist != "Artist A" {
		t.Fatalf("row = %+v, want ytm origin with artist snapshot", page[0])
	}

	if err := svc.syncLibraryHistory("ytm_acc123", false); err != nil {
		t.Fatalf("throttled sync: %v", err)
	}
	if calls != 1 {
		t.Fatalf("getHistory calls = %d, want 1", calls)
	}
}

func TestSyncLibraryHistorySkipsIncompletePage(t *testing.T) {
	svc, store := historyImportService(t)
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.getHistory = func(context.Context) ([]ytm.HistoryEntry, bool, error) {
			return []ytm.HistoryEntry{
				{Song: ytm.Song{ID: "vid1", Name: "One"}, PlayedText: "Today", FeedbackToken: "tok1"},
			}, false, nil
		}
	}

	if err := svc.syncLibraryHistory("ytm_acc123", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, total, err := store.HistoryPage("", 10, 0); err != nil || total != 0 {
		t.Fatalf("total = %d err %v, want nothing applied from an incomplete page", total, err)
	}
}

func TestDeleteHistoryRemovesRemoteWhenSharing(t *testing.T) {
	svc, store := historyImportService(t)
	var sent []string
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.getHistory = func(context.Context) ([]ytm.HistoryEntry, bool, error) {
			return []ytm.HistoryEntry{
				{Song: ytm.Song{ID: "vid1", Name: "One"}, PlayedText: "Today", FeedbackToken: "tok1"},
			}, true, nil
		}
		ops.sendFeedback = func(_ context.Context, tokens ...string) error {
			sent = append(sent, tokens...)
			return nil
		}
	}
	if err := svc.syncLibraryHistory("ytm_acc123", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	page, _, err := store.HistoryPage("", 10, 0)
	if err != nil || len(page) != 1 {
		t.Fatalf("imported = %+v err %v, want one row", page, err)
	}

	if err := svc.DeleteHistory([]int64{page[0].ID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(sent) != 0 {
		t.Fatalf("tokens sent with sharing off: %v", sent)
	}
	if _, total, _ := store.HistoryPage("", 10, 0); total != 0 {
		t.Fatalf("total = %d, want row deleted locally", total)
	}

	if err := svc.syncLibraryHistory("ytm_acc123", true); err != nil {
		t.Fatalf("re-sync: %v", err)
	}
	svc.appSettings.Playback.ShareHistoryToYTM = true
	page, _, err = store.HistoryPage("", 10, 0)
	if err != nil || len(page) != 1 {
		t.Fatalf("re-imported = %+v err %v, want one row", page, err)
	}
	if err := svc.DeleteHistory([]int64{page[0].ID}); err != nil {
		t.Fatalf("delete with sharing: %v", err)
	}
	if len(sent) != 1 || sent[0] != "tok1" {
		t.Fatalf("tokens sent = %v, want [tok1]", sent)
	}
	if _, total, _ := store.HistoryPage("", 10, 0); total != 0 {
		t.Fatalf("total = %d, want row deleted after remote removal", total)
	}
}

func TestYTMOnTrackStartReportsWatchedOnlyWhenSharing(t *testing.T) {
	svc, _ := historyImportService(t)
	var watched []string
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.markWatched = func(_ context.Context, videoID string) error {
			watched = append(watched, videoID)
			return nil
		}
	}
	mgr := svc.ytmManager()

	mgr.OnTrackStart(context.Background(), "ytm:ytm_acc123:vid9", 180_000)
	if len(watched) != 0 {
		t.Fatalf("watched with sharing off: %v", watched)
	}

	svc.appSettings.Playback.ShareHistoryToYTM = true
	mgr.OnTrackStart(context.Background(), "ytm:ytm_acc123:vid9", 180_000)
	if len(watched) != 1 || watched[0] != "vid9" {
		t.Fatalf("watched = %v, want [vid9]", watched)
	}
}

func TestRecordHistoryPlayDoesNotPolluteMismatchedRemoteLibrary(t *testing.T) {
	svc, store := historyTestService(t)
	if _, err := store.AddLibrary(library.Library{
		ID: "navidrome_1", Kind: library.KindNavidrome, Name: "ND",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddLibrary(library.Library{
		ID: "ytm_a", Kind: library.KindYTM, Name: "YTM A",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddLibrary(library.Library{
		ID: "ytm_b", Kind: library.KindYTM, Name: "YTM B",
	}); err != nil {
		t.Fatal(err)
	}
	svc.activeLibraryID = "navidrome_1"

	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:ZdNd4r_TSIU", Title: "LOVELY BASTARDS", Artist: "ZWE1HVNDXR", DurationMs: 116_000,
	}, 89_000, time.Now())

	tracks, total, err := store.Tracks("navidrome_1", 20, 0)
	if err != nil || total != 0 || len(tracks) != 0 {
		t.Fatalf("navidrome tracks = (%+v, total=%d, err=%v), want 0", tracks, total, err)
	}
	if _, found, err := store.TrackByRef("ytm:navidrome_1:ZdNd4r_TSIU"); err != nil || found {
		t.Fatalf("cross-kind ref should not exist: found=%v err=%v", found, err)
	}
	page, total, err := store.HistoryPage("", 10, 0)
	if err != nil || total != 1 || len(page) != 1 {
		t.Fatalf("global history = (%+v, total=%d, err=%v), want 1", page, total, err)
	}
	if page[0].LibraryID != "" || page[0].TrackID != 0 || page[0].Ref != "ytm:ZdNd4r_TSIU" {
		t.Fatalf("unexpected play event = %+v", page[0])
	}

	// With a single YTM library available while Navidrome is active, attribute to that YTM library.
	if err := store.RemoveLibrary("ytm_b"); err != nil {
		t.Fatal(err)
	}
	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:SingleOnly", Title: "Single", Artist: "Art", DurationMs: 120_000,
	}, 60_000, time.Now())
	if _, found, err := store.TrackByRef("ytm:ytm_a:SingleOnly"); err != nil || !found {
		t.Fatalf("expected unscoped YTM play to resolve to sole YTM library: found=%v err=%v", found, err)
	}
}

func TestRecordHistorySkipAndPauseGuard(t *testing.T) {
	svc, store := historyTestService(t)
	now := time.Now()

	// Paused listen history must not record skips.
	svc.appSettings.Playback.PauseListenHistory = true
	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:pausedSkip", Title: "Paused", Artist: "A", DurationMs: 200_000,
	}, 5_000, now)
	taste, err := store.HomeTaste("local:ytm", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(taste.AvoidRefs) != 0 {
		t.Fatalf("AvoidRefs = %v, want empty when listen history is paused", taste.AvoidRefs)
	}

	svc.appSettings.Playback.PauseListenHistory = false
	svc.recordHistoryPlay(historyTrackMeta{
		Ref: "ytm:earlySkip", Title: "Skip", Artist: "A", DurationMs: 200_000,
	}, 5_000, now)
	taste, err = store.HomeTaste("local:ytm", now)
	if err != nil {
		t.Fatal(err)
	}
	if !taste.AvoidRefs["ytm:earlySkip"] {
		t.Fatalf("AvoidRefs = %v, want ytm:earlySkip recorded", taste.AvoidRefs)
	}
}

package backend

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	ytm "github.com/dlcuy22/ytm-go"

	"github.com/dlcuy22/molow/internal/lyrics"
)

// The prefetch unit tests: the disk-side decisions run without a network, so
// they check the target name, the on-disk short circuit and the reference
// cache read. The fetch run itself is covered by the internal/lyrics chain
// tests.

func TestLyricsTargetFollowsTheSaveLocation(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	media := filepath.Join(root, "Album", "01. Song.flac")
	meta := lyricsTrackMeta("Song (Official MV)", "Artist", 100)

	// A local track's sidecar takes the track file's own stem, not the
	// fetched metadata title, so the loader's exact-stem tier always finds it.
	if got := svc.lyricsTarget(media, "", meta); got != filepath.Join(root, "Album", "lyrics", "01. Song.lrc") {
		t.Fatalf("target = %q", got)
	}
	svc.appSettings.Playback.Lyrics.SaveLocation = "beside"
	if got := svc.lyricsTarget(media, "", meta); got != filepath.Join(root, "Album", "01. Song.lrc") {
		t.Fatalf("beside target = %q", got)
	}

	// A reference always lands as <videoId>.lrc in the default cache folder.
	want := filepath.Join(root, "molow", "lyrics", "video-1.lrc")
	if got := svc.lyricsTarget(media, "video-1", meta); got != want {
		t.Fatalf("reference target = %q, want %q", got, want)
	}
}

func TestLyricsTargetRoundTripsForAnUnlabeledRip(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	// The tags name the song but the file does not; the target must still
	// land where the loader's exact tier looks.
	media := filepath.Join(root, "Album", "Track01.mp3")
	meta := lyricsTrackMeta("Billie Jean", "Michael Jackson", 294)

	target := svc.lyricsTarget(media, "", meta)
	if target != filepath.Join(root, "Album", "lyrics", "Track01.lrc") {
		t.Fatalf("target = %q", target)
	}
	if err := lyrics.Write(target, "[00:29.26]She was more like a beauty queen\n"); err != nil {
		t.Fatal(err)
	}

	doc, err := lyrics.Load(media)
	if err != nil || doc == nil {
		t.Fatalf("doc %+v err %v", doc, err)
	}
	if len(doc.Lines) != 1 {
		t.Fatalf("lines: %+v", doc.Lines)
	}
}

func TestSyncLyricsShortCircuitsOnDisk(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	media := filepath.Join(root, "Album", "01. Song.flac")
	if err := lyrics.Write(filepath.Join(root, "Album", "Song.lrc"), "[00:01.00]そら\n"); err != nil {
		t.Fatal(err)
	}

	svc.syncLyrics(Snapshot{
		Path:     media,
		Title:    "Song",
		Artist:   "Artist",
		Album:    "Album",
		Duration: 100000,
	})

	svc.lyrics.mu.Lock()
	job, done, missing := svc.lyrics.jobPath, svc.lyrics.donePath, len(svc.lyrics.missing)
	svc.lyrics.mu.Unlock()

	if job != "" {
		t.Fatalf("job started for a track whose sidecar exists: %q", job)
	}
	if done != media {
		t.Fatalf("done = %q, want %q", done, media)
	}
	if missing != 0 {
		t.Fatalf("missing = %d, want 0", missing)
	}
}

// TestSyncLyricsRepeatedTicksCostOneDiskLook pins the pump's idempotence: a
// track re-reported on every tick gets one disk look. Without it the trail
// shows the "already on disk" line once per tick.
func TestSyncLyricsRepeatedTicksCostOneDiskLook(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	media := filepath.Join(root, "Album", "Song.flac")
	if err := lyrics.Write(filepath.Join(root, "Album", "Song.lrc"), "[00:01.00]そら\n"); err != nil {
		t.Fatal(err)
	}

	trail := &strings.Builder{}
	prev := slog.Default()
	svc.log = slog.New(slog.NewTextHandler(trail, &slog.HandlerOptions{Level: slog.LevelDebug}))
	defer slog.SetDefault(prev)

	snap := Snapshot{Path: media, Title: "Song", Duration: 100000}
	for i := 0; i < 3; i++ {
		svc.syncLyrics(snap)
	}
	if got := strings.Count(trail.String(), "sidecar already on disk"); got != 1 {
		t.Fatalf("disk look logged %d times for one track, want 1:\n%s", got, trail.String())
	}

	svc.lyrics.mu.Lock()
	job := svc.lyrics.jobPath
	svc.lyrics.mu.Unlock()
	if job != "" {
		t.Fatalf("job started for a track whose sidecar exists: %q", job)
	}
}

// TestSyncLyricsDiskHitLogsTheSidecar pins the trace field: the "already on
// disk" line names the lyric file that answered, not the track that triggered
// the check.
func TestSyncLyricsDiskHitLogsTheSidecar(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	media := filepath.Join(root, "Album", "Michael Jackson - Billie Jean.opus")
	sidecar := filepath.Join(root, "Album", "lyrics", "Michael Jackson - Billie Jean.lrc")
	if err := lyrics.Write(sidecar, "[00:01.00]そら\n"); err != nil {
		t.Fatal(err)
	}

	trail := &strings.Builder{}
	svc.log = slog.New(slog.NewTextHandler(trail, &slog.HandlerOptions{Level: slog.LevelDebug}))

	svc.syncLyrics(Snapshot{Path: media, Title: "Billie Jean", Duration: 100000})

	// slog quotes the value and escapes the separators, so on Windows the
	// rendered line carries doubled backslashes; compare the quoted form.
	if got := trail.String(); !strings.Contains(got, strconv.Quote(sidecar)) {
		t.Fatalf("log line does not name %q:\n%s", sidecar, got)
	}
	if strings.Contains(trail.String(), strconv.Quote(media)) {
		t.Fatalf("log line names the track, not the sidecar:\n%s", trail.String())
	}
}

// TestSyncLyricsDiskHitClearsTheStaleSheet pins the done/donePath pair's
// atomicity: a disk short-circuit concludes a track without a sheet of its
// own, so the previous track's sheet must not survive in done. A join after
// the short-circuit used to serve it as the new track's lyrics.
func TestSyncLyricsDiskHitClearsTheStaleSheet(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	svc.ytmProv = lyricProvider(
		func(context.Context, string) (*ytm.Song, error) {
			return &ytm.Song{ID: "abc123", LyricsBrowseID: "MPLYt_x"}, nil
		},
		func(context.Context, string) (*ytm.Lyrics, error) {
			return &ytm.Lyrics{Lines: []ytm.LyricLine{{Text: "prev track's sheet"}}}, nil
		},
	)
	for name := range svc.appSettings.Playback.Lyrics.Providers {
		svc.appSettings.Playback.Lyrics.Providers[name] = false
	}

	// A reference's chain concludes; done holds the catalogue sheet.
	svc.syncLyrics(Snapshot{Path: "ytm:abc123", Duration: 100000})
	svc.lyrics.mu.Lock()
	concluded := svc.lyrics.jobDone
	svc.lyrics.mu.Unlock()
	<-concluded

	media := filepath.Join(root, "Album", "Song.flac")
	if err := lyrics.Write(filepath.Join(root, "Album", "lyrics", "Song.lrc"), "[00:01.00]そら\n"); err != nil {
		t.Fatal(err)
	}

	// The next track answers from disk: donePath moves, done must not leak.
	svc.syncLyrics(Snapshot{Path: media, Title: "Song", Duration: 100000})
	if doc, ok := svc.joinLyrics(media); doc != nil || ok {
		t.Fatalf("join = %+v %v, want nil false after a disk short-circuit", doc, ok)
	}

	// The track's own sheet still reads through the loader.
	doc, err := svc.Lyrics(media)
	if err != nil || doc == nil {
		t.Fatalf("Lyrics = %+v, %v; want the disk sidecar", doc, err)
	}
	if doc.Lines[0].Text != "そら" {
		t.Fatalf("line = %+v", doc.Lines[0])
	}
}

func TestSyncLyricsSkipsTheUntaggedTrack(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	// A local track queued but not yet tagged has nothing to search for; the
	// tags arrive with the same pump.
	svc.syncLyrics(Snapshot{Path: "/somewhere/track.flac", Duration: 100000})

	svc.lyrics.mu.Lock()
	job := svc.lyrics.jobPath
	svc.lyrics.mu.Unlock()
	if job != "" {
		t.Fatalf("job started for an untagged track: %q", job)
	}
}

func TestReadLyricsFromTheCacheFolder(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	if err := lyrics.Write(filepath.Join(root, "molow", "lyrics", "video-1.lrc"), "[00:01.00]そら\n[00:02.00]かぜ\n"); err != nil {
		t.Fatal(err)
	}

	doc, err := svc.readLyrics("ytm:video-1")
	if err != nil || doc == nil {
		t.Fatalf("doc %+v err %v", doc, err)
	}
	if doc.Source != filepath.Join(root, "molow", "lyrics", "video-1.lrc") {
		t.Fatalf("source = %q", doc.Source)
	}
	if doc.Lines[0].Text != "そら" {
		t.Fatalf("lines: %+v", doc.Lines)
	}
	if _, err := os.Stat(filepath.Join(root, "molow", "lyrics")); err != nil {
		t.Fatalf("default cache folder not created: %v", err)
	}
}

func TestLyricsJoinMissWithoutAJob(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	if doc, ok := svc.joinLyrics("ytm:none"); doc != nil || ok {
		t.Fatalf("join = %v %v, want nil false with no job running", doc, ok)
	}
}

func lyricsTrackMeta(title, artist string, sec int) lyrics.TrackMeta {
	return lyrics.TrackMeta{Title: title, Artist: artist, DurationSec: sec}
}

func TestReadLyricsSkipsDisabledProviderCacheAndToggleResets(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	sidecar := filepath.Join(root, "molow", "lyrics", "vid1.lrc")
	if err := lyrics.Write(sidecar, lyrics.TagProvider("[00:01.00]petit line\n", "petitlyrics")); err != nil {
		t.Fatal(err)
	}

	// Enabled by default: cached sidecar loads and syncLyrics short-circuits.
	doc, err := svc.readLyrics("ytm:vid1")
	if err != nil || doc == nil || doc.Provider != "petitlyrics" {
		t.Fatalf("initial readLyrics = (%+v, %v), want petitlyrics", doc, err)
	}
	if got := svc.sidecarPath("ytm:vid1"); got != sidecar {
		t.Fatalf("sidecarPath = %q, want %q", got, sidecar)
	}

	// Untaggable / manual sidecar still loads when providers are disabled.
	media := filepath.Join(root, "Album", "Manual.flac")
	if err := lyrics.Write(filepath.Join(root, "Album", "Manual.lrc"), "[00:01.00]manual\n"); err != nil {
		t.Fatal(err)
	}

	// Disabling petitlyrics skips its cached sidecar and clears session state.
	svc.lyrics.mu.Lock()
	svc.lyrics.donePath = "ytm:vid1"
	svc.lyrics.done = doc
	svc.lyrics.missingMark("ytm:vid1")
	svc.lyrics.mu.Unlock()

	next := svc.AppSettings()
	next.Playback.Lyrics.Providers["petitlyrics"] = false
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings: %v", err)
	}

	svc.lyrics.mu.Lock()
	donePath := svc.lyrics.donePath
	_, stillMissing := svc.lyrics.missing["ytm:vid1"]
	svc.lyrics.mu.Unlock()
	if donePath != "" || stillMissing {
		t.Fatalf("session lyrics state not reset on toggle: donePath=%q missing=%v", donePath, stillMissing)
	}

	if got, err := svc.readLyrics("ytm:vid1"); err != nil || got != nil {
		t.Fatalf("readLyrics with disabled provider = (%+v, %v), want nil", got, err)
	}
	if got := svc.sidecarPath("ytm:vid1"); got != "" {
		t.Fatalf("sidecarPath with disabled provider = %q, want empty", got)
	}
	if manualDoc, err := svc.readLyrics(media); err != nil || manualDoc == nil {
		t.Fatalf("manual sidecar unexpectedly skipped: (%+v, %v)", manualDoc, err)
	}

	// Re-enabling petitlyrics restores access to the cached sidecar.
	next.Playback.Lyrics.Providers["petitlyrics"] = true
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings re-enable: %v", err)
	}
	if got, err := svc.readLyrics("ytm:vid1"); err != nil || got == nil || got.Provider != "petitlyrics" {
		t.Fatalf("readLyrics after re-enable = (%+v, %v), want petitlyrics", got, err)
	}
}

func TestLyricsProviderOrderAndSwitchLyrics(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	// Preset determines provider order.
	order := svc.LyricsProviderOrder()
	if len(order) < 2 || order[1] != "betterlyrics" {
		t.Fatalf("balanced order = %v, want betterlyrics second", order)
	}
	next := svc.AppSettings()
	next.Playback.Lyrics.ProviderPreset = lyrics.PresetWide
	if _, err := svc.SetAppSettings(next); err != nil {
		t.Fatalf("SetAppSettings wide: %v", err)
	}
	wideOrder := svc.LyricsProviderOrder()
	if len(wideOrder) < 2 || wideOrder[1] != "petitlyrics" {
		t.Fatalf("wide order = %v, want petitlyrics second", wideOrder)
	}

	// Cached active provider is returned directly by ProbeLyricsProvider with syncType.
	sidecar := filepath.Join(root, "molow", "lyrics", "vid2.lrc")
	wordLRC := lyrics.TagProvider("[00:01.00]hello world\n<hello:1.0:1.5|world:1.5:2.0>\n", "unison")
	if err := lyrics.Write(sidecar, wordLRC); err != nil {
		t.Fatal(err)
	}
	cand, err := svc.ProbeLyricsProvider("ytm:vid2", "unison")
	if err != nil {
		t.Fatalf("ProbeLyricsProvider: %v", err)
	}
	if !cand.Available || cand.SyncType != "word" || cand.Doc == nil || len(cand.Doc.Lines) == 0 {
		t.Fatalf("candidate = %+v, want available word-synced", cand)
	}

	// Selecting another provider saves a pinned sidecar that stays readable even if disabled globally.
	quality := svc.AppSettings()
	quality.Playback.Lyrics.ProviderPreset = lyrics.PresetQuality
	quality.Playback.Lyrics.Providers["petitlyrics"] = false
	if _, err := svc.SetAppSettings(quality); err != nil {
		t.Fatalf("SetAppSettings quality: %v", err)
	}

	doc, err := svc.SelectLyricsProvider("ytm:vid2", "petitlyrics", "[00:02.00]petit chosen\n")
	if err != nil {
		t.Fatalf("SelectLyricsProvider: %v", err)
	}
	if doc == nil || doc.Provider != "petitlyrics" || !doc.Pinned {
		t.Fatalf("selected doc = %+v, want pinned petitlyrics", doc)
	}
	reloaded, err := svc.readLyrics("ytm:vid2")
	if err != nil || reloaded == nil || reloaded.Provider != "petitlyrics" {
		t.Fatalf("readLyrics after manual select = (%+v, %v), want pinned petitlyrics", reloaded, err)
	}

	// Default switchSelectAction ("select") leaves the chain priority and preset unchanged.
	unchangedOrder := svc.LyricsProviderOrder()
	if len(unchangedOrder) == 0 || unchangedOrder[0] != "unison" {
		t.Fatalf("order after default select = %v, want unison still first", unchangedOrder)
	}
	if got := svc.AppSettings().Playback.Lyrics.ProviderPreset; got != lyrics.PresetQuality {
		t.Fatalf("providerPreset after default select = %q, want %q", got, lyrics.PresetQuality)
	}

	// When switchSelectAction is "promote", selecting promotes to index 0 and marks preset custom.
	promoteCfg := svc.AppSettings()
	promoteCfg.Playback.Lyrics.SwitchSelectAction = lyricSwitchPromoteTop
	if _, err := svc.SetAppSettings(promoteCfg); err != nil {
		t.Fatalf("SetAppSettings promote: %v", err)
	}
	if _, err := svc.SelectLyricsProvider("ytm:vid2", "petitlyrics", "[00:02.00]petit promoted\n"); err != nil {
		t.Fatalf("SelectLyricsProvider promote: %v", err)
	}
	promoted := svc.LyricsProviderOrder()
	if len(promoted) == 0 || promoted[0] != "petitlyrics" {
		t.Fatalf("promoted order after select = %v, want petitlyrics first", promoted)
	}
	if got := svc.AppSettings().Playback.Lyrics.ProviderPreset; got != lyrics.PresetCustom {
		t.Fatalf("providerPreset after non-preset promote = %q, want %q", got, lyrics.PresetCustom)
	}

	// Manual drag order persists across AppSettings and switches preset to custom.
	custom, err := svc.SetLyricsProviderOrder([]string{"kugou", "lrclib", "betterlyrics"})
	if err != nil {
		t.Fatalf("SetLyricsProviderOrder: %v", err)
	}
	wantCustom := []string{"kugou", "lrclib", "betterlyrics", "unison", "lyricsplus", "petitlyrics", "native"}
	if !slices.Equal(custom, wantCustom) {
		t.Fatalf("custom order = %v, want %v", custom, wantCustom)
	}
	if got := svc.LyricsProviderOrder(); !slices.Equal(got, wantCustom) {
		t.Fatalf("LyricsProviderOrder = %v, want %v", got, wantCustom)
	}
	if got := svc.AppSettings().Playback.Lyrics; got.ProviderPreset != lyrics.PresetCustom || !slices.Equal(got.ProviderOrder, wantCustom) {
		t.Fatalf("AppSettings().Lyrics = (%q, %v), want (%q, %v)", got.ProviderPreset, got.ProviderOrder, lyrics.PresetCustom, wantCustom)
	}

	// Moving order back to match a built-in preset snaps ProviderPreset out of custom.
	if _, err := svc.SetLyricsProviderOrder(lyrics.ChainOrderForPreset(lyrics.PresetQuality)); err != nil {
		t.Fatalf("SetLyricsProviderOrder match quality: %v", err)
	}
	if got := svc.AppSettings().Playback.Lyrics; got.ProviderPreset != lyrics.PresetQuality || len(got.ProviderOrder) != 0 {
		t.Fatalf("after matching quality order = (%q, %v), want (%q, empty)", got.ProviderPreset, got.ProviderOrder, lyrics.PresetQuality)
	}

	// Re-selecting a preset with empty ProviderOrder restores the preset hierarchy.
	presetReset := svc.AppSettings()
	presetReset.Playback.Lyrics.ProviderPreset = lyrics.PresetWide
	presetReset.Playback.Lyrics.Providers["petitlyrics"] = true
	presetReset.Playback.Lyrics.ProviderOrder = nil
	if _, err := svc.SetAppSettings(presetReset); err != nil {
		t.Fatalf("SetAppSettings reset order: %v", err)
	}
	if got := svc.LyricsProviderOrder(); len(got) < 2 || got[0] != "unison" || got[1] != "petitlyrics" {
		t.Fatalf("order after preset reset = %v, want wide preset order", got)
	}
	if got := svc.AppSettings().Playback.Lyrics.ProviderPreset; got != lyrics.PresetWide {
		t.Fatalf("providerPreset after preset reset = %q, want %q", got, lyrics.PresetWide)
	}
}

func TestLyricsProbeCacheReusesChainResultsAndClearsCache(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	path := "ytm:chain-cache-1"
	svc.recordChainProbes(path, []lyrics.ProviderResult{
		{Provider: "unison", Raw: ""},
		{Provider: "lrclib", Raw: "[00:01.00]line hit\n"},
		{Provider: "betterlyrics", Raw: "[00:02.00]word\n<word:2.0:2.5>\n"},
	})

	// Unison confirmed miss is reused without hitting the network.
	miss, cached, err := svc.probeLyricsProvider(path, "unison")
	if err != nil || !cached || miss.Available {
		t.Fatalf("cached miss = (%+v, cached=%v, err=%v), want unavailable & cached", miss, cached, err)
	}

	// LrcLib & BetterLyrics hits from the chain run are both reused directly.
	lineCand, cached, err := svc.probeLyricsProvider(path, "lrclib")
	if err != nil || !cached || !lineCand.Available || lineCand.SyncType != "line" {
		t.Fatalf("cached line cand = (%+v, cached=%v, err=%v)", lineCand, cached, err)
	}
	wordCand, cached, err := svc.probeLyricsProvider(path, "betterlyrics")
	if err != nil || !cached || !wordCand.Available || wordCand.SyncType != "word" {
		t.Fatalf("cached word cand = (%+v, cached=%v, err=%v)", wordCand, cached, err)
	}

	// ClearLyricsCache drops the session probe cache.
	if _, err := svc.ClearLyricsCache(); err != nil {
		t.Fatalf("ClearLyricsCache: %v", err)
	}
	if _, ok := svc.getProbeCache(path, "lrclib"); ok {
		t.Fatal("expected ClearLyricsCache to clear cached chain probes")
	}
}

func TestNativeProviderProbePinAndToggle(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	svc.ytmProv = lyricProvider(
		func(context.Context, string) (*ytm.Song, error) {
			return &ytm.Song{ID: "nat1", LyricsBrowseID: "MPLY_nat1"}, nil
		},
		func(context.Context, string) (*ytm.Lyrics, error) {
			return &ytm.Lyrics{
				Synced: true,
				Lines: []ytm.LyricLine{
					{Text: "native line one", StartMs: 1000},
					{Text: "native line two", StartMs: 3000},
				},
			}, nil
		},
	)

	// Default order ends with native.
	order := svc.LyricsProviderOrder()
	if len(order) == 0 || order[len(order)-1] != "native" {
		t.Fatalf("default order = %v, want native last", order)
	}

	// Local tracks report native unavailable without touching remote sources.
	localCand, err := svc.ProbeLyricsProvider("/music/local.flac", "native")
	if err != nil || localCand.Available {
		t.Fatalf("local native probe = (%+v, %v), want unavailable", localCand, err)
	}

	// Remote synced native lyrics probe cleanly and preview with ytmusic provider attribution.
	remoteCand, err := svc.ProbeLyricsProvider("ytm:nat1", "native")
	if err != nil {
		t.Fatalf("ProbeLyricsProvider(native): %v", err)
	}
	if !remoteCand.Available || remoteCand.SyncType != "line" || remoteCand.Doc == nil || remoteCand.Doc.Provider != "ytmusic" {
		t.Fatalf("remote native candidate = %+v, want synced ytmusic preview", remoteCand)
	}

	// Pinning native writes [molow-pinned:1] and [re:molow/native] to disk.
	savedDoc, err := svc.SelectLyricsProvider("ytm:nat1", "native", remoteCand.Raw)
	if err != nil {
		t.Fatalf("SelectLyricsProvider(native): %v", err)
	}
	if savedDoc == nil || !savedDoc.Pinned || savedDoc.Provider != "native" {
		t.Fatalf("selected native doc = %+v, want pinned native", savedDoc)
	}
	sidecarPath := filepath.Join(root, "molow", "lyrics", "nat1.lrc")
	rawBytes, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatalf("read pinned sidecar: %v", err)
	}
	content := string(rawBytes)
	if !strings.Contains(content, "[molow-pinned:1]") || !strings.Contains(content, "[re:molow/native]") || strings.Contains(content, "[re:molow/ytmusic]") {
		t.Fatalf("pinned sidecar content = %q, want [molow-pinned:1] and [re:molow/native]", content)
	}

	// Disabling native (with external providers off) stops automatic native fallback.
	noNative := svc.AppSettings()
	for name := range noNative.Playback.Lyrics.Providers {
		noNative.Playback.Lyrics.Providers[name] = false
	}
	if _, err := svc.SetAppSettings(noNative); err != nil {
		t.Fatalf("SetAppSettings noNative: %v", err)
	}
	_ = os.Remove(sidecarPath)
	if doc := svc.fetchAndSaveLyrics(context.Background(), "ytm:nat1", "nat1", lyrics.TrackMeta{Title: "Nat"}); doc != nil {
		t.Fatalf("expected nil when native and externals disabled/missing, got %+v", doc)
	}
}

func TestNativeUnsyncedExcludedFromProbeModal(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	svc.ytmProv = lyricProvider(
		func(context.Context, string) (*ytm.Song, error) {
			return &ytm.Song{ID: "unsync1", LyricsBrowseID: "MPLY_u1"}, nil
		},
		func(context.Context, string) (*ytm.Lyrics, error) {
			return &ytm.Lyrics{
				Synced: false,
				Lines:  []ytm.LyricLine{{Text: "plain line"}},
			}, nil
		},
	)

	cand, err := svc.ProbeLyricsProvider("ytm:unsync1", "native")
	if err != nil {
		t.Fatalf("ProbeLyricsProvider(unsynced native): %v", err)
	}
	if cand.Available {
		t.Fatalf("unsynced native candidate = %+v, want Available=false", cand)
	}
}

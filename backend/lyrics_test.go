package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molo/provider"
	ytm "github.com/dlcuy22/ytm-go"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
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
		{Provider: "unison", Raw: "", Err: lyrics.ErrNoLyrics},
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
	if doc := svc.fetchAndSaveLyrics(context.Background(), "ytm:nat1", "nat1", lyrics.TrackMeta{Title: "Nat"}, 0); doc != nil {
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

func TestRecordChainProbesSkipsTransientFailures(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	path := "ytm:poison-1"
	svc.recordChainProbes(path, []lyrics.ProviderResult{
		{Provider: "unison", Err: fmt.Errorf("status %d", http.StatusServiceUnavailable)},
		{Provider: "betterlyrics", Err: errors.New("dial tcp: connection refused")},
		{Provider: "lrclib", Err: lyrics.ErrNoLyrics},
		{Provider: "kugou", Raw: "[00:01.00]line hit\n"},
	})

	for _, provider := range []string{"unison", "betterlyrics"} {
		if _, ok := svc.getProbeCache(path, provider); ok {
			t.Fatalf("transient failure for %s poisoned the probe cache", provider)
		}
	}

	clean, ok := svc.getProbeCache(path, "lrclib")
	if !ok || clean.available || clean.expiresAt.IsZero() || !clean.expiresAt.After(time.Now()) {
		t.Fatalf("clean miss = (%+v, %v), want a TTL-bounded unavailable entry", clean, ok)
	}
	if hit, ok := svc.getProbeCache(path, "kugou"); !ok || !hit.available {
		t.Fatalf("kugou hit = (%+v, %v), want an available entry", hit, ok)
	}
}

func TestProbeLyricsProviderTransientErrorNotCached(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	svc.ytm.put(ytmTrack{ID: "vid-poison", Title: "Poison Song", Artist: "Artist", DurationMs: 180000})

	var hits int
	origHTTP := lyricsHTTP
	t.Cleanup(func() { lyricsHTTP = origHTTP })
	lyricsHTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits++
			w := &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString("{}")),
			}

			return w, nil
		}),
	}

	path := "ytm:vid-poison"
	out, cached, err := svc.probeLyricsProvider(path, "unison")
	if err != nil {
		t.Fatalf("probe transient: %v", err)
	}
	if cached || out.Available {
		t.Fatalf("transient probe = (%+v, cached=%v), want an uncached miss", out, cached)
	}
	if _, ok := svc.getProbeCache(path, "unison"); ok {
		t.Fatal("transient probe error poisoned the probe cache")
	}
	// A second probe reaches the provider again instead of serving the poison.
	out, cached, err = svc.probeLyricsProvider(path, "unison")
	if err != nil || cached || out.Available {
		t.Fatalf("second transient probe = (%+v, cached=%v, err=%v)", out, cached, err)
	}
	if hits < 2 {
		t.Fatalf("provider hits = %d, want the retry to reach the provider again", hits)
	}
}

// stallAdapter serves a native sheet only after its context expires, so the
// fallback deadline is the only thing that ends the call.
type stallAdapter struct {
	gotCh chan context.Context
	call  *atomic.Int32
}

type stallLyricAdapter struct {
	stallAdapter
}

func (stallLyricAdapter) Kind() library.Kind { return library.KindNavidrome }

func (a stallLyricAdapter) Open(context.Context, sqlite.LibraryRow) (library.Source, error) {
	return nil, nil
}

func (a stallLyricAdapter) Provider() provider.AudioProvider { return nil }

func (stallLyricAdapter) CloseLibrary(string) {}

func (a stallLyricAdapter) Close() {}

func (a stallLyricAdapter) FetchLyrics(ctx context.Context, ref string) (*lyrics.Document, error) {
	if a.gotCh != nil {
		a.call.Add(1)
		select {
		case a.gotCh <- ctx:
		default:
		}
	}
	<-ctx.Done()

	return nil, ctx.Err()
}

func TestFetchAndSaveLyricsNativeFallbackDeadline(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	for name := range svc.appSettings.Playback.Lyrics.Providers {
		svc.appSettings.Playback.Lyrics.Providers[name] = name == "native"
	}

	origHTTP := lyricsHTTP
	t.Cleanup(func() { lyricsHTTP = origHTTP })
	lyricsHTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()

			return nil, r.Context().Err()
		}),
	}

	stall := &stallLyricAdapter{stallAdapter: stallAdapter{gotCh: make(chan context.Context, 2), call: new(atomic.Int32)}}
	router := newAudioRouter()
	router.Register(stall)
	svc.sources = router

	start := time.Now()
	doc := svc.fetchAndSaveLyrics(context.Background(), "navidrome:lib1:track1", "track1", lyrics.TrackMeta{Title: "Stall"}, 0)
	elapsed := time.Since(start)
	if doc != nil {
		t.Fatalf("doc = %+v, want nil from a stalled native source", doc)
	}
	var gotCtxs []context.Context
drain:
	for {
		select {
		case c := <-stall.gotCh:
			gotCtxs = append(gotCtxs, c)
		default:
			break drain
		}
	}
	if len(gotCtxs) == 0 {
		t.Fatal("native fallback never ran")
	}
	hasBounded := false
	for _, c := range gotCtxs {
		if _, ok := c.Deadline(); ok {
			hasBounded = true
		}
	}
	if !hasBounded {
		t.Fatal("native fallback ran without a deadline")
	}
	if elapsed < lyricsProbeBudget/2 || elapsed >= lyricsProbeBudget+2*time.Second {
		t.Fatalf("fallback returned after %v, want the deadline to end it near %v", elapsed, lyricsProbeBudget)
	}
}

func TestProbeMetaSkipsIncompleteMetadata(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	fp := newFakePlayer()
	fp.meta = meta.Meta{Tags: meta.Tags{Title: "Song", Artist: "Artist"}}
	fp.path = "ytm:meta-1"
	svc.player = fp

	path := "ytm:meta-1"
	if _, got, ok := svc.probeMetaFor(path); !ok || got.Title == "" {
		t.Fatalf("first meta = (%+v, %v), want the tagged title", got, ok)
	}

	svc.lyrics.probeMeta.mu.Lock()
	cachedPath := svc.lyrics.probeMeta.path
	cachedMeta := svc.lyrics.probeMeta.meta
	svc.lyrics.probeMeta.mu.Unlock()
	if cachedPath == path && probeMetaResolved(cachedMeta) {
		t.Fatalf("incomplete metadata was cached: %+v", cachedMeta)
	}

	// Once the duration resolves, the memo may keep it.
	fp.duration = 180 * time.Second
	if _, got, ok := svc.probeMetaFor(path); !ok || got.DurationSec == 0 {
		t.Fatalf("resolved meta = (%+v, %v), want a duration", got, ok)
	}
	svc.lyrics.probeMeta.mu.Lock()
	cachedMeta = svc.lyrics.probeMeta.meta
	svc.lyrics.probeMeta.mu.Unlock()
	if !probeMetaResolved(cachedMeta) {
		t.Fatalf("resolved metadata was not cached: %+v", cachedMeta)
	}

	svc.clearProbeMeta()
	svc.lyrics.probeMeta.mu.Lock()
	cleared := svc.lyrics.probeMeta.path == "" && svc.lyrics.probeMeta.meta.Title == ""
	svc.lyrics.probeMeta.mu.Unlock()
	if !cleared {
		t.Fatal("clearProbeMeta left the memo behind")
	}
}

// TestSyncQueuePreprocessStaysWithinLookaheadWindow pins the anchored
// window: with the next three tracks already done, no further tracks are
// queued, however long the queue behind them is.
func TestSyncQueuePreprocessStaysWithinLookaheadWindow(t *testing.T) {
	svc := newPlayerService()

	rows := make([]QueueRow, 10)
	for i := range rows {
		rows[i] = QueueRow{Index: i, Path: fmt.Sprintf("ytm:win-%d", i), Title: "Song"}
	}
	svc.lyrics.preDone = map[string]string{
		"ytm:win-1": "en\x00auto",
		"ytm:win-2": "en\x00auto",
		"ytm:win-3": "en\x00auto",
	}

	svc.syncQueuePreprocess(Snapshot{
		Path: rows[0].Path, Title: "Song", Duration: 120000, QueueIdx: 0, Queue: rows,
	})

	svc.lyrics.mu.Lock()
	queued := len(svc.lyrics.preQueue)
	running := svc.lyrics.preRunning
	svc.lyrics.mu.Unlock()
	if queued != 0 || running {
		t.Fatalf("preQueue = %d running = %v, want the window to stay at the playing track", queued, running)
	}
}

func TestClearLyricsCacheCancelsAndFencesInFlightWork(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	cancelled := make(chan struct{}, 1)
	var once sync.Once
	cancelFn := context.CancelFunc(func() { once.Do(func() { close(cancelled) }) })
	done := make(chan struct{})

	svc.lyrics.mu.Lock()
	svc.lyrics.jobPath = "ytm:clear-1"
	svc.lyrics.jobStop = cancelFn
	svc.lyrics.jobDone = done
	svc.lyrics.jobID = 7
	svc.lyrics.preQueue = []queuePreprocessTarget{{row: QueueRow{Path: "ytm:clear-2"}}}
	svc.lyrics.preDone = map[string]string{"ytm:clear-2": "en\x00auto"}
	svc.lyrics.missing = map[string]struct{}{"ytm:clear-1": {}}
	svc.lyrics.donePath = "ytm:clear-1"
	svc.lyrics.probeCache = map[string]map[string]cachedProviderProbe{
		"ytm:clear-1": {"kugou": {available: true, raw: "[00:01.00]line hit\n"}},
	}
	svc.lyrics.probeOrder = []string{"ytm:clear-1"}
	svc.lyrics.probeMeta.path = "ytm:clear-1"
	svc.lyrics.probeMeta.meta = lyrics.TrackMeta{Title: "Song", DurationSec: 180}
	svc.lyrics.epoch.Store(3)
	svc.lyrics.mu.Unlock()

	if _, err := svc.ClearLyricsCache(); err != nil {
		t.Fatalf("ClearLyricsCache: %v", err)
	}

	select {
	case <-cancelled:
	default:
		t.Fatal("ClearLyricsCache did not cancel the in-flight job")
	}

	svc.lyrics.mu.Lock()
	epoch := svc.lyrics.epoch.Load()
	jobPath, preQueue, preDone, missing, donePath := svc.lyrics.jobPath, svc.lyrics.preQueue, svc.lyrics.preDone, svc.lyrics.missing, svc.lyrics.donePath
	svc.lyrics.mu.Unlock()
	if epoch != 4 {
		t.Fatalf("epoch = %d, want the clear to advance it to 4", epoch)
	}
	if jobPath != "" || len(preQueue) != 0 || len(preDone) != 0 || len(missing) != 0 || donePath != "" {
		t.Fatalf("clear left job=%q preQueue=%d preDone=%d missing=%d donePath=%q", jobPath, len(preQueue), len(preDone), len(missing), donePath)
	}
	if _, ok := svc.getProbeCache("ytm:clear-1", "kugou"); ok {
		t.Fatal("ClearLyricsCache left cached probes behind")
	}
	svc.lyrics.probeMeta.mu.Lock()
	metaCleared := svc.lyrics.probeMeta.path == ""
	svc.lyrics.probeMeta.mu.Unlock()
	if !metaCleared {
		t.Fatal("ClearLyricsCache left probe metadata behind")
	}

	// Work fenced by the old epoch cannot write its probes back.
	svc.recordChainProbesAt("ytm:clear-1", []lyrics.ProviderResult{
		{Provider: "lrclib", Raw: "[00:01.00]late hit\n"},
	}, 3, true)
	if _, ok := svc.getProbeCache("ytm:clear-1", "lrclib"); ok {
		t.Fatal("stale-epoch probes resurrected after the clear")
	}
	svc.setProbeCacheEpoch("ytm:clear-1", "lrclib", cachedProviderProbe{available: true, raw: "[00:01.00]late\n"}, 3, true)
	if _, ok := svc.getProbeCache("ytm:clear-1", "lrclib"); ok {
		t.Fatal("stale-epoch probe resurrected after the clear")
	}
	if svc.lyricsEpochStale(context.Background(), 3) {
		// expected: the pre-clear epoch is stale
	} else {
		t.Fatal("pre-clear epoch not stale after the clear")
	}
}

func TestSelectLyricsProviderCancelsActiveChain(t *testing.T) {
	root := isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()

	path := "ytm:pin-1"
	cancelled := make(chan struct{}, 1)
	var once sync.Once
	cancelFn := context.CancelFunc(func() { once.Do(func() { close(cancelled) }) })
	done := make(chan struct{})

	svc.lyrics.mu.Lock()
	svc.lyrics.jobPath = path
	svc.lyrics.jobStop = cancelFn
	svc.lyrics.jobDone = done
	svc.lyrics.jobID = 9
	svc.lyrics.donePath = path
	svc.lyrics.missing = map[string]struct{}{path: {}}
	svc.lyrics.mu.Unlock()

	doc, err := svc.SelectLyricsProvider(path, "petitlyrics", "[00:02.00]pinned line\n")
	if err != nil {
		t.Fatalf("SelectLyricsProvider: %v", err)
	}
	if doc == nil || doc.Provider != "petitlyrics" || !doc.Pinned {
		t.Fatalf("pinned doc = %+v, want pinned petitlyrics", doc)
	}

	select {
	case <-cancelled:
	default:
		t.Fatal("SelectLyricsProvider did not cancel the active chain")
	}

	svc.lyrics.mu.Lock()
	jobPath, jobID, donePath, doneDoc := svc.lyrics.jobPath, svc.lyrics.jobID, svc.lyrics.donePath, svc.lyrics.done
	_, stillMissing := svc.lyrics.missing[path]
	svc.lyrics.mu.Unlock()
	if jobPath != "" || jobID != 0 {
		t.Fatalf("job bookkeeping = (%q, %d), want invalidated", jobPath, jobID)
	}
	if donePath != path || doneDoc == nil || doneDoc.Provider != "petitlyrics" {
		t.Fatalf("done = (%q, %+v), want the pinned sheet", donePath, doneDoc)
	}
	if stillMissing {
		t.Fatal("pinned path still marked missing")
	}

	// The pinned sheet is on disk.
	if _, err := os.Stat(filepath.Join(root, "molow", "lyrics", "pin-1.lrc")); err != nil {
		t.Fatalf("pinned sidecar missing: %v", err)
	}
}

func TestStartLyricsFetchStaleJobKeepsNewerBookkeeping(t *testing.T) {
	isolateConfig(t)

	svc := newPlayerService()
	svc.player = newFakePlayer()
	for name := range svc.appSettings.Playback.Lyrics.Providers {
		svc.appSettings.Playback.Lyrics.Providers[name] = name == "unison"
	}
	origHTTP := lyricsHTTP
	t.Cleanup(func() { lyricsHTTP = origHTTP })
	lyricsHTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()

			return nil, r.Context().Err()
		}),
	}

	path := "ytm:stale-1"
	meta := lyrics.TrackMeta{Title: "Song", Artist: "Artist", VideoID: "stale-1"}
	svc.lyrics.mu.Lock()
	cancel1, done1, id1 := startLyricsFetch(svc, path, "stale-1", meta)
	svc.lyrics.jobPath = path
	svc.lyrics.jobStop = cancel1
	svc.lyrics.jobDone = done1
	svc.lyrics.jobID = id1
	svc.lyrics.mu.Unlock()

	cancel1()
	svc.lyrics.mu.Lock()
	cancel2, done2, id2 := startLyricsFetch(svc, path, "stale-1", meta)
	if id1 == id2 {
		svc.lyrics.mu.Unlock()
		t.Fatalf("job ids collide: %d", id1)
	}
	svc.lyrics.jobPath = path
	svc.lyrics.jobStop = cancel2
	svc.lyrics.jobDone = done2
	svc.lyrics.jobID = id2
	svc.lyrics.mu.Unlock()

	<-done1

	svc.lyrics.mu.Lock()
	jobPath, jobID, jobDone := svc.lyrics.jobPath, svc.lyrics.jobID, svc.lyrics.jobDone
	_, missing := svc.lyrics.missing[path]
	svc.lyrics.mu.Unlock()
	if jobPath != path || jobID != id2 || jobDone != done2 {
		t.Fatalf("stale job cleared newer bookkeeping: (%q, %d, %v), want id %d", jobPath, jobID, jobDone == done2, id2)
	}
	if missing {
		t.Fatal("cancelled stale job marked the path missing")
	}

	cancel2()
	<-done2
}

package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/lyrics"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// When a track starts, the prefetch runs the chain in the background and
// writes the winning sheet to disk as a sidecar. A pane that opens before the
// chain finishes waits for it. A track with no result is remembered only for
// this session, so the next launch tries again.

// eventLyrics tells the frontend that a sheet was written for a path, so an
// open lyric pane reads it again.
const eventLyrics = "molo:lyrics"

// lyricsJoinWait exceeds ChainBudget so an open pane waits for the chain to
// finish instead of flashing "no lyrics" right before molo:lyrics arrives.
const lyricsJoinWait = lyrics.ChainBudget + 2*time.Second

// lyricsHTTP is the client every provider call uses. A provider answers with
// a few kilobytes, so a request that outlives the chain budget has nothing
// left worth waiting for.
var lyricsHTTP = &http.Client{Timeout: lyrics.ChainBudget + 2*time.Second}

// queuePreprocessLookahead is how many tracks ahead of playback are
// pre-fetched. The window is anchored and moves only with playback.
const queuePreprocessLookahead = 3

type queuePreprocessTarget struct {
	row     QueueRow
	prefKey string
}

// lyricsState is the in-flight and completed prefetch bookkeeping. mu guards
// everything: the fields are written by the snapshot pump and the prefetch
// goroutine, and read by the lyric-pane handler.
type lyricsState struct {
	mu sync.Mutex

	// jobPath and jobStop track the one running prefetch; a track change
	// cancels it through jobStop. jobID distinguishes a finished or
	// cancelled job from a newer one for the same path, so a stale job
	// cannot clear the newer job's bookkeeping.
	jobPath string
	jobStop context.CancelFunc
	jobDone chan struct{}
	jobID   uint64
	jobSeq  atomic.Uint64

	// epoch fences work started before ClearLyricsCache against writing
	// results back afterwards. It stays outside mu so a job can read
	// the current value without joining the bookkeeping lock.
	epoch atomic.Uint64

	// donePath is the path of the last completed prefetch, and done its
	// result when the chain found one. It is nil for a chained miss, and the
	// missing set remembers that only for the session.
	donePath string
	done     *lyrics.Document
	missing  map[string]struct{}

	// Queue pre-processing runs sequentially in a single worker over the next
	// few tracks after QueueIdx so lyrics and translations are cached before
	// playback reaches them.
	preRunning bool
	preQueue   []queuePreprocessTarget
	preDone    map[string]string

	// probeMeta serves the Switch lyrics probes; it has its own lock because a
	// lookup can be slow and must not stall the prefetch bookkeeping above.
	probeMeta  lyricsProbeMeta
	probeCache map[string]map[string]cachedProviderProbe
	probeOrder []string
}

// maxLyricsProbeTracks bounds how many tracks keep per-provider probe results in
// memory so opening Switch lyrics reuses earlier chain attempts and probes.
const maxLyricsProbeTracks = 32

type cachedProviderProbe struct {
	available bool
	syncType  string
	raw       string
	expiresAt time.Time
}

// syncLyrics starts the prefetch for a track that just changed, unless one is
// already running for it, the answer is on disk, or the chain already missed
// it this session. The snapshot pump calls it, so it must never block; the
// disk check only looks in the two directories the loader reads.
func (s *PlayerService) syncLyrics(snap Snapshot) {
	s.syncQueuePreprocess(snap)

	log := s.logger()
	if snap.Path == "" || snap.Duration <= 0 {
		return
	}
	_, _, nativeRef, isRemote := library.ParseRemoteRef(snap.Path)
	if snap.Title == "" && !isRemote {
		// A local track queued but not yet tagged has nothing to search for;
		// the tags arrive with the same pump.
		return
	}

	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()

	// The two answered states are checked first and cost nothing, so a track
	// reported again on the next tick does no disk work. Why a track was
	// skipped is already in the log from the first time.
	if s.lyrics.jobPath == snap.Path || s.lyrics.donePath == snap.Path {
		return
	}
	if _, missed := s.lyrics.missing[snap.Path]; missed {
		return
	}

	// Stop the previous track's chain. Its result no longer belongs to the
	// current track, and a fast skip should not leave requests running until
	// they time out.
	if s.lyrics.jobStop != nil {
		s.lyrics.jobStop()
	}

	if sidecar := s.sidecarPath(snap.Path); sidecar != "" {
		s.lyrics.donePath = snap.Path
		// The stale sheet must go, or a later join serves the previous
		// track's sheet as this one's.
		s.lyrics.done = nil
		log.Debug("lyrics: sidecar already on disk, no fetch", "path", sidecar)

		return
	}
	meta := lyrics.TrackMeta{
		Title:       snap.Title,
		Artist:      snap.Artist,
		Album:       snap.Album,
		DurationSec: int(snap.Duration / 1000),
	}
	var ref string
	if isYTMRef(snap.Path) {
		ref = ytmID(snap.Path)
		meta.VideoID = ref
	} else if isRemote {
		ref = nativeRef
	}
	cancel, done, id := startLyricsFetch(s, snap.Path, ref, meta)
	s.lyrics.jobPath = snap.Path
	s.lyrics.jobStop = cancel
	s.lyrics.jobDone = done
	s.lyrics.jobID = id
	log.Debug("lyrics: chain started", "path", snap.Path, "ref", ref,
		"title", meta.Title, "artist", meta.Artist)
}

// startLyricsFetch launches one chain run and returns the cancel and done
// channel together with the job's identity, so a caller cannot set up only
// half of them. The run does no engine work.
func startLyricsFetch(s *PlayerService, path, ref string, meta lyrics.TrackMeta) (context.CancelFunc, chan struct{}, uint64) {
	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})

	id := s.lyrics.jobSeq.Add(1)
	epoch := s.lyrics.epoch.Load()

	go func() {
		defer close(done)
		log := s.logger()
		doc := s.fetchAndSaveLyrics(ctx, path, ref, meta, epoch)

		stale := ctx.Err() != nil
		s.lyrics.mu.Lock()
		if s.lyrics.epoch.Load() != epoch {
			stale = true
		}
		if s.lyrics.jobID == id {
			s.lyrics.jobPath = ""
			s.lyrics.jobStop = nil
			s.lyrics.jobDone = nil
			s.lyrics.jobID = 0
		}
		if !stale {
			if doc != nil {
				s.lyrics.donePath = path
				s.lyrics.done = doc
			} else {
				// A cancelled chain is not a catalogue miss. The track
				// change killed it mid-flight, so the session keeps no
				// negative entry and the next play runs the chain again.
				s.lyrics.missingMark(path)
			}
		}
		s.lyrics.mu.Unlock()

		if doc != nil && !stale {
			log.Debug("lyrics: sheet concluded", "path", path, "source", doc.Source)
			s.emit(eventLyrics, path)
		} else {
			log.Debug("lyrics: no sheet, session remembers the miss", "path", path)
		}
	}()

	return cancel, done, id
}

// lyricsEpochStale reports whether work fenced by epoch may no longer write
// back: the context was cancelled, or the cache was cleared since.
func (s *PlayerService) lyricsEpochStale(ctx context.Context, epoch uint64) bool {
	if ctx.Err() != nil {
		return true
	}
	return s.lyrics.epoch.Load() != epoch
}

func (s *PlayerService) fetchAndSaveLyrics(ctx context.Context, path, ref string, meta lyrics.TrackMeta, epoch uint64) *lyrics.Document {
	log := s.logger()
	enabled := s.lyricProvidersEnabled()
	order := s.LyricsProviderOrder()
	var nativeDoc *lyrics.Document
	var nativeTried bool
	extras := map[string]lyrics.ExtraFetcher{
		"native": func(nctx context.Context, _ lyrics.TrackMeta) (string, error) {
			nativeTried = true
			tier, ok := s.remoteSheetTier(nctx, path)
			if !ok || tier == nil || len(tier.Lines) == 0 {
				return "", fmt.Errorf("no lyrics")
			}
			nativeDoc = tier
			return lyrics.Serialize(tier), nil
		},
	}
	raw, source, tried, err := lyrics.FetchOrderWithExtras(ctx, lyricsHTTP, meta, order, enabled, extras, log)
	if s.lyricsEpochStale(ctx, epoch) {
		return nil
	}
	s.recordChainProbesAt(path, tried, epoch, true)

	var doc *lyrics.Document
	if err == nil {
		if source == "native" {
			// Automatic source-native lyrics stay in session memory so the
			// external chain retries on the next launch unless pinned explicitly.
			doc = nativeDoc
			log.Debug("lyrics: native tier", "path", path, "lines", len(doc.Lines), "synced", doc.Synced)
		} else {
			if s.lyricsEpochStale(ctx, epoch) {
				return nil
			}
			// The sheet is written in the same shape as every other sidecar,
			// so a restart and the user's editor both read one format. If the
			// save fails, only the session cache is lost.
			target := s.lyricsTarget(path, ref, meta)
			tagged := lyrics.TagProvider(raw, source)
			log.Debug("lyrics: saving the winner", "path", path, "provider", source, "target", target, "bytes", len(tagged))
			if saved, serr := saveLyricsSheet(target, tagged, source); serr != nil {
				log.Warn("lyrics: sidecar save failed", "target", target, "provider", source, "error", serr)
			} else {
				doc = saved
				log.Debug("lyrics: sidecar live", "target", target, "source", source, "lines", len(doc.Lines), "synced", doc.Synced)
			}
		}
	} else {
		log.Debug("lyrics: chain missed", "path", path, "error", err)
	}
	if doc == nil && !nativeTried && !lyricProviderDisabled("native", enabled) && !s.lyricsEpochStale(ctx, epoch) {
		// External providers exhausted ChainBudget before reaching native; give
		// the track's own source one fallback attempt, bounded so a stalled
		// source cannot hold the queue worker past the probe budget.
		fctx, fcancel := context.WithTimeout(ctx, lyricsProbeBudget)
		defer fcancel()
		if tier, ok := s.remoteSheetTier(fctx, path); ok && tier != nil && len(tier.Lines) > 0 {
			if s.lyricsEpochStale(ctx, epoch) {
				return nil
			}
			doc = tier
			s.recordChainProbesAt(path, []lyrics.ProviderResult{{Provider: "native", Raw: lyrics.Serialize(tier), Err: nil}}, epoch, true)
			log.Debug("lyrics: catalogue tier", "path", path, "lines", len(tier.Lines), "synced", tier.Synced)
		}
	}

	return doc
}

func (s *PlayerService) syncQueuePreprocess(snap Snapshot) {
	if len(snap.Queue) == 0 {
		return
	}
	start := snap.QueueIdx + 1
	if start < 0 {
		start = 0
	}
	if start >= len(snap.Queue) {
		return
	}

	targetLang, provider := s.translationPrefs()
	prefKey := targetLang + "\x00" + provider

	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()

	var targets []queuePreprocessTarget
	end := min(start+queuePreprocessLookahead, len(snap.Queue))
	for i := start; i < end; i++ {
		row := snap.Queue[i]
		if row.Path == "" || row.Path == snap.Path {
			continue
		}
		_, _, _, isRemote := library.ParseRemoteRef(row.Path)
		if row.Title == "" && !isRemote {
			continue
		}
		if s.lyrics.preDone[row.Path] == prefKey {
			continue
		}
		if _, missed := s.lyrics.missing[row.Path]; missed {
			continue
		}
		targets = append(targets, queuePreprocessTarget{row: row, prefKey: prefKey})
	}
	if len(targets) == 0 {
		return
	}

	s.lyrics.preQueue = targets
	if !s.lyrics.preRunning {
		s.lyrics.preRunning = true
		go s.runQueuePreprocess()
	}
}

func (s *PlayerService) runQueuePreprocess() {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	log := s.logger()

	for {
		if ctx.Err() != nil {
			s.lyrics.mu.Lock()
			s.lyrics.preRunning = false
			s.lyrics.preQueue = nil
			s.lyrics.mu.Unlock()
			return
		}

		s.lyrics.mu.Lock()
		if len(s.lyrics.preQueue) == 0 {
			s.lyrics.preRunning = false
			s.lyrics.mu.Unlock()
			return
		}
		target := s.lyrics.preQueue[0]
		s.lyrics.preQueue = s.lyrics.preQueue[1:]
		path := target.row.Path
		alreadyDone := s.lyrics.preDone[path] == target.prefKey
		_, missed := s.lyrics.missing[path]
		activeJob := s.lyrics.jobPath == path
		epoch := s.lyrics.epoch.Load()
		s.lyrics.mu.Unlock()

		if alreadyDone || missed || activeJob {
			continue
		}

		doc, _ := s.readLyrics(path)
		fetched := false
		if doc == nil {
			ref, meta := s.trackLyricsMeta(target.row)
			doc = s.fetchAndSaveLyrics(ctx, path, ref, meta, epoch)
			if doc == nil {
				if !s.lyricsEpochStale(ctx, epoch) {
					s.lyrics.mu.Lock()
					s.lyrics.missingMark(path)
					s.lyrics.mu.Unlock()
				}
				continue
			}
			fetched = true
		}

		if _, err := s.translateDocument(ctx, doc); err != nil && ctx.Err() == nil {
			log.Debug("lyrics: queue pre-translation skipped", "path", path, "error", err)
		}

		if !s.lyricsEpochStale(ctx, epoch) {
			s.lyrics.mu.Lock()
			if s.lyrics.preDone == nil {
				s.lyrics.preDone = map[string]string{}
			}
			s.lyrics.preDone[path] = target.prefKey
			s.lyrics.mu.Unlock()
			if fetched {
				s.emit(eventLyrics, path)
			}
			log.Debug("lyrics: queue track preprocessed", "path", path, "provider", doc.Provider)
		}
	}
}

func (s *PlayerService) trackLyricsMeta(row QueueRow) (ref string, meta lyrics.TrackMeta) {
	meta = lyrics.TrackMeta{
		Title:  row.Title,
		Artist: row.Artist,
		Album:  row.Album,
	}
	_, _, nativeRef, isRemote := library.ParseRemoteRef(row.Path)
	if isYTMRef(row.Path) {
		ref = ytmID(row.Path)
		meta.VideoID = ref
		if s.ytm != nil {
			if t, ok := s.ytm.lookup(row.Path); ok && t.DurationMs > 0 {
				meta.DurationSec = int(t.DurationMs / 1000)
			}
		}
		if meta.DurationSec == 0 {
			if cat, ok := s.catalogYTMTrack(row.Path); ok && cat.DurationMs > 0 {
				meta.DurationSec = int(cat.DurationMs / 1000)
			}
		}
		return ref, meta
	}
	if isRemote {
		ref = nativeRef
		if tr, ok := s.catalogNavidromeTrack(row.Path); ok && tr.DurationMs > 0 {
			meta.DurationSec = int(tr.DurationMs / 1000)
		}
		return ref, meta
	}

	s.libMu.Lock()
	store := s.libStore
	s.libMu.Unlock()
	if store != nil {
		if tr, ok, err := store.TrackByRef(row.Path); err == nil && ok && tr.DurationMs > 0 {
			meta.DurationSec = int(tr.DurationMs / 1000)
		}
	}

	return "", meta
}

func (s *PlayerService) preferredTranslationLang() string {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.Playback.Lyrics.TranslationLanguage
}

func (s *PlayerService) remoteSheetTier(ctx context.Context, path string) (*lyrics.Document, bool) {
	if ctx != nil && ctx.Err() != nil {
		return nil, false
	}
	var doc *lyrics.Document
	if s.sources != nil {
		if d, err := s.sources.FetchLyrics(ctx, path); err == nil && d != nil {
			doc = d
		}
	} else if isYTMRef(path) {
		if d, ok := s.ytmSheetTierCtx(ctx, path); ok {
			doc = d
		}
	}
	if doc != nil && doc.Synced && len(doc.Lines) > 0 {
		return doc, true
	}
	if isYTMRef(path) && (ctx == nil || ctx.Err() == nil) {
		if ytDoc, ok := fetchYouTubeCaptions(ctx, lyricsHTTP, ytmID(path), s.preferredTranslationLang()); ok {
			return ytDoc, true
		}
	}
	if doc != nil && len(doc.Lines) > 0 {
		return doc, true
	}

	return nil, false
}

// sidecarPath returns an enabled cached lyric file on disk for path, or ""
// when the chain must run instead.
func (s *PlayerService) sidecarPath(path string) string {
	doc, err := s.readLyrics(path)
	if err != nil || doc == nil {
		return ""
	}

	return doc.Source
}

// lyricsTarget is where a fetched sheet is written. A local track follows the
// save-location setting; a YouTube Music reference always goes to the
// configured lyrics folder as <videoId>.lrc, the only place the loader can
// find it again.
func (s *PlayerService) lyricsTarget(path, ref string, meta lyrics.TrackMeta) string {
	if ref != "" {
		return filepath.Join(s.lyricsDir(), ref+".lrc")
	}

	// For a local track the sidecar is named after the audio file itself. If
	// it were named from the fetched metadata, an unlabeled rip like
	// "Track01.mp3" could never find it, and every play where the tags and the
	// file name disagree would rewrite it.
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.TrimSpace(stem) == "" {
		return ""
	}

	dir := filepath.Dir(path)
	switch s.lyricsSaveLocation() {
	case "beside":
		return filepath.Join(dir, stem+".lrc")
	default:
		return filepath.Join(dir, "lyrics", stem+".lrc")
	}
}

func (s *PlayerService) lyricsSaveLocation() string {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.Playback.Lyrics.SaveLocation
}

func (s *PlayerService) lyricProvidersEnabled() map[string]bool {
	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback.Lyrics
	s.appSettingsMu.Unlock()

	enabled := make(map[string]bool, len(cfg.Providers))
	for name, on := range cfg.Providers {
		enabled[name] = on
	}

	return enabled
}

// lyricsDir is the folder where YouTube Music sheets are cached: the
// configured one, or the default under the config dir. It is created the
// first time it is needed.
func (s *PlayerService) lyricsDir() (dir string) {
	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback.Lyrics
	s.appSettingsMu.Unlock()

	if cfg.Folder != "" {
		return cfg.Folder
	}
	if base, err := os.UserConfigDir(); err == nil {
		dir = filepath.Join(base, "molow", "lyrics")
	}
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}

	return dir
}

// lyricsDirs is the search list the loader gets for a reference.
func (s *PlayerService) lyricsDirs() []string {
	if d := s.lyricsDir(); d != "" {
		return []string{d}
	}

	return nil
}

// PickLyricsFolder shows the native folder picker for the YouTube Music lyric
// cache. It queues nothing; storage happens through SetAppSettings.
func (s *PlayerService) PickLyricsFolder() (string, error) {
	app := application.Get()
	if app == nil {
		return "", fmt.Errorf("no application")
	}

	dir, err := app.Dialog.OpenFile().
		SetTitle("Choose a lyrics folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}

	return dir, nil
}

// OpenLyricsFolder opens the active YouTube Music lyric cache folder in the
// system file manager, creating it first if it does not exist yet.
func (s *PlayerService) OpenLyricsFolder() error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("no application")
	}
	dir := s.lyricsDir()
	if dir == "" {
		return fmt.Errorf("lyrics folder unavailable")
	}

	return app.Env.OpenFileManager(dir, false)
}

// LyricsCacheClear reports what ClearLyricsCache removed: the sidecar count
// and their total size in bytes.
type LyricsCacheClear struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// ClearLyricsCache deletes the sidecars in the YouTube Music lyrics folder, so
// the next play fetches them again. Only .lrc files directly inside the folder
// go: the folder can be user-chosen, and a nested folder or an unrelated file
// there was not written by the cache.
func (s *PlayerService) ClearLyricsCache() (LyricsCacheClear, error) {
	removed := LyricsCacheClear{}
	var failures []error

	// Cancel and fence in-flight work first, so a chain or queue prefetch
	// that finishes during the wipe cannot write a sheet back.
	s.clearProbeMeta()
	s.lyrics.mu.Lock()
	s.lyrics.bumpEpochLocked()
	s.lyrics.mu.Unlock()

	if dir := s.lyricsDir(); dir != "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			failures = append(failures, err)
		} else {
			for _, entry := range entries {
				if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".lrc") {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					failures = append(failures, err)
					continue
				}
				if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
					failures = append(failures, err)
					continue
				}
				removed.Files++
				removed.Bytes += info.Size()
			}
		}
	}

	if tdir := s.translationsDir(); tdir != "" {
		if entries, err := os.ReadDir(tdir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					failures = append(failures, err)
					continue
				}
				if err := os.Remove(filepath.Join(tdir, entry.Name())); err != nil {
					failures = append(failures, err)
					continue
				}
				removed.Files++
				removed.Bytes += info.Size()
			}
		} else if !os.IsNotExist(err) {
			failures = append(failures, err)
		}
	}

	s.lyrics.mu.Lock()
	s.lyrics.preDone = nil
	s.lyrics.missing = nil
	s.lyrics.donePath = ""
	s.lyrics.done = nil
	s.lyrics.clearProbeCacheLocked()
	s.lyrics.mu.Unlock()

	return removed, errors.Join(failures...)
}

// joinLyrics returns the prefetch's result, waiting for a chain that is still
// running and reporting one that finished after the pane stopped looking. The
// wait is bounded, and the event announces the sidecar whenever it arrives.
func (s *PlayerService) joinLyrics(path string) (*lyrics.Document, bool) {
	s.lyrics.mu.Lock()
	if s.lyrics.donePath == path {
		doc := s.lyrics.done
		s.lyrics.mu.Unlock()

		return doc, doc != nil
	}
	job := s.lyrics.jobPath == path
	ch := s.lyrics.jobDone
	s.lyrics.mu.Unlock()
	if !job {
		return nil, false
	}

	select {
	case <-ch:
	case <-time.After(lyricsJoinWait):
		return nil, false
	}

	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()
	if s.lyrics.donePath == path {
		return s.lyrics.done, s.lyrics.done != nil
	}

	return nil, false
}

// missingMark records the session's negative cache for a path.
func (l *lyricsState) missingMark(path string) {
	if l.missing == nil {
		l.missing = map[string]struct{}{}
	}
	l.missing[path] = struct{}{}
}

// instrumentalMarks fills long silences and the track's tail in the sheet the
// pane draws. The marks stay in memory; the sidecar keeps the provider's text
// untouched. The duration is only known for the track that is playing.
func (s *PlayerService) instrumentalMarks(path string, doc *lyrics.Document) *lyrics.Document {
	var duration int64
	if s.player != nil {
		if snap := s.Snapshot(); snap.Path == path {
			duration = snap.Duration
		}
	}

	out := *doc
	out.Lines = lyrics.MarkInstrumental(doc.Lines, duration)

	return &out
}

func lyricProviderDisabled(provider string, enabled map[string]bool) bool {
	if provider == "" || len(enabled) == 0 {
		return false
	}
	on, known := enabled[provider]

	return known && !on
}

func (s *PlayerService) resetLyricsProviders() {
	s.clearProbeMeta()
	s.lyrics.mu.Lock()
	s.lyrics.bumpEpochLocked()
	s.lyrics.donePath = ""
	s.lyrics.done = nil
	s.lyrics.missing = nil
	s.lyrics.preDone = nil
	s.lyrics.mu.Unlock()

	if s.player == nil {
		return
	}
	if snap := s.Snapshot(); snap.Path != "" {
		s.syncLyrics(snap)
		s.emit(eventLyrics, snap.Path)
	}
}

// readLyrics is the disk half of the lyric pane, for local tracks and cached
// references alike.
func (s *PlayerService) readLyrics(path string) (*lyrics.Document, error) {
	doc, err := s.readLyricsUnfiltered(path)
	if err != nil || doc == nil {
		return doc, err
	}
	if !doc.Pinned && lyricProviderDisabled(doc.Provider, s.lyricProvidersEnabled()) {
		return nil, nil
	}

	return doc, nil
}

func (s *PlayerService) readLyricsUnfiltered(path string) (*lyrics.Document, error) {
	switch {
	case isYTMRef(path):
		return lyrics.LoadRef(ytmID(path), s.lyricsDirs())
	default:
		if _, _, native, ok := library.ParseRemoteRef(path); ok {
			return lyrics.LoadRef(native, s.lyricsDirs())
		}

		return lyrics.Load(path)
	}
}

// LyricsProviderCandidate describes one provider's lyric availability for a track.
type LyricsProviderCandidate struct {
	Provider  string           `json:"provider"`
	Available bool             `json:"available"`
	SyncType  string           `json:"syncType,omitempty"`
	Raw       string           `json:"raw,omitempty"`
	Doc       *lyrics.Document `json:"doc,omitempty"`
}

// LyricsProviderOrder returns the configured provider chain order. Custom
// order overrides the preset default until a preset is re-selected in settings.
func (s *PlayerService) LyricsProviderOrder() []string {
	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback.Lyrics
	s.appSettingsMu.Unlock()

	if len(cfg.ProviderOrder) > 0 {
		return slices.Clone(cfg.ProviderOrder)
	}

	return slices.Clone(lyrics.ChainOrderForPreset(cfg.ProviderPreset))
}

// SetLyricsProviderOrder persists a custom provider priority order and updates
// the active preset to "custom" unless the resulting order matches a preset.
func (s *PlayerService) SetLyricsProviderOrder(order []string) ([]string, error) {
	s.appSettingsMu.Lock()
	cfg := s.appSettings.Playback.Lyrics
	fallback := lyrics.ChainOrderForPreset(cfg.ProviderPreset)
	normalized := lyrics.NormalizeOrder(order, fallback)
	petitOn := true
	if on, known := cfg.Providers["petitlyrics"]; known {
		petitOn = on
	}
	preset := lyrics.PresetForOrder(normalized, petitOn)
	s.appSettings.Playback.Lyrics.ProviderPreset = preset
	if preset == lyrics.PresetCustom {
		s.appSettings.Playback.Lyrics.ProviderOrder = normalized
	} else {
		s.appSettings.Playback.Lyrics.ProviderOrder = nil
	}
	next := s.appSettings
	next.Playback.Lyrics.ProviderOrder = slices.Clone(s.appSettings.Playback.Lyrics.ProviderOrder)
	next.Playback.Lyrics.Providers = maps.Clone(s.appSettings.Playback.Lyrics.Providers)
	s.appSettingsMu.Unlock()

	// A new order makes the per-provider probe cache stale, but the sheet
	// already on screen stays: only the probe results are dropped.
	s.clearProbeMeta()
	s.lyrics.mu.Lock()
	s.lyrics.clearProbeCacheLocked()
	s.lyrics.mu.Unlock()

	s.emit(eventSettings, next)
	if err := saveAppSettings(s.logger(), next); err != nil {
		return slices.Clone(normalized), err
	}

	return slices.Clone(normalized), nil
}

func (s *PlayerService) promoteLyricsProvider(provider string) {
	promoted := lyrics.PromoteOrder(s.LyricsProviderOrder(), provider)
	if _, err := s.SetLyricsProviderOrder(promoted); err != nil {
		s.logger().Warn("lyrics: could not persist promoted provider order", "provider", provider, "error", err)
	}
}

// lyricsProbeBudget caps one provider probe. A provider that is slower has
// nothing worth previewing, and the modal row reports it as unavailable.
const lyricsProbeBudget = 8 * time.Second

// lyricsProbeMetaTTL is how long the resolved track metadata is reused, so the
// concurrent probes of one modal open resolve it once.
const lyricsProbeMetaTTL = 30 * time.Second

// lyricsProbeMissTTL is how long a clean provider miss stays cached, so a
// transient catalogue hiccup does not hold a provider unavailable for the
// whole session.
const lyricsProbeMissTTL = 30 * time.Second

// lyricsProbeMeta memoizes the metadata lookup behind the Switch lyrics probes.
// mu stays held while the lookup runs, so concurrent probes wait for the first
// answer instead of each assembling a full snapshot.
type lyricsProbeMeta struct {
	mu   sync.Mutex
	path string
	ref  string
	meta lyrics.TrackMeta
	at   time.Time
}

// ProbeLyricsProvider queries one provider for path and returns whether timed
// lyrics are available along with a preview document.
func (s *PlayerService) ProbeLyricsProvider(path, provider string) (LyricsProviderCandidate, error) {
	start := time.Now()
	out, cached, err := s.probeLyricsProvider(path, provider)
	s.logger().Debug("lyrics: provider probe", "path", path, "provider", out.Provider,
		"available", out.Available, "sync", out.SyncType, "cached", cached,
		"elapsed", time.Since(start).Round(time.Millisecond))

	return out, err
}

func (s *PlayerService) probeLyricsProvider(path, provider string) (LyricsProviderCandidate, bool, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	out := LyricsProviderCandidate{Provider: provider}
	if path == "" || provider == "" {
		return out, false, nil
	}

	if cached, err := s.readLyricsUnfiltered(path); err == nil && cached != nil &&
		strings.EqualFold(cached.Provider, provider) &&
		cached.Synced && len(cached.Lines) > 0 && cached.Source != "" {
		if rawBytes, rerr := os.ReadFile(cached.Source); rerr == nil && len(rawBytes) > 0 {
			out.Available = true
			out.SyncType = lyricSyncType(cached)
			out.Raw = string(rawBytes)
			out.Doc = s.romanizeLyrics(s.instrumentalMarks(path, cached))

			return out, true, nil
		}
	}

	if hit, ok := s.getProbeCache(path, provider); ok {
		return s.candidateFromProbe(path, provider, hit), true, nil
	}

	epoch := s.lyrics.epoch.Load()

	_, meta, ok := s.probeMetaFor(path)
	if !ok {
		return out, false, nil
	}

	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, lyricsProbeBudget)
	defer cancel()

	var (
		raw string
		err error
	)
	if provider == "native" {
		if tier, ok := s.remoteSheetTier(ctx, path); ok && tier != nil && len(tier.Lines) > 0 {
			raw = lyrics.Serialize(tier)
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
			err = ctx.Err()
		} else {
			err = lyrics.ErrNoLyrics
		}
	} else {
		raw, err = lyrics.FetchProvider(ctx, lyricsHTTP, provider, meta)
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return out, false, err
	}

	entry, cacheable := probeEntryForResult(provider, lyrics.ProviderResult{Provider: provider, Raw: raw, Err: err})
	if cacheable {
		s.setProbeCacheEpoch(path, provider, entry, epoch, true)
	}
	_, doc := probeEntryFromRaw(provider, raw)
	if entry.available && doc != nil {
		out.Available = true
		out.SyncType = entry.syncType
		out.Raw = entry.raw
		out.Doc = s.romanizeLyrics(s.instrumentalMarks(path, doc))
	}

	return out, false, nil
}

func (s *PlayerService) candidateFromProbe(path, provider string, hit cachedProviderProbe) LyricsProviderCandidate {
	out := LyricsProviderCandidate{Provider: provider}
	if !hit.available || hit.raw == "" {
		return out
	}
	doc, err := lyrics.ParseDocument(hit.raw)
	if err != nil || !doc.Synced || len(doc.Lines) == 0 {
		return out
	}
	if doc.Provider == "" {
		doc.Provider = provider
	}
	out.Available = true
	out.SyncType = hit.syncType
	out.Raw = hit.raw
	out.Doc = s.romanizeLyrics(s.instrumentalMarks(path, doc))

	return out
}

func probeEntryFromRaw(provider, raw string) (cachedProviderProbe, *lyrics.Document) {
	if strings.TrimSpace(raw) == "" {
		return cachedProviderProbe{}, nil
	}
	doc, err := lyrics.ParseDocument(raw)
	if err != nil || !doc.Synced || len(doc.Lines) == 0 {
		return cachedProviderProbe{}, nil
	}
	if doc.Provider == "" {
		doc.Provider = provider
	}
	syncType := lyricSyncType(doc)
	if syncType == "line" && lyrics.Quality(raw) >= 3 {
		syncType = "word"
	}

	return cachedProviderProbe{
		available: true,
		syncType:  syncType,
		raw:       raw,
	}, doc
}

// probeEntryForResult classifies one chain attempt for the probe cache. A
// clean miss is cached behind a short TTL; a transient failure is dropped so
// the next probe retries instead of serving a poisoned unavailable.
func probeEntryForResult(provider string, r lyrics.ProviderResult) (cachedProviderProbe, bool) {
	if entry, doc := probeEntryFromRaw(provider, r.Raw); doc != nil {
		return entry, true
	}
	if r.Raw != "" || !isCleanProviderMiss(r.Err) {
		return cachedProviderProbe{}, false
	}
	entry := cachedProviderProbe{expiresAt: time.Now().Add(lyricsProbeMissTTL)}

	return entry, true
}

func (s *PlayerService) recordChainProbes(path string, tried []lyrics.ProviderResult) {
	s.recordChainProbesAt(path, tried, 0, false)
}

// recordChainProbesAt stores the chain results unless the cache was cleared
// since epoch was captured.
func (s *PlayerService) recordChainProbesAt(path string, tried []lyrics.ProviderResult, epoch uint64, check bool) {
	if path == "" || len(tried) == 0 {
		return
	}
	entries := make(map[string]cachedProviderProbe, len(tried))
	for _, r := range tried {
		provider := strings.ToLower(strings.TrimSpace(r.Provider))
		if provider == "" {
			continue
		}
		if entry, ok := probeEntryForResult(provider, r); ok {
			entries[provider] = entry
		}
	}
	if len(entries) == 0 {
		return
	}

	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()
	if check && s.lyrics.epoch.Load() != epoch {
		return
	}
	bucket := s.ensureProbeBucketLocked(path)
	for provider, entry := range entries {
		bucket[provider] = entry
	}
}

// isCleanProviderMiss reports whether err is a provider's clean "no lyrics"
// answer rather than a transient network, HTTP, or server failure.
func isCleanProviderMiss(err error) bool {
	return err != nil && errors.Is(err, lyrics.ErrNoLyrics)
}

func (s *PlayerService) getProbeCache(path, provider string) (cachedProviderProbe, bool) {
	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()

	return s.probeCacheLocked(path, provider)
}

func (s *PlayerService) probeCacheLocked(path, provider string) (cachedProviderProbe, bool) {
	bucket := s.lyrics.probeCache[path]
	if bucket == nil {
		return cachedProviderProbe{}, false
	}
	entry, ok := bucket[provider]
	if !ok {
		return cachedProviderProbe{}, false
	}
	if !entry.expiresAt.IsZero() && time.Now().After(entry.expiresAt) {
		delete(bucket, provider)

		return cachedProviderProbe{}, false
	}

	return entry, true
}

func (s *PlayerService) setProbeCache(path, provider string, entry cachedProviderProbe) {
	s.setProbeCacheEpoch(path, provider, entry, 0, false)
}

// setProbeCacheEpoch stores a probe result unless the cache was cleared
// since epoch was captured. A zero check skips the fence so a caller with
// no work in flight can store freely.
func (s *PlayerService) setProbeCacheEpoch(path, provider string, entry cachedProviderProbe, epoch uint64, check bool) {
	if path == "" || provider == "" {
		return
	}
	s.lyrics.mu.Lock()
	defer s.lyrics.mu.Unlock()

	if check && s.lyrics.epoch.Load() != epoch {
		return
	}
	bucket := s.ensureProbeBucketLocked(path)
	bucket[provider] = entry
}

func (s *PlayerService) ensureProbeBucketLocked(path string) map[string]cachedProviderProbe {
	if s.lyrics.probeCache == nil {
		s.lyrics.probeCache = make(map[string]map[string]cachedProviderProbe)
	}
	if bucket := s.lyrics.probeCache[path]; bucket != nil {
		return bucket
	}
	if len(s.lyrics.probeOrder) >= maxLyricsProbeTracks {
		evict := s.lyrics.probeOrder[0]
		s.lyrics.probeOrder = s.lyrics.probeOrder[1:]
		delete(s.lyrics.probeCache, evict)
	}
	bucket := make(map[string]cachedProviderProbe)
	s.lyrics.probeCache[path] = bucket
	s.lyrics.probeOrder = append(s.lyrics.probeOrder, path)

	return bucket
}

// probeMetaResolved reports whether meta carries enough of the track to
// search with. A fallback record with no title or no length is not cached,
// because the real tags can still turn up within the TTL.
func probeMetaResolved(meta lyrics.TrackMeta) bool {
	return meta.Title != "" && meta.DurationSec > 0
}

// probeMetaFor resolves the search metadata for path once per burst of probes.
func (s *PlayerService) probeMetaFor(path string) (string, lyrics.TrackMeta, bool) {
	c := &s.lyrics.probeMeta
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.path == path && time.Since(c.at) < lyricsProbeMetaTTL && probeMetaResolved(c.meta) {
		return c.ref, c.meta, true
	}
	ref, meta, ok := s.lyricsMetaForPath(path)
	if ok && probeMetaResolved(meta) {
		c.path, c.ref, c.meta, c.at = path, ref, meta, time.Now()
	}

	return ref, meta, ok
}

// clearProbeMetaLocked resets the probe metadata memo. Caller holds c.mu.
func (c *lyricsProbeMeta) clearLocked() {
	c.path, c.ref = "", ""
	c.meta = lyrics.TrackMeta{}
	c.at = time.Time{}
}

// clearProbeMeta drops the probe metadata memo.
func (s *PlayerService) clearProbeMeta() {
	c := &s.lyrics.probeMeta
	c.mu.Lock()
	c.clearLocked()
	c.mu.Unlock()
}

// clearProbeCacheLocked drops the probe cache and its order list. Caller
// holds lyrics.mu.
func (l *lyricsState) clearProbeCacheLocked() {
	l.probeCache = nil
	l.probeOrder = nil
}

// bumpEpochLocked advances the cache epoch and cancels the running job.
// Caller holds mu.
func (l *lyricsState) bumpEpochLocked() {
	if l.jobStop != nil {
		l.jobStop()
	}
	l.jobPath = ""
	l.jobStop = nil
	l.jobDone = nil
	l.jobID = 0
	l.epoch.Add(1)
	l.preQueue = nil
	l.clearProbeCacheLocked()
}

const (
	lyricSwitchSelectOnly = "select"
	lyricSwitchPromoteTop = "promote"
)

// SelectLyricsProvider saves raw from provider as path's active pinned sidecar
// and returns the prepared lyric document.
func (s *PlayerService) SelectLyricsProvider(path, provider, raw string) (*lyrics.Document, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if path == "" || provider == "" || strings.TrimSpace(raw) == "" {
		return nil, errors.New("lyrics: invalid provider selection")
	}

	ref, meta, _ := s.lyricsMetaForPath(path)
	target := s.lyricsTarget(path, ref, meta)
	if target == "" {
		return nil, errors.New("lyrics: cannot resolve target sidecar path")
	}

	var tagged string
	if provider == "native" {
		tagged = lyrics.TagPinned(lyrics.SetProviderTag(raw, "native"))
	} else {
		tagged = lyrics.TagPinned(lyrics.TagProvider(raw, provider))
	}
	// Cancel any chain still running for this path first, so it cannot
	// overwrite the pinned selection with its own winner.
	s.lyrics.mu.Lock()
	if s.lyrics.jobPath == path {
		if s.lyrics.jobStop != nil {
			s.lyrics.jobStop()
		}
		s.lyrics.jobPath = ""
		s.lyrics.jobStop = nil
		s.lyrics.jobDone = nil
		s.lyrics.jobID = 0
	}
	s.lyrics.mu.Unlock()

	doc, err := saveLyricsSheet(target, tagged, provider)
	if err != nil {
		return nil, err
	}

	s.lyrics.mu.Lock()
	delete(s.lyrics.missing, path)
	delete(s.lyrics.preDone, path)
	s.lyrics.donePath = path
	s.lyrics.done = doc
	s.lyrics.mu.Unlock()

	s.appSettingsMu.Lock()
	promoteOnSelect := s.appSettings.Playback.Lyrics.SwitchSelectAction == lyricSwitchPromoteTop
	s.appSettingsMu.Unlock()
	if promoteOnSelect {
		s.promoteLyricsProvider(provider)
	}
	s.emit(eventLyrics, path)

	return s.romanizeLyrics(s.instrumentalMarks(path, doc)), nil
}

func saveLyricsSheet(target, tagged, provider string) (*lyrics.Document, error) {
	if target == "" {
		return nil, errors.New("lyrics: empty target path")
	}
	if err := lyrics.Write(target, tagged); err != nil {
		return nil, err
	}
	doc, err := lyrics.ParseDocument(tagged)
	if err != nil {
		return nil, err
	}
	doc.Source = target
	if doc.Provider == "" {
		doc.Provider = provider
	}

	return doc, nil
}

func lyricSyncType(doc *lyrics.Document) string {
	if doc == nil || !doc.Synced {
		return ""
	}
	for _, line := range doc.Lines {
		if len(line.Words) > 0 {
			return "word"
		}
		if line.Background != nil && len(line.Background.Words) > 0 {
			return "word"
		}
	}

	return "line"
}

func (s *PlayerService) lyricsMetaForPath(path string) (string, lyrics.TrackMeta, bool) {
	if s.player != nil {
		snap := s.Snapshot()
		if snap.Path == path {
			ref, meta := s.trackLyricsMeta(QueueRow{
				Path:   snap.Path,
				Title:  snap.Title,
				Artist: snap.Artist,
				Album:  snap.Album,
			})
			if snap.Duration > 0 {
				meta.DurationSec = int(snap.Duration / 1000)
			}
			_, _, _, isRemote := library.ParseRemoteRef(path)
			return ref, meta, meta.Title != "" || isRemote
		}
		for _, row := range snap.Queue {
			if row.Path == path {
				ref, meta := s.trackLyricsMeta(row)
				_, _, _, isRemote := library.ParseRemoteRef(path)
				return ref, meta, meta.Title != "" || isRemote
			}
		}
	}

	s.libMu.Lock()
	store := s.libStore
	s.libMu.Unlock()
	if store != nil {
		if tr, ok, err := store.TrackByRef(path); err == nil && ok {
			ref, meta := s.trackLyricsMeta(QueueRow{
				Path:   path,
				Title:  tr.Title,
				Artist: tr.Artist,
				Album:  tr.Album,
			})
			if tr.DurationMs > 0 {
				meta.DurationSec = int(tr.DurationMs / 1000)
			}
			return ref, meta, true
		}
	}

	if isYTMRef(path) {
		ref := ytmID(path)
		return ref, lyrics.TrackMeta{VideoID: ref}, true
	}

	return "", lyrics.TrackMeta{}, false
}

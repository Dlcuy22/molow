// Package backend adapts the molo audio engine to Wails v3 services, events,
// and desktop integrations.
package backend

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molo/provider"
	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/downloadtrack"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	"github.com/dlcuy22/molow/internal/spectrum"
	"github.com/dlcuy22/molow/internal/trackcache"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails event channels subscribed to by the frontend.
const (
	// Emitted on state changes and at 4 Hz, kept compact under Wails' 8 KB inline limit.
	eventPlayback         = "molo:playback"
	eventConnectionFailed = "molo:connection-failed"
	eventQueue            = "molo:queue"
	eventFrame            = "molo:spectrum"
	eventEffectMeters     = "molo:effect-meters" // Runs on effectMeterInterval for smooth needle motion.
	eventSettings         = "molo:settings"
	eventWindowMinimized  = "molo:window-minimized" // Lets the UI pause video decode and animations while hidden.
)

// Poll interval for playback position because engine events only fire on discrete changes.
const positionInterval = 250 * time.Millisecond

// Fast 60 Hz meter tick so gain-reduction needles track frames without full snapshots.
const effectMeterInterval = 16 * time.Millisecond

// PlayerService exposes the molo player, library state, and desktop bridges as a Wails singleton.
type PlayerService struct {
	player molo.Player

	mu        sync.Mutex
	lastError string
	seek      seekLoadState
	// openRefs counts active remote Open/Opener calls per track ref so the UI
	// shows a spinner during uncached resolution and initial download.
	openRefs map[string]int
	// indexedQueue tracks the last queue seen by tagIndex so 4 Hz ticks skip unchanged queues.
	indexedQueue []string

	emitMu       sync.Mutex
	hasEmitted   bool
	lastPlayback PlaybackSnapshot
	lastQueue    QueueSnapshot
	emitHook     func(name string, data any)

	events  <-chan molo.Event
	tap     molo.Tap
	closing chan struct{}
	wg      sync.WaitGroup

	// index caches local tags for search, and ctx cancels open file reads on shutdown.
	index  *tagIndex
	ctx    context.Context
	cancel context.CancelFunc

	// ytm and ytmProv manage remote track metadata and stream resolution outside the engine.
	ytm     *ytmIndex
	ytmProv *ytmProvider

	coverHintsMu sync.Mutex
	coverHints   map[string]string

	// searchMu guards the bounded palette search cache cleared on shutdown.
	searchMu    sync.Mutex
	searchCache map[string][]YTMResult

	// preview auditions tracks on a second player so the main track stays paused underneath.
	preview *previewer

	// art owns canonical <= 512px cover storage, data URLs, and accent palettes.
	art           *artwork.Store
	stockBackdrop []byte

	// tracks owns the size-bounded on-disk LRU cache for streamed online tracks.
	tracks *trackcache.Store
	// downloads owns persistent tracks saved under Music/MoLow.
	downloads  *downloadtrack.Store
	offlineMu  sync.Mutex
	dlMetaMu   sync.Mutex
	dlMeta     map[string]dlMetaCacheEntry
	streams    *trackcache.StreamTracker
	seekWake   chan struct{}
	playListMu sync.Mutex

	// videoCache caches resolved H.264 video stream URLs for /video/ range proxying.
	videoCacheMu       sync.Mutex
	videoCache         *videoFormatCache
	videoProxy         videoHTTPProxy
	videoKindMu        sync.Mutex
	videoKindInflight  map[string]struct{}
	videoKindChecked   map[string]struct{}
	musicVideoMu         sync.Mutex
	musicVideoByRef      map[string]string
	musicVideoMeta       map[string]musicVideoResolution
	musicVideoInflight   map[string]struct{}
	musicVideoChecked    map[string]struct{}
	musicVideoLastLogged string

	// queueHydrateDone remembers attempted refs: queueRows runs inside Snapshot on every
	// emit, so an unremembered miss would retry the song lookup every tick.
	queueHydrateMu       sync.Mutex
	queueHydrateInflight map[string]struct{}
	queueHydrateDone     map[string]struct{}

	albumCoverMu       sync.Mutex
	albumCoverInflight map[string]chan struct{}
	albumCoverCache    map[string]string

	playlistCoverMu       sync.Mutex
	playlistCoverInflight map[string]chan struct{}
	playlistCoverCache    map[string]string

	// spectrumMu guards visualizer config, runner, gate flags, and last-frame deduplication.
	spectrumMu  sync.Mutex
	spectrumCfg spectrum.Config
	runner      *spectrum.Runner
	// spectrumEnabled gates FFT work while keeping the runner alive across toggles.
	spectrumEnabled bool
	// windowHidden mirrors native minimize state because minimized WebView2 keeps compositing frames.
	windowHidden bool
	// albumPlayerOpen idles the spectrum pump while the visualizer sheet is unmounted.
	albumPlayerOpen bool
	// albumPlayerQueueOpen and queueCoverBarsAccurate run the tap for accurate queue bars when the main visualizer is off.
	albumPlayerQueueOpen    bool
	queueCoverBarsAccurate  bool
	queueBarsInit           bool
	queueBarsShown          bool
	queueBarsAccuracy       string
	queueBarsModeLast       string
	queueBarsVisualizerLast bool

	// effectWindowPresent checks whether the effects window is open (overridable in tests).
	effectWindowPresent func() bool

	// rateChanged wakes pumpSpectrum on FPS changes and is buffered so callers never block.
	rateChanged chan struct{}

	// spectrumLast and spectrumLastSilent suppress duplicate frames during pause or silence.
	spectrumLast       []float64
	spectrumLastSilent bool
	spectrumWS         spectrumWSServer

	// presence drives Discord Rich Presence (inert unless enabled).
	presence presenceState

	// systemMedia publishes OS media controls (MPRIS on Linux) and handles transport actions.
	systemMedia systemMediaState

	// tray manages the desktop system tray icon and dynamic playback menu.
	tray trayState

	// simpleUI serves the loopback bridge and tracks the molow-simple subprocess.
	simpleUI simpleUIState

	// overlay owns the Windows now-playing HUD controller.
	overlay overlayState

	// updater caches the nightly check result; nil disables updates.
	updater *appUpdater

	// appSettingsMu guards persisted UI settings, while playback settings stay sourced from the engine.
	appSettingsMu sync.Mutex
	appSettings   AppSettings

	// stateMu guards debounced session state (lock stateSaveMu before stateMu when holding both).
	stateSaveMu  sync.Mutex
	stateMu      sync.Mutex
	state        SessionState
	stateTimer   *time.Timer
	effectsDirty bool

	// romanizer owns the lyric dictionary and its load/unload lifecycle.
	romanizer *romanizer

	likeBatchMu sync.Mutex
	nextYTMLike time.Time

	// libMu guards the catalogue handle, source registry, active selection, and syncers.
	libMu           sync.Mutex
	libStore        *sqlite.Store
	libs            map[string]library.Source
	activeLibraryID string
	scanning        map[string]bool
	localWatcher    *localFolderWatcher
	localSyncers    map[string]*ytmSyncer

	credMu         sync.Mutex
	credStore      *CredentialStore
	ytmMgrMu       sync.Mutex
	ytmMgr         *ytmManager
	ndMgrMu        sync.Mutex
	ndMgr          *navidromeManager
	sources        *audioRouter
	playbackObs    playbackTracker
	histSyncMu     sync.Mutex
	histLastSync   map[string]time.Time
	ytmOpsOverride func(*ytmAccountOps)

	// lyrics tracks active lyric-fetch deduplication and cached sidecar state.
	lyrics lyricsState

	// autoMix stages Up Next radio suggestions outside the engine queue.
	autoMix autoMixState

	log *slog.Logger
}

// logger returns s.log or slog.Default so tests without a configured logger never panic.
func (s *PlayerService) logger() *slog.Logger {
	if s.log != nil {
		return s.log
	}

	return slog.Default()
}

func newPlayerService() *PlayerService {
	ctx, cancel := context.WithCancel(context.Background())

	ytmIndex := newYTMIndex()
	settings := loadAppSettings(slog.Default(), "loaded")
	art, err := artwork.Open("")
	if err != nil {
		slog.Default().Warn("artwork: cache dir unavailable", "error", err)
	} else {
		slog.Default().Debug("artwork: ready", "dir", art.Dir())
	}
	tracks, err := trackcache.Open("", int64(settings.Stream.TrackCacheMaxMB)<<20)
	if err != nil {
		slog.Default().Warn("trackcache: cache dir unavailable", "error", err)
	} else {
		st := tracks.Stats()
		slog.Default().Info("trackcache: ready", "dir", st.Dir, "files", st.Count, "bytes", st.TotalBytes, "maxBytes", st.MaxBytes)
	}
	downloads, err := downloadtrack.Open("", "")
	if err != nil {
		slog.Default().Warn("downloadtrack: folder unavailable", "error", err)
	} else {
		st := downloads.Stats()
		slog.Default().Info("downloadtrack: ready", "dir", st.Dir, "files", st.Count, "bytes", st.TotalBytes)
	}

	s := &PlayerService{
		closing:         make(chan struct{}),
		spectrumCfg:     spectrum.DefaultConfig(),
		spectrumEnabled: true,
		// Start armed for headless/server tests, and let the frontend report closed on mount.
		albumPlayerOpen:     true,
		effectWindowPresent: effectWindowPresent,
		rateChanged:         make(chan struct{}, 1),
		art:                 art,
		tracks:              tracks,
		downloads:           downloads,
		seekWake:            make(chan struct{}, 1),
		index:               newTagIndex(),
		ytm:                 ytmIndex,
		ytmProv:             newYTMProvider(ytmIndex, art, true, nil),
		searchCache:         make(map[string][]YTMResult),
		appSettings:         settings,
		ctx:                 ctx,
		cancel:              cancel,
		log:                 slog.Default(),
	}
	s.streams = trackcache.NewStreamTracker(s.notifySeekWake)
	s.romanizer = newRomanizer(func(msg string, args ...any) {
		s.logger().Info(msg, args...)
	})
	s.romanizer.wants = s.romanizationWanted
	s.ytmProv.tracks = tracks
	s.ytmProv.downloads = downloads
	s.ytmProv.streams = s.streams
	s.ytmProv.catalogTrack = s.catalogYTMTrack
	s.ytmProv.saveRemoteMeta = s.backfillYTMTrackMeta
	s.ytmProv.saveRemoteMediaKind = s.backfillYTMTrackMediaKind
	s.ytmProv.onConnectionFailed = func() { s.emit(eventConnectionFailed, nil) }
	s.ensureSourceRouter()

	return s
}

func (s *PlayerService) credentials() (*CredentialStore, error) {
	s.credMu.Lock()
	defer s.credMu.Unlock()
	if s.credStore != nil {
		return s.credStore, nil
	}
	cs, err := defaultCredentialStore()
	if err != nil {
		return nil, err
	}
	s.credStore = cs
	return cs, nil
}

func (s *PlayerService) ytmManager() *ytmManager {
	s.ytmMgrMu.Lock()
	defer s.ytmMgrMu.Unlock()
	if s.ytmMgr == nil {
		s.ytmMgr = newYTMManager(s, s.ytmProv)
	} else if s.ytmProv != nil {
		s.ytmMgr.prov = s.ytmProv
	}
	return s.ytmMgr
}

func (s *PlayerService) navidromeManager() *navidromeManager {
	s.ndMgrMu.Lock()
	defer s.ndMgrMu.Unlock()
	if s.ndMgr == nil {
		s.ndMgr = newNavidromeManager(s)
	} else if s.ndMgr.prov != nil {
		s.ndMgr.prov.tracks = s.tracks
		s.ndMgr.prov.downloads = s.downloads
	}
	return s.ndMgr
}

func (s *PlayerService) ensureSourceRouter() *audioRouter {
	if s.sources == nil {
		s.sources = newAudioRouter()
	}
	s.sources.onOpen = s.trackRemoteOpen
	s.sources.Register(newLocalAdapter(s))
	s.sources.Register(s.ytmManager())
	s.sources.Register(s.navidromeManager())
	return s.sources
}

// SetActiveLibrary records the library currently open in the UI so cross-library
// YTM calls (search, artist view, local imports) prefer its signed-in session.
func (s *PlayerService) SetActiveLibrary(id string) {
	s.libMu.Lock()
	s.activeLibraryID = strings.TrimSpace(id)
	s.libMu.Unlock()
}

func (s *PlayerService) activeLibrary() string {
	s.libMu.Lock()
	defer s.libMu.Unlock()
	return s.activeLibraryID
}

// ServiceStartup builds the player engine, loads persisted state, and starts background pumps.
func (s *PlayerService) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	// A staged Simple UI update applies before anything can launch it.
	applyPendingSimpleUpdate()
	s.applyLogSettings()
	s.syncRomanizer()
	loadScripts()

	p, err := molo.New(
		molo.WithProviders(s.ensureSourceRouter(), provider.NewNetworkProvider(nil), provider.LocalAudio{}),
	)
	if err != nil {
		return fmt.Errorf("build player: %w", err)
	}
	s.player = p
	s.tap = p.Tap()
	s.events = p.Events()
	if err := s.rebuildRunner(); err != nil {
		return err
	}
	s.applyAppSettingsLocked()
	s.state = loadSessionState(s.logger())
	s.restoreEffects()
	s.autoMix.setDisabled(s.state.AutoMixDisabled)
	if s.state.Volume > 0 {
		s.player.SetVolume(s.state.Volume)
	}
	pp, err := molo.New(
		molo.WithProviders(
			previewAudioProvider{inner: s.ensureSourceRouter()},
			provider.NewNetworkProvider(nil),
			provider.LocalAudio{},
		),
	)
	if err != nil {
		return fmt.Errorf("build preview player: %w", err)
	}
	s.preview = newPreviewer(s, pp)
	if s.state.Preview != nil {
		s.preview.configure(*s.state.Preview)
	}
	s.preview.setVolume(s.player.Snapshot().Volume)
	s.preview.start()
	// Drain engine events continuously so molo's event channel never backs up.
	s.wg.Add(3)
	if s.tracks != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-s.tracks.Changes():
					s.emit("molo:cache", nil)
				}
			}
		}()
	}
	if s.downloads != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-s.downloads.Changes():
					s.clearDownloadMetaCache()
					s.emit("molo:cache", nil)
				}
			}
		}()
	}
	go s.pumpEvents()
	go s.pumpSpectrum()
	go s.pumpEffectMeters()
	s.initDiscord()
	s.initSystemMedia()
	s.initLibraries()
	s.startDebugPump()
	s.startVideoHTTPProxy()
	s.startSpectrumWS()
	s.initOverlay()
	s.scheduleStartupUpdateCheck()

	return nil
}

// ServiceShutdown flushes pending session state and tears down pumps and engine resources.
func (s *PlayerService) ServiceShutdown() error {
	// Flush only when a debounced save is pending so clean exits do not rewrite state.json.
	s.stateMu.Lock()
	pending := s.stateTimer != nil
	if pending {
		s.stateTimer.Stop()
		s.stateTimer = nil
	}
	s.stateMu.Unlock()
	if pending {
		s.saveStateNow()
	}

	select {
	case <-s.closing:
	default:
		close(s.closing)
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.stopDiscord()
	s.stopSystemMedia()
	if s.sources != nil {
		s.sources.Close()
	} else {
		s.stopYTMSyncers()
		s.stopLocalSyncers()
	}
	s.wg.Wait()
	if s.preview != nil {
		s.preview.close()
	}

	s.libMu.Lock()
	store := s.libStore
	s.libStore = nil
	s.libMu.Unlock()
	if store != nil {
		_ = store.Close()
	}

	s.stopSpectrumWS()
	s.stopVideoHTTPProxy()
	s.stopSimpleUI()
	s.stopOverlay()
	s.discardStagedPackage()

	if s.player != nil {
		return s.player.Close()
	}

	return nil
}

// pumpEvents forwards engine events to frontends and polls track position at positionInterval.
func (s *PlayerService) pumpEvents() {
	defer s.wg.Done()

	ticker := time.NewTicker(positionInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.closing:
			return
		case ev, ok := <-s.events:
			if !ok {
				return
			}
			s.noteEvent(ev)
			snap := s.Snapshot()
			// Start lyric prefetch before emitting so Lyrics() joins an active job instead of racing it.
			s.syncLyrics(snap)
			s.syncVideoKind(snap)
			s.syncMusicVideo(snap)
			s.noteAutoMixEvent(ev, snap)
			snap = s.Snapshot()
			s.syncAutoMix(snap)
			s.syncPlaybackObserver(snap)
			s.emitState(snap)
			s.syncPresence(snap)
			s.syncSystemMedia(snap)
			s.syncTray(snap)
			s.syncSimpleUI(snap)
			s.syncOverlay(snap)
		case <-s.seekWake:
			snap := s.Snapshot()
			s.emitTick(snap)
			s.syncSimpleUI(snap)
			s.syncOverlay(snap)
		case <-ticker.C:
			// Idle ticks still emit so the UI sees an initial Ready state and recovers missed pushes.
			snap := s.Snapshot()
			s.syncLyrics(snap)
			s.syncVideoKind(snap)
			s.syncMusicVideo(snap)
			s.syncAutoMix(snap)
			s.syncPlaybackObserver(snap)
			s.emitTick(snap)
			s.syncPresence(snap)
			s.syncSystemMedia(snap)
			s.syncTray(snap)
			s.syncSimpleUI(snap)
			s.syncOverlay(snap)
		}
	}
}

// noteEvent folds failure state and seek notifications from engine events.
func (s *PlayerService) noteEvent(ev molo.Event) {
	switch e := ev.(type) {
	case molo.Failed:
		s.setError(e.Err.Error())
		s.clearSeekState()
	case molo.TrackChanged:
		s.clearError()
		s.clearSeekState()
		s.streams.RetainOnly(e.Path)
	case molo.StateChanged:
		if e.To == molo.Stopped || e.To == molo.Idle {
			s.clearSeekState()
		}
	case molo.Seeked:
		s.systemMediaSeeked(e.Position)
		s.finishSeekState(e.Position.Milliseconds())
	}
}

// pumpEffectMeters pushes lean meter levels at effectMeterInterval between 4 Hz snapshots.
func (s *PlayerService) pumpEffectMeters() {
	defer s.wg.Done()

	ticker := time.NewTicker(effectMeterInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.closing:
			return
		case <-s.seekWake:
			snap := s.Snapshot()
			s.emitTick(snap)
			s.syncSimpleUI(snap)
			s.syncOverlay(snap)
		case <-ticker.C:
			s.publishEffectMeters()
		}
	}
}

// publishEffectMeters skips emission when no effects window is open or no stage is metered.
func (s *PlayerService) publishEffectMeters() {
	if !s.effectWindowPresent() {
		return
	}
	s.appSettingsMu.Lock()
	disabled := s.appSettings.Playback.DisableEffectsLevelMeter
	s.appSettingsMu.Unlock()
	if disabled {
		return
	}
	fx, err := s.effects()
	if err != nil {
		return
	}
	meters := fx.EffectMeters()
	if len(meters) == 0 {
		return
	}
	out := make([]EffectMetersInfo, 0, len(meters))
	for _, m := range meters {
		out = append(out, EffectMetersInfo{ID: m.ID, Meters: m.Meters})
	}
	s.emit(eventEffectMeters, out)
}

// pumpSpectrum computes and publishes FFT frames on its own clock outside the webview.
func (s *PlayerService) pumpSpectrum() {
	defer s.wg.Done()

	ticker := time.NewTicker(s.spectrumPeriod())
	defer ticker.Stop()

	for {
		select {
		case <-s.closing:
			return
		case <-s.rateChanged:
			// Reschedule in place so FPS changes keep the live audio window.
			ticker.Reset(s.spectrumPeriod())
		case <-s.seekWake:
			snap := s.Snapshot()
			s.emitTick(snap)
			s.syncSimpleUI(snap)
			s.syncOverlay(snap)
		case <-ticker.C:
			s.publishSpectrum()
		}
	}
}

// spectrumPeriod returns the visualizer tick interval under spectrumMu.
func (s *PlayerService) spectrumPeriod() time.Duration {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()

	return time.Second / time.Duration(s.spectrumCfg.Rate)
}

// publishSpectrum computes one FFT frame when a display is active and drops redundant output.
func (s *PlayerService) publishSpectrum() {
	s.spectrumMu.Lock()
	runner := s.runner
	enabled := s.spectrumEnabled
	queueTap := s.albumPlayerQueueOpen && s.queueCoverBarsAccurate
	hidden := s.windowHidden
	open := s.albumPlayerOpen
	s.spectrumMu.Unlock()
	overlayOn := s.overlay.active.Load()
	if runner == nil || (!enabled && !queueTap && !overlayOn) || (hidden && !overlayOn) || (!open && !overlayOn) {
		return
	}

	bands := runner.Frame()
	if s.suppressSpectrum(bands) {
		return
	}
	if overlayOn {
		s.pushOverlayBands(bands)
	}
	if s.broadcastSpectrumWS(bands) {
		return
	}
	s.emit(eventFrame, roundSpectrumFrame(bands))
}

// roundSpectrumFrame quantizes band levels to 3 decimal places so 60 Hz JSON
// and UTF-16 Wails event payloads stay compact with no visible loss.
func roundSpectrumFrame(bands []float64) []float64 {
	out := make([]float64, len(bands))
	for i, v := range bands {
		out[i] = math.Round(v*1000) / 1000
	}

	return out
}

// setMainWindowMinimised tracks OS minimize events because minimized WebView2 keeps compositing frames.
func (s *PlayerService) setMainWindowMinimised(hidden bool) {
	s.spectrumMu.Lock()
	wasHidden := s.windowHidden
	s.windowHidden = hidden
	s.spectrumMu.Unlock()

	if hidden == wasHidden {
		return
	}
	if hidden {
		s.logger().Debug("window: minimized")
	} else {
		s.logger().Debug("window: restored")
	}
	s.emit(eventWindowMinimized, hidden)
}

// WindowMinimized reports whether the main window is currently minimized.
func (s *PlayerService) WindowMinimized() bool {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()

	return s.windowHidden
}

// SetAlbumPlayerOpen reports whether the album player sheet is visible, idling the visualizer pump when closed.
func (s *PlayerService) SetAlbumPlayerOpen(open bool) {
	s.spectrumMu.Lock()
	wasOpen := s.albumPlayerOpen
	s.albumPlayerOpen = open
	// Reset frame suppression on reopen so the newly mounted pane receives a frame.
	if open && !wasOpen {
		s.spectrumLast = s.spectrumLast[:0]
		s.spectrumLastSilent = false
	}
	s.spectrumMu.Unlock()

	if open == wasOpen {
		return
	}
	if open {
		s.logger().Debug("album player: opened")
	} else {
		s.logger().Debug("album player: closed")
	}
}

// LogUIEvent records a frontend UI lifecycle event at debug level so profiler
// runs can correlate page switches, search modals, and WebGL lifecycle with
// memory and CPU samples.
func (s *PlayerService) LogUIEvent(event, detail string) {
	event = strings.TrimSpace(event)
	if event == "" {
		return
	}
	detail = strings.TrimSpace(detail)
	if detail != "" {
		s.logger().Debug("ui: "+event, "detail", detail)
		return
	}
	s.logger().Debug("ui: " + event)
}

func (s *PlayerService) runtimeCacheStats() map[string]int64 {
	stats := make(map[string]int64, 6)
	if s.ytm != nil {
		s.ytm.mu.Lock()
		stats["ytm_index_entries"] = int64(len(s.ytm.entries))
		s.ytm.mu.Unlock()
	}
	if s.ytmProv != nil {
		s.ytmProv.searchThumbMu.Lock()
		if s.ytmProv.searchThumbs != nil {
			var count, totalBytes int64
			for e := s.ytmProv.searchThumbs.order.Front(); e != nil; e = e.Next() {
				count++
				totalBytes += int64(len(e.Value.(*memThumb).data))
			}
			stats["ytm_search_thumbs"] = count
			stats["ytm_search_thumb_bytes"] = totalBytes
		}
		s.ytmProv.searchThumbMu.Unlock()

		s.ytmProv.sheetMu.Lock()
		stats["ytm_lyric_sheets"] = int64(len(s.ytmProv.sheets))
		s.ytmProv.sheetMu.Unlock()
	}
	s.videoCacheMu.Lock()
	vc := s.videoCache
	s.videoCacheMu.Unlock()
	if vc != nil {
		vc.mu.Lock()
		stats["video_cache_entries"] = int64(len(vc.entries))
		stats["video_cache_inflight"] = int64(len(vc.inflight))
		vc.mu.Unlock()
	}
	return stats
}

func queueBarsMode(show bool, accuracy string, visualizer bool) string {
	if !show {
		return "off"
	}
	if visualizer || accuracy == "accurate" {
		return "spectrum"
	}

	return "random"
}

func (s *PlayerService) queueBarsSettings() (show bool, accuracy string) {
	s.appSettingsMu.Lock()
	show = s.appSettings.Playback.QueueCoverBars
	accuracy = s.appSettings.Playback.QueueCoverBarsAccuracy
	s.appSettingsMu.Unlock()
	if accuracy == "" {
		accuracy = "partial"
	}

	return show, accuracy
}

// SetAlbumPlayerQueueOpen reports whether the album player queue pane is visible,
// allowing accurate queue cover bars to read the tap even when the main visualizer is off.
func (s *PlayerService) SetAlbumPlayerQueueOpen(open bool) {
	show, accuracy := s.queueBarsSettings()

	s.spectrumMu.Lock()
	wasOpen := s.albumPlayerQueueOpen
	s.albumPlayerQueueOpen = open
	if open && !wasOpen {
		s.spectrumLast = s.spectrumLast[:0]
		s.spectrumLastSilent = false
	}
	visualizer := s.spectrumEnabled
	albumOpen := s.albumPlayerOpen
	windowHidden := s.windowHidden
	accurateTap := s.queueCoverBarsAccurate
	s.spectrumMu.Unlock()

	if open == wasOpen {
		return
	}
	mode := queueBarsMode(show, accuracy, visualizer)
	tapActive := albumOpen && !windowHidden && (visualizer || (open && accurateTap))
	if open {
		s.logger().Debug("album player queue: opened", "bars", show, "accuracy", accuracy, "mode", mode, "visualizer", visualizer, "tap", tapActive)
	} else {
		s.logger().Debug("album player queue: closed", "bars", show, "accuracy", accuracy, "mode", mode, "visualizer", visualizer, "tap", tapActive)
	}
}

func (s *PlayerService) syncQueueBarsTap() {
	show, accuracy := s.queueBarsSettings()
	wantedTap := show && accuracy == "accurate"

	s.spectrumMu.Lock()
	visualizer := s.spectrumEnabled
	queueOpen := s.albumPlayerQueueOpen
	albumOpen := s.albumPlayerOpen
	windowHidden := s.windowHidden
	mode := queueBarsMode(show, accuracy, visualizer)

	wasAccurate := s.queueCoverBarsAccurate
	s.queueCoverBarsAccurate = wantedTap
	if wantedTap && !wasAccurate {
		s.spectrumLast = s.spectrumLast[:0]
		s.spectrumLastSilent = false
	}

	settingsChanged := !s.queueBarsInit || s.queueBarsShown != show || s.queueBarsAccuracy != accuracy
	liveChanged := s.queueBarsInit && queueOpen && (s.queueBarsModeLast != mode || s.queueBarsVisualizerLast != visualizer)
	s.queueBarsInit = true
	s.queueBarsShown = show
	s.queueBarsAccuracy = accuracy
	s.queueBarsModeLast = mode
	s.queueBarsVisualizerLast = visualizer
	s.spectrumMu.Unlock()

	if settingsChanged || liveChanged {
		tapActive := albumOpen && !windowHidden && (visualizer || (queueOpen && wantedTap))
		s.logger().Debug("album player queue: bars", "enabled", show, "accuracy", accuracy, "mode", mode, "queueOpen", queueOpen, "visualizer", visualizer, "tap", tapActive)
	}
}

// suppressSpectrum drops repeated frames and near-silence below 0.002 to avoid 60 Hz idle traffic.
func (s *PlayerService) suppressSpectrum(bands []float64) bool {
	const silentLevel = 0.002

	peak := 0.0
	for _, v := range bands {
		if a := abs(v); a > peak {
			peak = a
		}
	}
	silent := peak < silentLevel

	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()

	if silent && s.spectrumLastSilent {
		return true
	}
	if !silent && len(bands) == len(s.spectrumLast) && equalFloats(bands, s.spectrumLast) {
		return true
	}
	s.spectrumLast = append(s.spectrumLast[:0], bands...)
	s.spectrumLastSilent = silent

	return false
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}

	return v
}

func equalFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i, v := range a {
		if v != b[i] {
			return false
		}
	}

	return true
}

func (s *PlayerService) visualizerDelayMs() int {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return clampVisualizerDelayMs(s.appSettings.General.VisualizerDelayMs)
}

// rebuildRunner installs a new spectrum runner from spectrumCfg (caller must not hold spectrumMu).
func (s *PlayerService) rebuildRunner() error {
	delay := s.visualizerDelayMs()

	s.spectrumMu.Lock()
	cfg := s.spectrumCfg
	cfg.DelayMs = delay
	s.spectrumCfg = cfg
	s.spectrumMu.Unlock()

	runner, err := spectrum.New(s.tap, cfg)
	if err != nil {
		return fmt.Errorf("build visualizer: %w", err)
	}
	s.logger().Debug("spectrum: using FFT backend", "backend", runner.Backend(), "fft", runner.Config().FFT)
	s.spectrumMu.Lock()
	s.runner = runner
	s.spectrumMu.Unlock()
	s.resetSpectrumSuppression()

	return nil
}

func (s *PlayerService) resetSpectrumSuppression() {
	s.spectrumMu.Lock()
	s.resetSpectrumSuppressionLocked()
	s.spectrumMu.Unlock()
}

func (s *PlayerService) resetSpectrumSuppressionLocked() {
	s.spectrumLast = s.spectrumLast[:0]
	s.spectrumLastSilent = false
}

func (s *PlayerService) updateSessionState(immediate bool, fn func(*SessionState) bool) {
	s.stateMu.Lock()
	changed := fn(&s.state)
	s.stateMu.Unlock()
	if !changed {
		return
	}
	if immediate {
		s.saveStateNow()
		return
	}
	s.scheduleStateSave()
}

// Snapshot returns the full player state assembled from the engine, tag index, and caches.
func (s *PlayerService) Snapshot() Snapshot {
	snap := s.player.Snapshot()
	queue := s.player.Queue()
	s.syncIndex(queue)

	s.mu.Lock()
	lastErr := s.lastError
	s.mu.Unlock()

	var preview PreviewState
	if s.preview != nil {
		preview = s.preview.state()
	}

	rows := s.queueRows(queue, snap.QueueIndex)
	title, artist, album, coverID := s.snapshotMeta(snap, rows)
	upNext, autoMixDisabled, autoMixLoading := s.autoMix.snapshot()
	retrying := s.ytmProv != nil && s.ytmProv.retrying.Load()
	seekLoading, seekTargetMs, streamDownloadedBytes, streamTotalBytes := s.seekProgressForSnapshot(snap)
	buffering, bufDL, bufTotal := s.bufferingForSnapshot(snap, seekLoading)
	if buffering && !seekLoading {
		streamDownloadedBytes = bufDL
		streamTotalBytes = bufTotal
	} else if !seekLoading && (snap.State == molo.Playing || snap.State == molo.Paused) {
		if dl, tot, _, _, tracked := s.streams.Progress(snap.Path); tracked && tot > 0 {
			streamDownloadedBytes = dl
			streamTotalBytes = tot
		}
	}

	return Snapshot{
		State:                 stateName(snap.State),
		Path:                  snap.Path,
		Title:                 title,
		Artist:                artist,
		Album:                 album,
		ArtistID:              s.currentArtistID(snap.Path),
		Artists:               s.currentArtists(snap.Path),
		CoverID:               coverID,
		CoverMime:             snap.Meta.Tags.CoverMIME,
		Codec:                 snap.Meta.Codec,
		Container:             snap.Meta.Container,
		Position:              snap.Position.Milliseconds(),
		Duration:              snap.Duration.Milliseconds(),
		Volume:                snap.Volume,
		Queue:                 rows,
		QueueIdx:              snap.QueueIndex,
		Shuffled:              s.player.Shuffled(),
		Repeat:                repeatName(snap.Repeat),
		Decoder:               snap.Decoder,
		DecoderPref:           s.player.Settings().Decoder,
		Backend:               snap.Backend,
		SampleRate:            snap.Format.Rate,
		Channels:              snap.Format.Ch,
		BitrateKbps:           bitrateKbps(snap.Meta.Stream.Bitrate),
		Error:                 lastErr,
		Preview:               preview,
		UpNext:                upNext,
		AutoMixDisabled:       autoMixDisabled,
		AutoMixLoading:        autoMixLoading,
		Retrying:              retrying,
		Buffering:             buffering,
		HasVideo:              s.trackHasVideo(snap.Path),
		MusicVideoID:          s.cachedMusicVideoID(snap.Path),
		SeekLoading:           seekLoading,
		SeekTargetMs:          seekTargetMs,
		StreamDownloadedBytes: streamDownloadedBytes,
		StreamTotalBytes:      streamTotalBytes,
	}
}

func (s *PlayerService) trackHasVideo(path string) bool {
	if s.ytmProv == nil || !isYTMRef(path) {
		return false
	}
	return s.ytmProv.cachedMediaKind(path) == ytmMediaVideo
}

func (s *PlayerService) syncVideoKind(snap Snapshot) {
	if s.ytmProv == nil || !isYTMRef(snap.Path) {
		return
	}
	if s.ytmProv.cachedMediaKind(snap.Path) != ytmMediaUnknown {
		return
	}
	if !s.ytmProv.hasMediaKindResolver() {
		return
	}
	key := canonicalYTMIndexKey(snap.Path)
	s.videoKindMu.Lock()
	if s.videoKindInflight == nil {
		s.videoKindInflight = make(map[string]struct{})
	}
	if s.videoKindChecked == nil {
		s.videoKindChecked = make(map[string]struct{})
	}
	if _, ok := s.videoKindInflight[key]; ok {
		s.videoKindMu.Unlock()
		return
	}
	if _, ok := s.videoKindChecked[key]; ok {
		s.videoKindMu.Unlock()
		return
	}
	s.videoKindInflight[key] = struct{}{}
	s.videoKindMu.Unlock()

	ref := snap.Path
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := s.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		kind := s.ytmProv.resolveTrackMediaKind(ctx, ref)

		s.videoKindMu.Lock()
		delete(s.videoKindInflight, key)
		if kind != ytmMediaUnknown || ctx.Err() == nil {
			if len(s.videoKindChecked) > 1024 {
				s.videoKindChecked = make(map[string]struct{})
			}
			s.videoKindChecked[key] = struct{}{}
		}
		s.videoKindMu.Unlock()

		if kind == ytmMediaVideo && s.player != nil && s.player.Snapshot().Path == ref {
			s.emitState(s.Snapshot())
		}
	}()
}

// snapshotMeta backfills track metadata from queue rows or caches until engine tags resolve.
func (s *PlayerService) snapshotMeta(snap molo.Snapshot, rows []QueueRow) (title, artist, album, coverID string) {
	title = snap.Meta.Tags.Title
	artist = snap.Meta.Tags.Artist
	album = snap.Meta.Tags.Album
	coverID = s.snapshotCoverID(snap)
	if snap.Path == "" {
		return title, trimArtistTopic(artist), album, coverID
	}
	if snap.QueueIndex >= 0 && snap.QueueIndex < len(rows) && rows[snap.QueueIndex].Path == snap.Path {
		row := rows[snap.QueueIndex]
		title = firstNonEmpty(title, row.Title)
		artist = firstNonEmpty(artist, row.Artist)
		album = firstNonEmpty(album, row.Album)
		coverID = firstNonEmpty(coverID, row.CoverID)
	}
	if isYTMRef(snap.Path) {
		if t, ok := s.ytm.lookup(snap.Path); ok {
			title = firstNonEmpty(title, t.Title)
			artist = firstNonEmpty(artist, t.Artist)
			album = firstNonEmpty(album, t.Album)
		}
	} else if isNavidromeRef(snap.Path) {
		if tr, ok := s.catalogNavidromeTrack(snap.Path); ok {
			title = firstNonEmpty(title, tr.Title)
			artist = firstNonEmpty(artist, tr.Artist)
			album = firstNonEmpty(album, tr.Album)
			coverID = firstNonEmpty(coverID, tr.CoverID)
		}
	} else {
		tags := s.index.lookup(snap.Path)
		if tags.Title == "" && tags.CoverID == "" {
			if cat, ok := s.catalogLocalTrack(snap.Path); ok {
				tags = cat
			}
		}
		title = firstNonEmpty(title, tags.Title)
		artist = firstNonEmpty(artist, tags.Artist)
		album = firstNonEmpty(album, tags.Album)
		coverID = firstNonEmpty(coverID, tags.CoverID)
	}

	artist = trimArtistTopic(artist)

	return title, artist, album, coverID
}

// currentArtistID returns the YouTube Music artist browse ID for the track, or "".
func (s *PlayerService) currentArtistID(path string) string {
	if !isYTMRef(path) {
		return ""
	}
	t, ok := s.ytm.lookup(path)
	if !ok {
		return ""
	}

	return t.ArtistID
}

// currentArtists returns structured artist credits for the active track when available.
func (s *PlayerService) currentArtists(path string) []library.ArtistRef {
	if !isYTMRef(path) {
		return nil
	}
	t, ok := s.ytm.lookup(path)
	if !ok || len(t.Artists) == 0 {
		return nil
	}

	return t.Artists
}

// snapshotCoverID resolves the canonical artwork ID, preferring cached remote IDs to avoid re-hashing.
func (s *PlayerService) snapshotCoverID(snap molo.Snapshot) string {
	if isYTMRef(snap.Path) {
		if t, ok := s.ytm.lookup(snap.Path); ok && t.CoverID != "" && (s.art == nil || s.art.Has(t.CoverID)) {
			return t.CoverID
		}
		if cat, ok := s.catalogYTMTrack(snap.Path); ok && cat.CoverID != "" && (s.art == nil || s.art.Has(cat.CoverID)) {
			s.ytm.put(cat)

			return cat.CoverID
		}
	} else if isNavidromeRef(snap.Path) {
		if tr, ok := s.catalogNavidromeTrack(snap.Path); ok && tr.CoverID != "" && (s.art == nil || s.art.Has(tr.CoverID)) {
			return tr.CoverID
		}
	}
	if cid := artwork.ID(snap.Meta.Tags.Cover); cid != "" {
		return cid
	}
	if snap.Path != "" && !isYTMRef(snap.Path) && !isNavidromeRef(snap.Path) {
		if tags := s.index.lookup(snap.Path); tags.CoverID != "" {
			return tags.CoverID
		}
		if cat, ok := s.catalogLocalTrack(snap.Path); ok && cat.CoverID != "" {
			return cat.CoverID
		}
	}

	return ""
}

// syncIndex reconciles tag and YTM indexes when the queue order changes.
func (s *PlayerService) syncIndex(queue []string) {
	s.mu.Lock()
	same := equalPaths(s.indexedQueue, queue)
	if !same {
		s.indexedQueue = append([]string(nil), queue...)
	}
	s.mu.Unlock()
	if same {
		return
	}

	s.indexQueue(queue)
	s.syncYTM(queue)
}

// syncYTM prunes unreferenced YouTube Music metadata outside the queue and Up Next list.
func (s *PlayerService) syncYTM(queue []string) {
	current := make(map[string]struct{}, len(queue))
	for _, ref := range queue {
		if isYTMRef(ref) {
			current[ref] = struct{}{}
		}
	}
	for _, ref := range s.autoMix.protectedRefs() {
		if isYTMRef(ref) {
			current[ref] = struct{}{}
		}
	}
	s.ytm.prune(current)
}

func equalPaths(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

// Cover returns the active track's artwork data URL for id, caching embedded tags on miss.
func (s *PlayerService) Cover(id string) string {
	if id == "" || s.art == nil {
		return ""
	}
	if url, ok := s.art.DataURL(id); ok {
		return url
	}
	if s.player == nil {
		return ""
	}

	data := s.player.Snapshot().Meta.Tags.Cover
	if artwork.ID(data) != id {
		// Track changed before tags were read; return empty instead of mismatched art.
		return ""
	}
	if _, err := s.art.Put(data); err != nil {
		s.log.Warn("cover: skipping undecodable artwork", "error", err)

		return ""
	}
	url, _ := s.art.DataURL(id)

	return url
}

// searchCacheMax bounds cached palette search queries before resetting the cache.
const searchCacheMax = 32

// QueueCover returns an inline artwork data URL for a queued path, cached by content ID.
func (s *PlayerService) QueueCover(path string) string {
	// Remote references use catalogue metadata rather than local audio tags.
	if isYTMRef(path) {
		return s.ytmCover(path)
	}
	if isNavidromeRef(path) {
		if tr, ok := s.catalogNavidromeTrack(path); ok && tr.CoverID != "" && s.art != nil {
			if url, ok := s.art.DataURL(tr.CoverID); ok {
				return url
			}
		}
		return ""
	}

	tags := s.index.lookup(path)
	if tags.CoverID == "" || s.art == nil {
		return ""
	}
	if url, ok := s.art.DataURL(tags.CoverID); ok {
		return url
	}

	m, err := meta.Resolve(s.ctx, path)
	if err != nil || m == nil {
		return ""
	}
	data := m.Tags.Cover
	if artwork.ID(data) != tags.CoverID {
		// File tags changed since indexing; skip mismatched art.
		return ""
	}
	if _, err := s.art.Put(data); err != nil {
		s.log.Warn("cover: skipping undecodable artwork", "path", path, "error", err)

		return ""
	}
	url, _ := s.art.DataURL(tags.CoverID)

	return url
}

// ytmCover returns a remote track's artwork data URL, fetching and caching on miss.
func (s *PlayerService) ytmCover(ref string) string {
	if s.art == nil {
		return ""
	}
	t, ok := s.ytm.lookup(ref)
	if !ok {
		if cat, found := s.catalogYTMTrack(ref); found {
			s.ytm.put(cat)
			t, ok = cat, true
		}
	}
	if !ok {
		return ""
	}
	if id := t.coverID(); id != "" {
		if url, ok := s.art.DataURL(id); ok {
			return url
		}
	}

	// Search rows can render before their thumbnail bytes are fetched.
	data := s.ytmProv.fetchThumb(ref)
	if len(data) == 0 {
		return ""
	}
	id, err := s.art.Put(data)
	if err != nil {
		s.log.Warn("cover: skipping undecodable artwork", "ref", ref, "error", err)

		return ""
	}
	url, _ := s.art.DataURL(id)

	return url
}

// ArtistAvatar returns a YouTube Music artist's avatar data URL, or "" if unavailable.
func (s *PlayerService) ArtistAvatar(artistID string) string {
	artistID = strings.TrimSpace(artistID)
	if artistID == "" {
		return ""
	}

	return s.ytmProv.artistAvatarDataURL(s.ctx, artistID)
}

// YTMArtistAvatarCover resolves one YTM artist's profile picture into the
// artwork store and returns its cover id, or "" when the artist has no
// avatar. It is the Artists tab's lazy path: the bytes are stored once and
// then served like every other cover, so a later visit needs no network.
func (s *PlayerService) YTMArtistAvatarCover(artistID string) string {
	artistID = strings.TrimSpace(artistID)
	if artistID == "" || s.ytmProv == nil {
		return ""
	}
	if id := s.ytmProv.cachedAvatarCoverID(artistID); id != "" {
		return id
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	data, _, ok := s.ytmProv.artistAvatarBytes(ctx, artistID)
	if !ok || len(data) == 0 {
		return ""
	}
	if s.ytmProv.art == nil {
		return ""
	}
	id, err := s.ytmProv.art.Put(data)
	if err != nil {
		return ""
	}
	s.ytmProv.avatarMu.Lock()
	if s.ytmProv.avatarIDs == nil {
		s.ytmProv.avatarIDs = make(map[string]string)
	}
	s.ytmProv.avatarIDs[artistID] = id
	s.ytmProv.avatarMu.Unlock()

	return id
}

// SearchYTMSongs queries YouTube Music and caches metadata for result and cover lookups.
func (s *PlayerService) SearchYTMSongs(query string) ([]YTMResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	s.searchMu.Lock()
	if hit, ok := s.searchCache[query]; ok {
		s.searchMu.Unlock()

		return hit, nil
	}
	s.searchMu.Unlock()

	s.appSettingsMu.Lock()
	anon := s.appSettings.Stream.SearchYTMAnonymously
	s.appSettingsMu.Unlock()
	searchCalls := s.ytmProv.searchCalls(anon)

	res, err := searchCalls.search(s.ctx, query, "", false)
	if err != nil {
		return nil, err
	}
	results := ytmResults(res)

	// Cache all result kinds so album, artist, and playlist covers also resolve before playback.
	for _, r := range results {
		s.ytm.put(ytmTrack{
			ID:           r.VideoID,
			Title:        r.Title,
			Artist:       r.Artist,
			Artists:      r.Artists,
			Album:        r.Album,
			DurationMs:   r.DurationMs,
			ThumbnailURL: r.Thumbnail,
			ArtistID:     r.ArtistID,
			MediaKind:    r.mediaKind,
		})
	}

	s.searchMu.Lock()
	if len(s.searchCache) >= searchCacheMax {
		s.searchCache = make(map[string][]YTMResult)
	}
	s.searchCache[query] = results
	s.searchMu.Unlock()

	return results, nil
}

// InsertNextYTM splices a YouTube Music track after the current track, or starts playback if idle.
func (s *PlayerService) InsertNextYTM(videoID string) error {
	ref, err := s.ytmScopedRef(videoID)
	if err != nil {
		return err
	}

	return s.command(func() error {
		snap := s.player.Snapshot()
		if snap.QueueIndex >= 0 && (snap.State == molo.Playing || snap.State == molo.Paused) {
			return s.player.InsertQueue(snap.QueueIndex+1, []string{ref})
		}

		return s.player.InsertQueueAndPlay(0, []string{ref})
	})
}

// QueueAndPlayYTM inserts a YouTube Music track after the current one and plays it immediately.
func (s *PlayerService) QueueAndPlayYTM(videoID string) error {
	ref, err := s.ytmScopedRef(videoID)
	if err != nil {
		return err
	}

	return s.queueAndPlayRefs([]string{ref})
}

// ytmScopeLibrary names the library a palette or playlist action should scope
// its refs to. The open library wins when it is a YouTube Music library.
// Otherwise a single YouTube Music library is used, so a ref stays
// attributable; with several candidates there is no safe guess and the ref
// stays unscoped.
func (s *PlayerService) ytmScopeLibrary() string {
	if active := s.activeLibrary(); active != "" {
		if src, ok := s.librarySource(active); ok {
			if _, isYTM := src.(*ytmSource); isYTM {
				return active
			}
		}
	}
	store, ok := s.libraryStore()
	if !ok {
		return ""
	}
	rows, err := store.Libraries()
	if err != nil {
		return ""
	}
	found := ""
	for _, row := range rows {
		if row.Kind != library.KindYTM {
			continue
		}
		if found != "" {
			return ""
		}
		found = row.ID
	}

	return found
}

// ytmScopedRef builds the playable reference used by queueing entry points.
// Search results carry no library, so it is resolved here, once, at the point
// the track enters the queue.
func (s *PlayerService) ytmScopedRef(videoID string) (string, error) {
	ref := ytmRef(videoID)
	id := ytmID(ref)
	if id == "" {
		return "", fmt.Errorf("ytm: no track id")
	}

	return library.ScopedRemoteRef(library.KindYTM, s.ytmScopeLibrary(), id), nil
}

// AppendYTM adds a YouTube Music track to the end of the queue without changing playback.
func (s *PlayerService) AppendYTM(videoID string) error {
	ref, err := s.ytmScopedRef(videoID)
	if err != nil {
		return err
	}

	return s.command(func() error {
		return s.player.InsertQueue(len(s.player.Queue()), []string{ref})
	})
}

// PlayYTMNow replaces the queue with one YouTube Music track and plays it immediately.
func (s *PlayerService) PlayYTMNow(videoID string) error {
	ref, err := s.ytmScopedRef(videoID)
	if err != nil {
		return err
	}
	s.autoMix.resetMix()

	return s.command(func() error { return s.player.PlayQueue([]string{ref}) })
}

// AddYTMPlaylist resolves a YouTube Music playlist, mix, or album URL/ID and plays or appends its tracks.
func (s *PlayerService) AddYTMPlaylist(input string) error {
	id := ytmPlaylistID(input)
	if id == "" {
		return fmt.Errorf("ytm: no playlist id in %q", input)
	}

	results, _, err := s.ytmProv.playlist(s.ctx, id)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return fmt.Errorf("ytm: playlist has no playable tracks")
	}

	scope := s.ytmScopeLibrary()
	refs := make([]string, 0, len(results))
	for _, r := range results {
		// Preload track metadata so queue rows show titles and art before playback.
		s.ytm.put(ytmTrack{
			ID:           r.VideoID,
			Title:        r.Title,
			Artist:       r.Artist,
			Artists:      r.Artists,
			Album:        r.Album,
			DurationMs:   r.DurationMs,
			ThumbnailURL: r.Thumbnail,
			ArtistID:     r.ArtistID,
			MediaKind:    r.mediaKind,
		})
		refs = append(refs, library.ScopedRemoteRef(library.KindYTM, scope, r.VideoID))
	}

	return s.command(func() error {
		existing := s.player.Queue()
		if len(existing) == 0 {
			s.autoMix.resetMix()
			return s.player.PlayQueue(refs)
		}

		return s.player.InsertQueue(len(existing), refs)
	})
}

// Options returns the static codec, backend, and effect lists.
func (s *PlayerService) Options() Options {
	return Options{
		Codecs:   codecOptions(),
		Backends: backendOptions(),
		Effects:  s.player.EffectKinds(),
	}
}

// SpectrumSchema describes the configurable visualizer controls.
func (s *PlayerService) SpectrumSchema() []spectrum.Param { return spectrum.Schema() }

// SpectrumConfig returns the active visualizer configuration.
func (s *PlayerService) SpectrumConfig() SpectrumConfig {
	s.spectrumMu.Lock()
	cfg := s.spectrumCfg
	enabled := s.spectrumEnabled
	s.spectrumMu.Unlock()

	return SpectrumConfig{Bars: cfg.Bars, MinHz: int(cfg.MinHz), MaxHz: int(cfg.MaxHz), FFT: cfg.FFT, Scale: cfg.Scale, Rate: cfg.Rate, Enabled: enabled}
}

// ConfigureSpectrum applies visualizer settings and rebuilds the runner only when the shape changes.
func (s *PlayerService) ConfigureSpectrum(cfg SpectrumConfig) error {
	next := spectrum.DefaultConfig()
	if cfg.Bars > 0 {
		next.Bars = cfg.Bars
	}
	if cfg.MinHz > 0 {
		next.MinHz = float64(cfg.MinHz)
	}
	if cfg.MaxHz > 0 {
		next.MaxHz = float64(cfg.MaxHz)
	}
	if cfg.FFT > 0 {
		next.FFT = cfg.FFT
	}
	// Ignore off-list FPS values so unknown rates fall back to the default stop.
	if slices.Contains(spectrum.ChoiceRates, cfg.Rate) {
		next.Rate = cfg.Rate
	}
	switch cfg.Scale {
	case spectrum.ScaleFixed:
		next.Scale = spectrum.ScaleFixed
	default:
		next.Scale = spectrum.ScaleDynamic
	}
	if next.MinHz >= next.MaxHz {
		return fmt.Errorf("visualizer: low cut must be below high cut")
	}
	// Inject persisted delay compensation here so shape payloads cannot zero it out.
	next.DelayMs = s.visualizerDelayMs()

	s.spectrumMu.Lock()
	wasEnabled := s.spectrumEnabled
	// Exclude Rate from shape equality because FPS changes only reset the ticker.
	shape := next
	shape.Rate = 0
	current := s.spectrumCfg
	current.Rate = 0
	shapeChanged := current != shape
	rateChanged := s.spectrumCfg.Rate != next.Rate
	haveRunner := s.runner != nil
	s.spectrumCfg = next
	s.spectrumEnabled = cfg.Enabled
	if cfg.Enabled && !wasEnabled {
		s.resetSpectrumSuppressionLocked()
	}
	s.spectrumMu.Unlock()

	if rateChanged {
		select {
		case s.rateChanged <- struct{}{}:
		default:
		}
	}
	if shapeChanged || !haveRunner {
		if err := s.rebuildRunner(); err != nil {
			return err
		}
	}
	if cfg.Enabled != wasEnabled {
		if cfg.Enabled {
			s.logger().Debug("visualizer: enabled", "bars", next.Bars, "fft", next.FFT, "rate", next.Rate)
		} else {
			s.logger().Debug("visualizer: disabled")
		}
	} else if haveRunner && (shapeChanged || rateChanged) {
		s.logger().Debug("visualizer: configured", "bars", next.Bars, "fft", next.FFT, "rate", next.Rate, "scale", next.Scale, "delayMs", next.DelayMs, "enabled", cfg.Enabled)
	}
	s.syncQueueBarsTap()
	s.emitState(s.Snapshot())

	return nil
}

// PlayIndex starts queue row index.
func (s *PlayerService) PlayIndex(index int) error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.PlayIndex(index) })
}

// PreviewStart auditions a local or YouTube Music track on the preview player
// while pausing the main track.
func (s *PlayerService) PreviewStart(path string) error {
	if s.preview == nil {
		return fmt.Errorf("preview is not available")
	}
	if path == "" {
		return fmt.Errorf("preview needs a path")
	}
	if kind, _, _, remote := library.ParseRemoteRef(path); remote && kind != library.KindYTM {
		return fmt.Errorf("preview is for local and YouTube Music tracks")
	}
	s.preview.play(path)

	return nil
}

// PreviewStop ends any active preview and resumes the main track if paused by preview.
func (s *PlayerService) PreviewStop() error {
	if s.preview == nil {
		return nil
	}
	s.preview.halt()

	return nil
}

// PreviewConfig reads the preview window settings in force.
func (s *PlayerService) PreviewConfig() PreviewConfig {
	if s.preview == nil {
		return defaultPreviewConfig()
	}

	return s.preview.config()
}

// SetPreviewConfig normalizes, applies, and persists the preview window settings.
func (s *PlayerService) SetPreviewConfig(cfg PreviewConfig) error {
	if s.preview == nil {
		return fmt.Errorf("preview is not available")
	}
	cfg = normalizePreviewConfig(cfg)
	s.preview.configure(cfg)
	s.updateSessionState(false, func(st *SessionState) bool {
		if st.Preview != nil && *st.Preview == cfg {
			return false
		}
		next := cfg
		st.Preview = &next

		return true
	})

	return nil
}

// LoadPaths expands files and sorted folders into playable tracks, playing when idle or appending to an existing queue.
func (s *PlayerService) LoadPaths(paths []string) error {
	return s.command(func() error {
		queue, err := s.expand(paths)
		if err != nil {
			return err
		}
		if len(queue) == 0 {
			return fmt.Errorf("no playable files in the selection")
		}

		existing := s.player.Queue()
		if len(existing) == 0 {
			s.autoMix.resetMix()
			return s.player.PlayQueue(queue)
		}

		// Append when a queue already exists so adding tracks does not interrupt playback.
		return s.player.InsertQueue(len(existing), queue)
	})
}

// OpenFiles shows the native multi-file picker and loads selected audio files.
func (s *PlayerService) OpenFiles() error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("no application")
	}

	files, err := app.Dialog.OpenFile().
		SetTitle("Add audio files").
		AddFilter("Audio", "*.flac;*.opus;*.ogg;*.mp3;*.m4a;*.aac;*.wav").
		PromptForMultipleSelection()
	if err != nil {
		return s.command(func() error { return err })
	}
	if len(files) == 0 {
		return nil
	}

	return s.LoadPaths(files)
}

// OpenFolder shows the native folder picker and loads playable tracks inside.
func (s *PlayerService) OpenFolder() error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("no application")
	}

	dir, err := app.Dialog.OpenFile().
		SetTitle("Add a folder").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		PromptForSingleSelection()
	if err != nil {
		return s.command(func() error { return err })
	}
	if dir == "" {
		return nil
	}

	return s.LoadPaths([]string{dir})
}

// SetVolume sets the master gain in [0, 1] and mirrors it to the preview player.
func (s *PlayerService) SetVolume(v float64) error {
	clamped := clamp01(v)
	if err := s.command(func() error {
		s.player.SetVolume(clamped)
		if s.preview != nil {
			s.preview.setVolume(clamped)
		}

		return nil
	}); err != nil {
		return err
	}
	s.recordVolume(clamped)

	return nil
}

// recordVolume stores only audible levels (> 0) so muted exits restore sound on restart.
func (s *PlayerService) recordVolume(v float64) {
	if v <= 0 {
		return
	}
	s.updateSessionState(false, func(st *SessionState) bool {
		if st.Volume == v {
			return false
		}
		st.Volume = v
		return true
	})
}

// SessionState returns normalized persisted UI state (volume, pins, sidebar width).
func (s *PlayerService) SessionState() SessionState {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	state := normalizeSessionState(s.state)
	state.Effects = nil // The editor reads the live chain through EffectChain.
	return state
}

// SetPins replaces the pinned catalogue rows and writes the state document immediately.
func (s *PlayerService) SetPins(pins []Pin) error {
	clean := normalizePins(pins)
	s.stateMu.Lock()
	s.state.Pins = clean
	s.stateMu.Unlock()
	s.saveStateNow()

	return nil
}

// SetSearchHistory replaces the recent search queries for one library and
// persists state.json immediately.
func (s *PlayerService) SetSearchHistory(libraryID string, entries []string) error {
	id := strings.TrimSpace(libraryID)
	if id == "" {
		return nil
	}
	clean := normalizeSearchHistory(entries)
	s.stateMu.Lock()
	if len(clean) == 0 {
		delete(s.state.SearchHistory, id)
		if len(s.state.SearchHistory) == 0 {
			s.state.SearchHistory = nil
		}
	} else {
		if s.state.SearchHistory == nil {
			s.state.SearchHistory = make(map[string][]string)
		}
		s.state.SearchHistory[id] = clean
	}
	s.stateMu.Unlock()
	s.saveStateNow()

	return nil
}

func (s *PlayerService) pruneSearchHistory(libraryID string) {
	if libraryID == "" {
		return
	}
	s.stateMu.Lock()
	_, exists := s.state.SearchHistory[libraryID]
	if exists {
		delete(s.state.SearchHistory, libraryID)
		if len(s.state.SearchHistory) == 0 {
			s.state.SearchHistory = nil
		}
	}
	s.stateMu.Unlock()
	if exists {
		s.saveStateNow()
	}
}

func (s *PlayerService) prunePins(drop func(Pin) bool) {
	s.stateMu.Lock()
	kept := make([]Pin, 0, len(s.state.Pins))
	changed := false
	for _, p := range s.state.Pins {
		if drop(p) {
			changed = true
			continue
		}
		kept = append(kept, p)
	}
	if changed {
		s.state.Pins = kept
	}
	s.stateMu.Unlock()
	if changed {
		s.saveStateNow()
	}
}

// SetDefaultLibraryId remembers the library that should open first.
func (s *PlayerService) SetDefaultLibraryId(id string) error {
	s.updateSessionState(true, func(st *SessionState) bool {
		if st.DefaultLibrary == id {
			return false
		}
		st.DefaultLibrary = id
		return true
	})
	return nil
}

// SetTranslateLyrics persists whether translated lyrics are toggled on in the album player.
func (s *PlayerService) SetTranslateLyrics(on bool) error {
	s.updateSessionState(true, func(st *SessionState) bool {
		if st.TranslateLyrics == on {
			return false
		}
		st.TranslateLyrics = on
		return true
	})
	return nil
}

// SetSidebarWidth persists the navigation rail's width.
func (s *PlayerService) SetSidebarWidth(px int) error {
	s.updateSessionState(false, func(st *SessionState) bool {
		n := clampSidebarWidth(px)
		if st.SidebarWidth == n {
			return false
		}
		st.SidebarWidth = n
		return true
	})
	return nil
}

// stateSaveDelay debounces rapid session state edits such as slider drags.
const stateSaveDelay = 500 * time.Millisecond

// scheduleStateSave restarts the debounce timer.
func (s *PlayerService) scheduleStateSave() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	if s.stateTimer == nil {
		s.stateTimer = time.AfterFunc(stateSaveDelay, s.saveStateNow)

		return
	}
	s.stateTimer.Reset(stateSaveDelay)
}

// saveStateNow writes the state document.
// Serialized under stateSaveMu so concurrent saves cannot race.
func (s *PlayerService) saveStateNow() {
	s.stateSaveMu.Lock()
	defer s.stateSaveMu.Unlock()

	s.stateMu.Lock()
	if s.stateTimer != nil {
		s.stateTimer.Stop()
		s.stateTimer = nil
	}
	if s.effectsDirty {
		s.snapshotEffectsLocked()
	}
	snapshot := s.state
	if len(s.state.Pins) > 0 {
		snapshot.Pins = append([]Pin(nil), s.state.Pins...)
	}
	if len(s.state.AppliedPresets) > 0 {
		snapshot.AppliedPresets = make(map[string]AppliedPreset, len(s.state.AppliedPresets))
		for id, ap := range s.state.AppliedPresets {
			snapshot.AppliedPresets[id] = ap
		}
	}
	s.stateMu.Unlock()

	if err := saveSessionState(snapshot); err != nil {
		s.logger().Warn("state: could not write", "error", err)
	}
}

// TogglePause flips between play and pause, or starts the active queue row when stopped.
func (s *PlayerService) TogglePause() error {
	return s.command(func() error {
		snap := s.player.Snapshot()
		switch snap.State {
		case molo.Playing:
			return s.player.Pause()
		case molo.Paused:
			return s.player.Resume()
		default:
			if snap.QueueIndex >= 0 {
				return s.player.PlayIndex(snap.QueueIndex)
			}

			return nil
		}
	})
}

// SetPaused applies an explicit pause or resume target.
func (s *PlayerService) SetPaused(paused bool) error {
	if paused {
		return s.command(func() error { return s.player.Pause() })
	}
	snap := s.player.Snapshot()
	if snap.State == molo.Paused || snap.State == molo.Playing {
		return s.command(func() error { return s.player.Resume() })
	}
	if snap.QueueIndex >= 0 {
		return s.command(func() error { return s.player.PlayIndex(snap.QueueIndex) })
	}
	return nil
}

func (s *PlayerService) Next() error { return s.nextWithAutoMix() }

func (s *PlayerService) Prev() error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.Prev() })
}

// MoveQueue moves a queue entry, keeping the playing track by identity.
func (s *PlayerService) MoveQueue(from, to int) error {
	return s.command(func() error { return s.player.MoveQueue(from, to) })
}

// MoveQueueIndices gathers the entries at indices into a contiguous block at to.
func (s *PlayerService) MoveQueueIndices(indices []int, to int) error {
	return s.command(func() error { return s.player.MoveQueueIndices(indices, to) })
}

// RemoveQueue drops one entry from the engine queue.
func (s *PlayerService) RemoveQueue(index int) error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.RemoveQueue(index) })
}

// RemoveQueueIndices drops all specified entries from the engine queue at once.
func (s *PlayerService) RemoveQueueIndices(indices []int) error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.RemoveQueueIndices(indices) })
}

// ClearQueue clears both the engine queue and staged Up Next recommendations.
func (s *PlayerService) ClearQueue() error {
	s.autoMix.resetMix()
	return s.command(func() error { return s.player.ClearQueue() })
}

// SetShuffle toggles baked queue shuffle while preserving the unshuffled order.
func (s *PlayerService) SetShuffle(on bool) error {
	return s.command(func() error { return s.player.SetShuffle(on) })
}

// SetRepeat validates and applies "off", "all", or "one" as the repeat mode.
func (s *PlayerService) SetRepeat(mode string) error {
	m, err := repeatFromName(mode)
	if err != nil {
		return s.command(func() error { return err })
	}
	if err := s.command(func() error { return s.player.SetRepeat(m) }); err != nil {
		return err
	}
	s.persistRepeatMode(mode)

	return nil
}

// repeatFromName maps a repeat mode string ("off", "all", "one") to molo.RepeatMode.
func repeatFromName(mode string) (molo.RepeatMode, error) {
	switch mode {
	case "off":
		return molo.RepeatOff, nil
	case "all":
		return molo.RepeatAll, nil
	case "one":
		return molo.RepeatOne, nil
	default:
		return molo.RepeatOff, fmt.Errorf("repeat: unknown mode %q", mode)
	}
}

// repeatName maps the engine enum back to the string the snapshot publishes.
func repeatName(m molo.RepeatMode) string {
	switch m {
	case molo.RepeatAll:
		return "all"
	case molo.RepeatOne:
		return "one"
	default:
		return "off"
	}
}

// Stop ends playback but keeps the queue, so a later play reuses it.
func (s *PlayerService) Stop() error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.Stop() })
}

// SeekTo seeks the current track to ms milliseconds (named SeekTo to avoid matching io.Seeker).
func (s *PlayerService) SeekTo(ms int64) error {
	if ms < 0 {
		ms = 0
	}

	cur := s.player.Snapshot()
	if cur.State == molo.Playing || cur.State == molo.Paused {
		s.startSeekState(cur.Path, cur.Position.Milliseconds(), ms)
	}

	err := s.command(func() error { return s.player.Seek(time.Duration(ms) * time.Millisecond) })
	if err != nil {
		s.clearSeekState()
		return err
	}
	if snap := s.Snapshot(); snap.SeekLoading {
		s.emitTick(snap)
	}
	return nil
}

// SetCodec validates and swaps the preferred decoder (empty selects Auto).
func (s *PlayerService) SetCodec(name string) error {
	return s.command(func() error {
		if err := molo.ValidateDecoder(name); err != nil {
			return err
		}

		return s.player.SwapDecoder(name)
	})
}

// SetBackend changes the playback backend, reopening the device.
func (s *PlayerService) SetBackend(name string) error {
	return s.command(func() error {
		if err := molo.ValidateBackend(name); err != nil {
			return err
		}

		return s.player.SwapBackend(name)
	})
}

// QueueRow holds one bound queue entry, falling back to Name until tags resolve.
type QueueRow struct {
	Index   int                 `json:"index"`
	Path    string              `json:"path"`
	Name    string              `json:"name"`
	Title   string              `json:"title"`
	Artist  string              `json:"artist"`
	Artists []library.ArtistRef `json:"artists,omitempty"`
	Album   string              `json:"album"`
	CoverID string              `json:"coverId"`
	Active  bool                `json:"active"`
}

// Snapshot is the complete bound player state pushed to the UI.
type Snapshot struct {
	State  string `json:"state"`
	Path   string `json:"path"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// ArtistID is the remote track's first artist browse ID, or "".
	ArtistID string              `json:"artistId"`
	Artists  []library.ArtistRef `json:"artists,omitempty"`
	// CoverID identifies active artwork fetched via [PlayerService.Cover].
	CoverID   string     `json:"coverId"`
	CoverMime string     `json:"coverMime"`
	Codec     string     `json:"codec"`
	Container string     `json:"container"`
	Position  int64      `json:"position"` // milliseconds
	Duration  int64      `json:"duration"` // milliseconds
	Volume    float64    `json:"volume"`
	Queue     []QueueRow `json:"queue"`
	QueueIdx  int        `json:"queueIdx"`
	Shuffled  bool       `json:"shuffled"`
	// Repeat is "off", "all", or "one".
	Repeat  string `json:"repeat"`
	Decoder string `json:"decoder"`
	// DecoderPref is the user's configured decoder preference (empty for Auto).
	DecoderPref string       `json:"decoderPref"`
	Backend     string       `json:"backend"`
	SampleRate  int          `json:"sampleRate"`
	Channels    int          `json:"channels"`
	BitrateKbps int          `json:"bitrateKbps"`
	Error       string       `json:"error"`
	Preview     PreviewState `json:"preview"`

	// UpNext holds staged Auto Mix suggestions kept outside the queue until needed.
	UpNext                []QueueRow `json:"upNext"`
	AutoMixDisabled       bool       `json:"autoMixDisabled"`
	AutoMixLoading        bool       `json:"autoMixLoading"`
	Retrying              bool       `json:"retrying"`
	Buffering             bool       `json:"buffering"`
	HasVideo              bool       `json:"hasVideo"`
	MusicVideoID          string     `json:"musicVideoId"`
	SeekLoading           bool       `json:"seekLoading"`
	SeekTargetMs          int64      `json:"seekTargetMs"`
	StreamDownloadedBytes int64      `json:"streamDownloadedBytes"`
	StreamTotalBytes      int64      `json:"streamTotalBytes"`
}

// PlaybackSnapshot carries the non-queue fields emitted at 4 Hz.
type PlaybackSnapshot struct {
	State                 string       `json:"state"`
	Path                  string       `json:"path"`
	Title                 string       `json:"title"`
	Artist                string       `json:"artist"`
	Album                 string              `json:"album"`
	ArtistID              string              `json:"artistId"`
	Artists               []library.ArtistRef `json:"artists,omitempty"`
	CoverID               string       `json:"coverId"`
	CoverMime             string       `json:"coverMime"`
	Codec                 string       `json:"codec"`
	Container             string       `json:"container"`
	Position              int64        `json:"position"`
	Duration              int64        `json:"duration"`
	Volume                float64      `json:"volume"`
	QueueIdx              int          `json:"queueIdx"`
	Shuffled              bool         `json:"shuffled"`
	Repeat                string       `json:"repeat"`
	Decoder               string       `json:"decoder"`
	DecoderPref           string       `json:"decoderPref"`
	Backend               string       `json:"backend"`
	SampleRate            int          `json:"sampleRate"`
	Channels              int          `json:"channels"`
	BitrateKbps           int          `json:"bitrateKbps"`
	Error                 string       `json:"error"`
	Preview               PreviewState `json:"preview"`
	AutoMixDisabled       bool         `json:"autoMixDisabled"`
	AutoMixLoading        bool         `json:"autoMixLoading"`
	Retrying              bool         `json:"retrying"`
	Buffering             bool         `json:"buffering"`
	HasVideo              bool         `json:"hasVideo"`
	MusicVideoID          string       `json:"musicVideoId"`
	SeekLoading           bool         `json:"seekLoading"`
	SeekTargetMs          int64        `json:"seekTargetMs"`
	StreamDownloadedBytes int64        `json:"streamDownloadedBytes"`
	StreamTotalBytes      int64        `json:"streamTotalBytes"`
}

// QueueSnapshot carries queue and Up Next rows emitted only when they change.
type QueueSnapshot struct {
	Queue           []QueueRow `json:"queue"`
	QueueIdx        int        `json:"queueIdx"`
	UpNext          []QueueRow `json:"upNext"`
	AutoMixDisabled bool       `json:"autoMixDisabled"`
	AutoMixLoading  bool       `json:"autoMixLoading"`
}

// Options is the static chooser data.
type Options struct {
	Codecs   []CodecOption `json:"codecs"`
	Backends []string      `json:"backends"`
	Effects  []string      `json:"effects"`
}

// CodecOption pairs a decoder registry key with its display label.
type CodecOption struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// SpectrumConfig defines the visualizer settings payload echoed by the UI.
type SpectrumConfig struct {
	Bars    int    `json:"bars"`
	MinHz   int    `json:"minHz"`
	MaxHz   int    `json:"maxHz"`
	FFT     int    `json:"fft"`   // 0 selects the default size
	Scale   string `json:"scale"` // "dynamic" (default) or "fixed" (-100..0 dBFS)
	Rate    int    `json:"rate"`  // frames per second (0 selects default)
	Enabled bool   `json:"enabled"`
}

// command runs one engine call with the shared error policy.
func (s *PlayerService) command(fn func() error) error {
	if err := fn(); err != nil {
		s.setError(err.Error())
		snap := s.Snapshot()
		s.emitState(snap)
		s.syncPresence(snap)

		return err
	}
	s.clearError()
	snap := s.Snapshot()
	s.syncLyrics(snap)
	s.syncAutoMix(snap)
	snap.UpNext, snap.AutoMixDisabled, snap.AutoMixLoading = s.autoMix.snapshot()
	s.emitState(snap)
	s.syncPresence(snap)

	return nil
}

// commandID is command for an editor call that returns a new stage ID.
func (s *PlayerService) commandID(fn func() (string, error)) (string, error) {
	id, err := fn()
	if err != nil {
		s.setError(err.Error())
		snap := s.Snapshot()
		s.emitState(snap)
		s.syncPresence(snap)

		return "", err
	}
	s.clearError()
	snap := s.Snapshot()
	s.syncLyrics(snap)
	s.emitState(snap)
	s.syncPresence(snap)

	return id, nil
}

// expand resolves files and sorted folders recursively into deduplicated playable paths.
func (s *PlayerService) expand(paths []string) ([]string, error) {
	supported := make(map[string]bool)
	for _, ext := range molo.SupportedExtensions() {
		supported[strings.ToLower(ext)] = true
	}

	var out []string
	seen := make(map[string]bool)
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			add(p)

			continue
		}

		found, err := collectDir(p, supported)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			add(f)
		}
	}

	return out, nil
}

type seekLoadState struct {
	active  bool
	loading bool
	path    string
	fromMs  int64
	target  int64
}

func (s *PlayerService) notifySeekWake() {
	if s == nil || s.seekWake == nil {
		return
	}
	select {
	case s.seekWake <- struct{}{}:
	default:
	}
}

func (s *PlayerService) startSeekState(path string, fromMs, targetMs int64) {
	s.mu.Lock()
	// Keep the original position across rapid forward drags while buffering so
	// forward-vs-backward comparison still measures from playback's real spot.
	if s.seek.active && s.seek.path == path {
		fromMs = s.seek.fromMs
	}
	s.seek = seekLoadState{
		active: true,
		path:   path,
		fromMs: fromMs,
		target: targetMs,
	}
	s.mu.Unlock()
}

func (s *PlayerService) clearSeekState() {
	s.mu.Lock()
	s.seek = seekLoadState{}
	s.mu.Unlock()
}

func (s *PlayerService) finishSeekState(landedMs int64) {
	s.mu.Lock()
	if s.seek.active {
		diff := s.seek.target - landedMs
		if diff < 0 {
			diff = -diff
		}
		if diff <= 10 {
			s.seek = seekLoadState{}
		}
	}
	s.mu.Unlock()
}

func (s *PlayerService) trackRemoteOpen(ref string) func() {
	s.mu.Lock()
	if s.openRefs == nil {
		s.openRefs = make(map[string]int)
	}
	s.openRefs[ref]++
	s.mu.Unlock()
	s.notifySeekWake()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if n := s.openRefs[ref]; n <= 1 {
				delete(s.openRefs, ref)
			} else {
				s.openRefs[ref] = n - 1
			}
			s.mu.Unlock()
			s.notifySeekWake()
		})
	}
}

func (s *PlayerService) isOpeningRef(ref string) bool {
	if ref == "" {
		return false
	}
	s.mu.Lock()
	n := s.openRefs[ref]
	s.mu.Unlock()
	return n > 0
}

// bufferingForSnapshot reports whether the active track is resolving/opening or
// stalled waiting for uncached stream bytes outside an active seek.
func (s *PlayerService) bufferingForSnapshot(snap molo.Snapshot, seekLoading bool) (bool, int64, int64) {
	if snap.Path == "" || seekLoading {
		return false, 0, 0
	}
	dl, tot, done, waiting, tracked := s.streams.Progress(snap.Path)
	if s.isOpeningRef(snap.Path) {
		if tracked {
			return true, dl, tot
		}
		return true, 0, 0
	}
	if (snap.State == molo.Playing || snap.State == molo.Paused) && tracked && !done && waiting {
		return true, dl, tot
	}
	return false, 0, 0
}

func (s *PlayerService) seekProgressForSnapshot(snap molo.Snapshot) (loading bool, targetMs, downloaded, total int64) {
	if snap.State != molo.Playing && snap.State != molo.Paused {
		return false, 0, 0, 0
	}

	s.mu.Lock()
	seek := s.seek
	s.mu.Unlock()
	if !seek.active || seek.path != snap.Path {
		return false, 0, 0, 0
	}

	dl, tot, done, waiting, tracked := s.streams.Progress(snap.Path)
	if !tracked {
		return false, 0, 0, 0
	}

	durMs := snap.Duration.Milliseconds()
	activeLoad := seek.loading
	if !activeLoad && !done {
		if waiting {
			activeLoad = true
		} else if seek.target > seek.fromMs {
			if tot <= 0 || durMs <= 0 {
				activeLoad = true
			} else if float64(tot)*(float64(seek.target)/float64(durMs)) > float64(dl) {
				activeLoad = true
			}
		}
	}
	if !activeLoad {
		return false, 0, 0, 0
	}

	if !seek.loading {
		s.mu.Lock()
		if s.seek.active && s.seek.path == seek.path && s.seek.target == seek.target {
			s.seek.loading = true
		}
		s.mu.Unlock()
	}

	return true, seek.target, dl, tot
}

func (s *PlayerService) setError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func (s *PlayerService) clearError() {
	s.mu.Lock()
	s.lastError = ""
	s.mu.Unlock()
}

// emit forwards an event to emitHook and the Wails event bus when active.
func (s *PlayerService) emit(name string, data any) {
	if s.emitHook != nil {
		s.emitHook(name, data)
	}
	if app := application.Get(); app != nil {
		app.Event.Emit(name, data)
	}
}

func playbackSnapshot(snap Snapshot) PlaybackSnapshot {
	return PlaybackSnapshot{
		State:                 snap.State,
		Path:                  snap.Path,
		Title:                 snap.Title,
		Artist:                snap.Artist,
		Album:                 snap.Album,
		ArtistID:              snap.ArtistID,
		Artists:               snap.Artists,
		CoverID:               snap.CoverID,
		CoverMime:             snap.CoverMime,
		Codec:                 snap.Codec,
		Container:             snap.Container,
		Position:              snap.Position,
		Duration:              snap.Duration,
		Volume:                snap.Volume,
		QueueIdx:              snap.QueueIdx,
		Shuffled:              snap.Shuffled,
		Repeat:                snap.Repeat,
		Decoder:               snap.Decoder,
		DecoderPref:           snap.DecoderPref,
		Backend:               snap.Backend,
		SampleRate:            snap.SampleRate,
		Channels:              snap.Channels,
		BitrateKbps:           snap.BitrateKbps,
		Error:                 snap.Error,
		Preview:               snap.Preview,
		AutoMixDisabled:       snap.AutoMixDisabled,
		AutoMixLoading:        snap.AutoMixLoading,
		Retrying:              snap.Retrying,
		Buffering:             snap.Buffering,
		HasVideo:              snap.HasVideo,
		MusicVideoID:          snap.MusicVideoID,
		SeekLoading:           snap.SeekLoading,
		SeekTargetMs:          snap.SeekTargetMs,
		StreamDownloadedBytes: snap.StreamDownloadedBytes,
		StreamTotalBytes:      snap.StreamTotalBytes,
	}
}

func queueSnapshot(snap Snapshot) QueueSnapshot {
	return QueueSnapshot{
		Queue:           snap.Queue,
		QueueIdx:        snap.QueueIdx,
		UpNext:          snap.UpNext,
		AutoMixDisabled: snap.AutoMixDisabled,
		AutoMixLoading:  snap.AutoMixLoading,
	}
}

func queueRowEqual(a, b QueueRow) bool {
	return a.Index == b.Index &&
		a.Path == b.Path &&
		a.Name == b.Name &&
		a.Title == b.Title &&
		a.Artist == b.Artist &&
		a.Album == b.Album &&
		a.CoverID == b.CoverID &&
		a.Active == b.Active &&
		slices.Equal(a.Artists, b.Artists)
}

func queueRowsEqual(a, b []QueueRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !queueRowEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func playbackSnapshotEqual(a, b PlaybackSnapshot) bool {
	return a.State == b.State &&
		a.Path == b.Path &&
		a.Title == b.Title &&
		a.Artist == b.Artist &&
		a.Album == b.Album &&
		a.ArtistID == b.ArtistID &&
		slices.Equal(a.Artists, b.Artists) &&
		a.CoverID == b.CoverID &&
		a.CoverMime == b.CoverMime &&
		a.Codec == b.Codec &&
		a.Container == b.Container &&
		a.Position == b.Position &&
		a.Duration == b.Duration &&
		a.Volume == b.Volume &&
		a.QueueIdx == b.QueueIdx &&
		a.Shuffled == b.Shuffled &&
		a.Repeat == b.Repeat &&
		a.Decoder == b.Decoder &&
		a.DecoderPref == b.DecoderPref &&
		a.Backend == b.Backend &&
		a.SampleRate == b.SampleRate &&
		a.Channels == b.Channels &&
		a.BitrateKbps == b.BitrateKbps &&
		a.Error == b.Error &&
		a.Preview == b.Preview &&
		a.AutoMixDisabled == b.AutoMixDisabled &&
		a.AutoMixLoading == b.AutoMixLoading &&
		a.Retrying == b.Retrying &&
		a.Buffering == b.Buffering &&
		a.HasVideo == b.HasVideo &&
		a.MusicVideoID == b.MusicVideoID &&
		a.SeekLoading == b.SeekLoading &&
		a.SeekTargetMs == b.SeekTargetMs &&
		a.StreamDownloadedBytes == b.StreamDownloadedBytes &&
		a.StreamTotalBytes == b.StreamTotalBytes
}

func queueSnapshotEqual(a, b QueueSnapshot) bool {
	return a.QueueIdx == b.QueueIdx &&
		a.AutoMixDisabled == b.AutoMixDisabled &&
		a.AutoMixLoading == b.AutoMixLoading &&
		queueRowsEqual(a.Queue, b.Queue) &&
		queueRowsEqual(a.UpNext, b.UpNext)
}

func cloneQueueSnapshot(q QueueSnapshot) QueueSnapshot {
	q.Queue = slices.Clone(q.Queue)
	q.UpNext = slices.Clone(q.UpNext)
	return q
}

func (s *PlayerService) emitPreviewSnapshot() {
	if s == nil || s.player == nil {
		return
	}
	if s.emitHook == nil && application.Get() == nil {
		return
	}
	s.emitState(s.Snapshot())
}

func (s *PlayerService) emitState(snap Snapshot) {
	pb := playbackSnapshot(snap)
	qs := queueSnapshot(snap)

	s.emitMu.Lock()
	queueChanged := !s.hasEmitted || !queueSnapshotEqual(s.lastQueue, qs)
	s.lastPlayback = pb
	if queueChanged {
		s.lastQueue = cloneQueueSnapshot(qs)
	}
	s.hasEmitted = true
	s.emitMu.Unlock()

	s.emit(eventPlayback, pb)
	if queueChanged {
		s.emit(eventQueue, qs)
	}
}

func (s *PlayerService) emitTick(snap Snapshot) {
	pb := playbackSnapshot(snap)
	qs := queueSnapshot(snap)

	s.emitMu.Lock()
	pbChanged := !s.hasEmitted || !playbackSnapshotEqual(s.lastPlayback, pb)
	queueChanged := !s.hasEmitted || !queueSnapshotEqual(s.lastQueue, qs)
	active := snap.State == "playing" || snap.Preview.Active
	if !pbChanged && !queueChanged && !active {
		s.emitMu.Unlock()
		return
	}
	s.lastPlayback = pb
	if queueChanged {
		s.lastQueue = cloneQueueSnapshot(qs)
	}
	s.hasEmitted = true
	s.emitMu.Unlock()

	if pbChanged || active {
		s.emit(eventPlayback, pb)
	}
	if queueChanged {
		s.emit(eventQueue, qs)
	}
}

func bitrateKbps(bps int) int {
	if bps <= 0 {
		return 0
	}

	return int(math.Round(float64(bps) / 1000))
}

// stateName maps a sealed molo.State to its wire string.
func stateName(st molo.State) string {
	switch st {
	case molo.Playing:
		return "playing"
	case molo.Paused:
		return "paused"
	case molo.Stopped:
		return "stopped"
	default:
		return "idle"
	}
}

// queueRows builds QueueRow entries using YTM, Navidrome, or local tag metadata.
func (s *PlayerService) queueRows(paths []string, active int) []QueueRow {
	rows := make([]QueueRow, len(paths))
	for i, p := range paths {
		if isYTMRef(p) {
			// A title-less stub (e.g. media-kind) must not block the fill.
			// A successful fill is cached in the index, so the cost is once per track.
			if t, ok := s.ytm.lookup(p); !ok || t.Title == "" {
				if cat, found := s.catalogYTMTrack(p); found {
					s.ytm.put(cat)
				}
				if cur, ok := s.ytm.lookup(p); !ok || cur.Title == "" {
					if meta, found := s.downloadedMeta(p); found {
						s.ytm.put(ytmTrack{
							ID:         firstNonEmpty(meta.NativeID, ytmID(p)),
							Title:      meta.Title,
							Artist:     meta.Artist,
							Album:      meta.Album,
							DurationMs: meta.DurationMs,
							CoverID:    meta.CoverID,
						})
					} else if meta, found := s.cachedMeta(ytmID(p)); found {
						s.ytm.put(ytmTrack{
							ID:           meta.NativeID,
							Title:        meta.Title,
							Artist:       meta.Artist,
							Album:        meta.Album,
							DurationMs:   meta.DurationMs,
							CoverID:      meta.CoverID,
							ThumbnailURL: meta.ThumbnailURL,
							MediaKind:    meta.MediaKind,
						})
					}
				}
			}
			if t, ok := s.ytm.lookup(p); !ok || t.Title == "" {
				s.hydrateQueueRef(p)
			}
			rows[i] = ytmQueueRow(i, p, active, s.ytm)
			s.recordCoverHint(rows[i].CoverID, rows[i].Path)
			continue
		}
		if isNavidromeRef(p) {
			row := QueueRow{Index: i, Path: p, Active: i == active}
			if tr, ok := s.catalogNavidromeTrack(p); ok {
				row.Title = tr.Title
				row.Artist = tr.Artist
				row.Album = tr.Album
				row.CoverID = tr.CoverID
			} else if meta, ok := s.downloadedMeta(p); ok {
				row.Title = meta.Title
				row.Artist = meta.Artist
				row.Album = meta.Album
				row.CoverID = meta.CoverID
			} else if meta, ok := s.cachedMeta(navidromeStableHash(p)); ok {
				row.Title = meta.Title
				row.Artist = meta.Artist
				row.Album = meta.Album
				row.CoverID = meta.CoverID
			}
			s.recordCoverHint(row.CoverID, row.Path)
			rows[i] = row
			continue
		}
		tags := s.index.lookup(p)
		rows[i] = QueueRow{
			Index:   i,
			Path:    p,
			Name:    filepath.Base(p),
			Title:   tags.Title,
			Artist:  tags.Artist,
			Album:   tags.Album,
			CoverID: tags.CoverID,
			Active:  i == active,
		}
		s.recordCoverHint(rows[i].CoverID, rows[i].Path)
	}

	for i := range rows {
		rows[i].Artist = trimArtistTopic(rows[i].Artist)
	}

	return rows
}

// hydrateQueueRef fills one title-less queue row in the background, once per ref.
// queueRows runs inside Snapshot on every emit, so the lookup stays off that path.
func (s *PlayerService) hydrateQueueRef(ref string) {
	if s.ytmProv == nil {
		return
	}
	key := canonicalYTMIndexKey(ref)
	s.queueHydrateMu.Lock()
	if s.queueHydrateInflight == nil {
		s.queueHydrateInflight = make(map[string]struct{})
	}
	if s.queueHydrateDone == nil {
		s.queueHydrateDone = make(map[string]struct{})
	}
	if _, ok := s.queueHydrateInflight[key]; ok {
		s.queueHydrateMu.Unlock()
		return
	}
	if _, ok := s.queueHydrateDone[key]; ok {
		s.queueHydrateMu.Unlock()
		return
	}
	s.queueHydrateInflight[key] = struct{}{}
	s.queueHydrateMu.Unlock()

	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := s.ytmProv.hydrateSongMeta(ctx, ref)
		s.queueHydrateMu.Lock()
		delete(s.queueHydrateInflight, key)
		if len(s.queueHydrateDone) > 1024 {
			s.queueHydrateDone = make(map[string]struct{})
		}
		s.queueHydrateDone[key] = struct{}{}
		s.queueHydrateMu.Unlock()
		if t.Title != "" && s.player != nil {
			s.emitState(s.Snapshot())
		}
	}()
}

const maxCoverHints = 2048

func (s *PlayerService) recordCoverHint(coverID, trackPath string) {
	if coverID == "" || trackPath == "" {
		return
	}
	s.coverHintsMu.Lock()
	defer s.coverHintsMu.Unlock()
	if s.coverHints == nil {
		s.coverHints = make(map[string]string)
	} else if _, exists := s.coverHints[coverID]; !exists && len(s.coverHints) >= maxCoverHints {
		clear(s.coverHints)
	}
	s.coverHints[coverID] = trackPath
}

func (s *PlayerService) lookupCoverHint(coverID string) string {
	if coverID == "" {
		return ""
	}
	s.coverHintsMu.Lock()
	defer s.coverHintsMu.Unlock()
	return s.coverHints[coverID]
}

type dlMetaCacheEntry struct {
	path string
	meta trackcache.Meta
}

func (s *PlayerService) clearDownloadMetaCache() {
	if s == nil {
		return
	}
	s.dlMetaMu.Lock()
	s.dlMeta = nil
	s.dlMetaMu.Unlock()
}

// downloadedMeta builds fallback QueueRow metadata from an audio file stored
// in downloads when the catalogue has no row yet, memoized per path until the
// download store changes.
func (s *PlayerService) downloadedMeta(ref string) (trackcache.Meta, bool) {
	key := downloadKeyFor(ref)
	if s == nil || s.downloads == nil || key == "" {
		return trackcache.Meta{}, false
	}
	path, ok := s.downloads.Path(key)
	if !ok {
		return trackcache.Meta{}, false
	}

	s.dlMetaMu.Lock()
	cached, hit := s.dlMeta[key]
	s.dlMetaMu.Unlock()
	if hit && cached.path == path {
		meta := cached.meta
		meta.Ref = ref
		return meta, true
	}

	tags := downloadtrack.ReadFileTags(path)
	dur := tags.DurationMs
	if dur <= 0 {
		dur = downloadtrack.ReadFileDurationMs(path)
	}
	var cid string
	if len(tags.Cover) > 0 && s.art != nil {
		if id, err := s.art.Put(tags.Cover); err == nil {
			cid = id
		}
	}
	meta := trackcache.Meta{
		Ref:        ref,
		Title:      tags.Title,
		Artist:     tags.Artist,
		Album:      tags.Album,
		DurationMs: dur,
		CoverID:    cid,
	}

	s.dlMetaMu.Lock()
	if s.dlMeta == nil {
		s.dlMeta = make(map[string]dlMetaCacheEntry)
	}
	s.dlMeta[key] = dlMetaCacheEntry{path: path, meta: meta}
	s.dlMetaMu.Unlock()

	return meta, true
}

// cachedMeta reads a cache pair for a queue row. It is the fallback when the
// catalogue has no row for a track that is cached on disk, so a queue built
// after a restart still shows a title instead of a reference.
func (s *PlayerService) cachedMeta(key string) (trackcache.Meta, bool) {
	if s == nil || s.tracks == nil || key == "" {
		return trackcache.Meta{}, false
	}

	return s.tracks.Meta(key)
}

// ytmQueueRow builds a QueueRow from cached YouTube Music metadata.
func ytmQueueRow(i int, ref string, active int, index *ytmIndex) QueueRow {
	t, _ := index.lookup(ref)

	return QueueRow{
		Index:   i,
		Path:    ref,
		Name:    t.Title,
		Title:   t.Title,
		Artist:  t.Artist,
		Artists: t.Artists,
		Album:   t.Album,
		CoverID: t.coverID(),
		Active:  i == active,
	}
}

// codecOptions lists decoder choices with Auto first.
func codecOptions() []CodecOption {
	codecs := molo.Codecs()
	out := make([]CodecOption, 0, len(codecs)+1)
	out = append(out, CodecOption{Name: "", Label: "Auto"})
	for _, c := range codecs {
		out = append(out, CodecOption{Name: c.Name, Label: codecLabel(c)})
	}

	return out
}

// backendOptions lists user-facing playback backends with Auto first, excluding dev sinks.
func backendOptions() []string {
	return append([]string{""}, molo.UserBackends()...)
}

// collectDir walks root recursively for sorted playable files, skipping unreadable directories.
func collectDir(root string, supported map[string]bool) ([]string, error) {
	var found []string

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}
		if !d.IsDir() && supported[strings.ToLower(filepath.Ext(path))] {
			found = append(found, path)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(found)

	return found, nil
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}

	return v
}

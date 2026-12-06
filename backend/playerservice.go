// Package backend is the Wails v3 desktop front end for the molo engine. The Go
// side is a thin adapter: it owns one molo.Player, turns its sealed event
// stream into Wails events, and exposes the facade's cheap commands as bound
// methods. No audio logic lives here; only the UI this package decides.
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
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	"github.com/dlcuy22/molow/internal/spectrum"
	"github.com/dlcuy22/molow/internal/trackcache"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Event names the frontend subscribes to. They are constants because a typo in
// a string on either side of the bridge is a silent no-op that the generated
// binding cannot catch.
const (
	// eventPlayback carries the lean playback fields on every accepted change and
	// on the 4 Hz display tick, staying well under Wails' 8 KB inline limit.
	eventPlayback = "molo:playback"
	// eventQueue carries queue and Up Next rows only when they change.
	eventQueue = "molo:queue"
	// eventFrame carries one spectrum frame from the visualizer goroutine.
	eventFrame = "molo:spectrum"
	// eventEffectMeters carries the lean effect meters on their own faster tick,
	// so a gain-reduction needle moves without the full chain snapshot.
	eventEffectMeters = "molo:effect-meters"
	// eventSettings broadcasts saved AppSettings so secondary windows mirror
	// setting changes live.
	eventSettings = "molo:settings"
	// eventWindowMinimized mirrors the main window's native minimize state so the
	// frontend can unload heavy video decoding and backdrop animations while hidden.
	eventWindowMinimized = "molo:window-minimized"
)

// positionInterval is the snapshot refresh period. The engine reports discrete
// changes as events; the position is continuous, so a poll is what keeps the
// progress bar moving. 4 Hz matches the TUI: smooth for a whole-second clock
// and negligible next to the decoder.
const positionInterval = 250 * time.Millisecond

// effectMeterInterval is the fast effect-meter tick. The snapshot's 4 Hz is
// fine for a static curve but visibly stepped for a moving gain-reduction
// needle or a scrolling dynamics graph, so the meters ride their own tick
// between snapshots. 60 Hz matches the display so a graph's newest sample lands
// once per frame; the payload is a few floats per metered stage and no schema
// or values, so it stays cheaper than the spectrum's own 60 Hz transform.
const effectMeterInterval = 16 * time.Millisecond

// PlayerService owns the engine and the bridge to the frontend.
//
// It is a Wails service, hence a singleton shared by every window, so all
// mutable state is guarded. The engine itself is safe for concurrent use; what
// needs protecting here is the UI's assembled view of it.
type PlayerService struct {
	player molo.Player

	mu        sync.Mutex
	lastError string
	// indexedQueue is the queue the tag index was last reconciled against, so
	// the 4 Hz snapshot does not re-walk an unchanged queue.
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

	// index resolves and caches the tags of every queued track, so the palette
	// can search a queue the engine has not described. ctx is cancelled on
	// shutdown to stop any reader still opening a file.
	index  *tagIndex
	ctx    context.Context
	cancel context.CancelFunc

	// ytm is the YouTube Music side: the catalogue metadata of every reference
	// the session has seen, and the provider that resolves a reference into
	// audio. The engine never sees either; the UI owns the catalogue.
	ytm     *ytmIndex
	ytmProv *ytmProvider

	coverHintsMu sync.Mutex
	coverHints   map[string]string

	// search caches the last search per query, so arrowing back through a
	// half-typed query does not spend a request. It is bounded and cleared on
	// shutdown with the rest.
	searchMu    sync.Mutex
	searchCache map[string][]YTMResult

	// preview is the palette's short-window audition, played on a second
	// player so the main track can stay loaded and paused underneath. It is
	// built on startup, once the engine exists.
	preview *previewer

	// art owns canonical <= 512px cover storage, data URLs, and accent palettes.
	art *artwork.Store

	// tracks owns the size-bounded on-disk LRU cache for streamed online tracks.
	tracks *trackcache.Store

	// videoCache caches resolved H.264 video stream URLs for /video/ range proxying.
	videoCacheMu      sync.Mutex
	videoCache        *videoFormatCache
	videoProxy        videoHTTPProxy
	videoKindMu       sync.Mutex
	videoKindInflight map[string]struct{}
	videoKindChecked  map[string]struct{}

	// spectrumMu guards the runner, which the tick goroutine reads and
	// ConfigureSpectrum replaces. It also guards the last emitted frame, so
	// the pump can suppress repeats without a second lock.
	spectrumMu  sync.Mutex
	spectrumCfg spectrum.Config
	runner      *spectrum.Runner
	// spectrumEnabled gates the pump. Off, the tick still fires but the
	// transform is skipped and nothing is emitted, so a hidden visualizer
	// costs no CPU. The runner is kept, not rebuilt, so switching back on
	// resumes from the live tap on the next tick.
	spectrumEnabled bool
	// windowHidden mirrors the main window's native minimise state. A
	// minimised WebView2 keeps compositing whatever it is sent — the
	// webview's own visibility events do not report the state reliably — so
	// the pump stops producing frames instead: the whole chain (transform,
	// serialise, bridge, repaint) is work nobody can see. Guarded by
	// spectrumMu with the rest of the pump's state.
	windowHidden bool
	// albumPlayerOpen mirrors whether the album player sheet is up. The
	// visualizer pane and the lyric column live only there, so the pump idles
	// while the sheet is closed instead of computing frames for an unmounted
	// display. The frontend reports the state through SetAlbumPlayerOpen.
	albumPlayerOpen bool
	// albumPlayerQueueOpen and queueCoverBarsAccurate allow the spectrum tap
	// to run for accurate queue cover bars while the main visualizer is off.
	albumPlayerQueueOpen    bool
	queueCoverBarsAccurate  bool
	queueBarsInit           bool
	queueBarsShown          bool
	queueBarsAccuracy       string
	queueBarsModeLast       string
	queueBarsVisualizerLast bool

	// effectWindowPresent reports whether anything draws the fast effect
	// meters. The production lookup asks the window manager; a test pins its
	// own so the gate can be exercised without a window system.
	effectWindowPresent func() bool

	// rateChanged wakes the spectrum tick when the configured rate moves, so
	// the ticker reschedules without rebuilding the runner. Buffered so a
	// reconfigure racing the pump never blocks.
	rateChanged chan struct{}

	// spectrumLast is the last emitted frame and spectrumLastSilent whether it
	// read as silence, so the pump can skip a frame that carries nothing new.
	spectrumLast       []float64
	spectrumLastSilent bool
	spectrumWS         spectrumWSServer

	// presence is the Discord Rich Presence integration. It is inert until the
	// user turns it on, so the snapshot pump always calls into it and the cost
	// when off is one comparison.
	presence presenceState

	// systemMedia publishes what is playing to the OS media controls (MPRIS on
	// Linux) and receives their transport commands. It is always on: unlike the
	// Discord presence there is no account or opt-in, and a host with no
	// transport simply stays inert.
	systemMedia systemMediaState

	// tray manages the desktop system tray icon and dynamic playback menu.
	tray trayState

	// appSettingsMu guards the persisted settings document, which the panel
	// edits and the settings file stores. The engine's own copy is the source
	// of truth for playback; this is the UI's view of it, kept so a save writes
	// the whole document rather than one field.
	appSettingsMu sync.Mutex
	appSettings   AppSettings

	// stateMu guards the session state document: the hot values (volume,
	// sidebar width) the machine writes while the user works. A write is
	// debounced, so a slider drag costs one save when the drag ends rather
	// than one per step. stateSaveMu serializes disk writes; when both are held,
	// acquire stateSaveMu before stateMu.
	stateSaveMu sync.Mutex
	stateMu     sync.Mutex
	state       SessionState
	stateTimer  *time.Timer

	// romanizer owns the lyric dictionary and its load/unload lifecycle.
	romanizer *romanizer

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
	ytmOpsOverride func(*ytmAccountOps)

	// The lyric prefetch runs one chain per track change, writes the result
	// to disk as a sidecar, and lets the lyric pane join it. The loader stays
	// the only read path; this state only tracks fetching and the session's
	// cached outcome.
	lyrics lyricsState

	// autoMix holds staged YouTube Music Song Radio ("Up Next") recommendations
	// outside the engine queue so adding tracks next or last is not blocked by
	// queued recommendations. Only the HEAD enters the queue when exhausted.
	autoMix autoMixState

	log *slog.Logger
}

// logger returns the service logger, or the default when a test built the
// service without one, so a log line cannot panic on a nil logger.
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

	s := &PlayerService{
		closing:         make(chan struct{}),
		spectrumCfg:     spectrum.DefaultConfig(),
		spectrumEnabled: true,
		// The pump starts armed: a service with no UI attached at all (server
		// mode, a test) keeps its old behaviour, and the frontend reports the
		// closed sheet as soon as it mounts.
		albumPlayerOpen:     true,
		effectWindowPresent: effectWindowPresent,
		rateChanged:         make(chan struct{}, 1),
		art:                 art,
		tracks:              tracks,
		index:               newTagIndex(),
		ytm:                 ytmIndex,
		ytmProv:             newYTMProvider(ytmIndex, art, ytmSeamlessSwap, nil),
		searchCache:         make(map[string][]YTMResult),
		appSettings:         settings,
		ctx:                 ctx,
		cancel:              cancel,
		log:                 slog.Default(),
	}
	s.romanizer = newRomanizer(func(msg string, args ...any) {
		s.logger().Info(msg, args...)
	})
	s.romanizer.wants = s.romanizationWanted
	s.ytmProv.tracks = tracks
	s.ytmProv.catalogTrack = s.catalogYTMTrack
	s.ytmProv.saveRemoteMeta = s.backfillYTMTrackMeta
	s.ytmProv.saveRemoteMediaKind = s.backfillYTMTrackMediaKind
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
	}
	return s.ytmMgr
}

func (s *PlayerService) navidromeManager() *navidromeManager {
	s.ndMgrMu.Lock()
	defer s.ndMgrMu.Unlock()
	if s.ndMgr == nil {
		s.ndMgr = newNavidromeManager(s)
	}
	return s.ndMgr
}

func (s *PlayerService) ensureSourceRouter() *audioRouter {
	if s.sources == nil {
		s.sources = newAudioRouter()
	}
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

// ServiceStartup builds the engine and starts the two background pumps. It is
// the v3 lifecycle hook; there is no OnStartup option in this framework.
func (s *PlayerService) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	s.applyLogSettings()
	s.syncRomanizer()
	loadScripts()

	p, err := molo.New(
		molo.WithProviders(s.ensureSourceRouter(), provider.NewNetworkProvider(nil), provider.LocalAudio{}),
		// The same switch the provider was built with: the engine consumes the
		// Upgrade only when this is set, and the provider offers it only when
		// it is, so the two cannot drift.
		// TODO: Move ytmSeamlessSwap out from Experimental
		molo.WithExperimental(molo.Experimental{SourceUpgrade: ytmSeamlessSwap}),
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
	s.autoMix.setDisabled(s.state.AutoMixDisabled)
	if s.state.Volume > 0 {
		s.player.SetVolume(s.state.Volume)
	}
	pp, err := molo.New()
	if err != nil {
		return fmt.Errorf("build preview player: %w", err)
	}
	s.preview = newPreviewer(s, pp)
	s.preview.start()
	// The engine's event channel is drained on its own goroutine and fanned out
	// to Wails events. Draining continuously matters: a UI that only listened
	// when it felt like it would let the engine's buffer fill and drop.
	s.wg.Add(3)
	go s.pumpEvents()
	go s.pumpSpectrum()
	go s.pumpEffectMeters()
	s.initDiscord()
	s.initSystemMedia()
	s.initLibraries()
	s.startDebugPump()
	s.startVideoHTTPProxy()
	s.startSpectrumWS()

	return nil
}

// ServiceShutdown stops the pumps and closes the engine before the framework
// tears the window down.
func (s *PlayerService) ServiceShutdown() error {
	// Only flush when a debounced save is pending, so a clean or
	// uninitialized shutdown cannot overwrite state.json.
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

	if s.player != nil {
		return s.player.Close()
	}

	return nil
}

// pumpEvents drains the engine's event stream and also ticks a position
// refresh. The engine emits an event only when something discrete changes; the
// position moves continuously, so without the tick the progress bar would sit
// still until the next track. This mirrors the TUI's poll: the same 4 Hz that
// is smooth for a whole-second clock and cheap next to the decoder.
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
			s.noteAutoMixEvent(ev, snap)
			snap = s.Snapshot()
			s.syncAutoMix(snap)
			s.syncPlaybackObserver(snap)
			s.emitState(snap)
			s.syncPresence(snap)
			s.syncSystemMedia(snap)
			s.syncTray(snap)
		case <-ticker.C:
			// A tick with no track is a wasted payload, but it is what lets the
			// UI show a first "Ready" and recover if a push was ever missed.
			snap := s.Snapshot()
			s.syncLyrics(snap)
			s.syncVideoKind(snap)
			s.syncAutoMix(snap)
			s.syncPlaybackObserver(snap)
			s.emitTick(snap)
			s.syncPresence(snap)
			s.syncSystemMedia(snap)
			s.syncTray(snap)
		}
	}
}

// noteEvent folds one engine event into state that outlives it. A failure is
// recorded; a track that starts clears the failure, because the message belongs
// to the track that died rather than to the session; a seek is forwarded to the
// desktop. The snapshot carries all of it, so the pump only publishes after
// this.
func (s *PlayerService) noteEvent(ev molo.Event) {
	switch e := ev.(type) {
	case molo.Failed:
		s.setError(e.Err.Error())
	case molo.TrackChanged:
		s.clearError()
	case molo.Seeked:
		s.systemMediaSeeked(e.Position)
	}
}

// pumpEffectMeters publishes the lean effect meters on their own faster tick.
// It is separate from pumpEvents because the 4 Hz snapshot would make a moving
// needle step, and separate from pumpSpectrum because the payload is different:
// a few floats per metered stage, not 150 bands.
func (s *PlayerService) pumpEffectMeters() {
	defer s.wg.Done()

	ticker := time.NewTicker(effectMeterInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.closing:
			return
		case <-ticker.C:
			s.publishEffectMeters()
		}
	}
}

// publishEffectMeters emits one lean meter payload. A chain with no metered
// stage, or an engine that is not built yet, emits nothing rather than an empty
// event, so an idle player does not push a payload at 60 Hz forever. A closed
// effects window skips the engine read entirely, because only that window
// draws the meters.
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

// pumpSpectrum reads the tap on its own clock and publishes a frame. Running
// the transform here rather than in the frontend keeps a slow or backgrounded
// webview from holding anything valuable.
func (s *PlayerService) pumpSpectrum() {
	defer s.wg.Done()

	ticker := time.NewTicker(s.spectrumPeriod())
	defer ticker.Stop()

	for {
		select {
		case <-s.closing:
			return
		case <-s.rateChanged:
			// The rate is a CPU dial, not a shape: reschedule the tick and
			// keep the runner's live window, so the switch is seamless.
			ticker.Reset(s.spectrumPeriod())
		case <-ticker.C:
			s.publishSpectrum()
		}
	}
}

// spectrumPeriod is the visualizer analysis period. The runner slides its
// 8192-sample window by the wall-clock time since the previous frame, so each
// analysis advances ~800 new samples at 60 Hz with heavy window overlap:
// consecutive spectra correlate and the motion reads as continuous with no
// follower lagging it, regardless of how coarsely the tap below delivers the
// audio. The rate only trades detail for CPU.
func (s *PlayerService) spectrumPeriod() time.Duration {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()

	return time.Second / time.Duration(s.spectrumCfg.Rate)
}

// publishSpectrum computes one frame and emits it as a plain slice of levels.
// A disabled visualizer skips the transform entirely: the tick still fires, but
// with no listener the display would only burn CPU on a frame nobody draws. A
// minimised main window skips too: a webview keeps compositing frames it is
// sent even when nobody can see them. So does a closed album player, where no
// visualizer is mounted to draw them. A frame that carries nothing new is
// skipped: an identical repeat (the runner holds its display while the tap has
// no new samples, e.g. paused) or continued near-silence after the drain
// already reached the floor. Without this the bridge would push 150 floats at
// 60 Hz forever, even for a frozen or empty display the frontend would just
// redraw identically.
func (s *PlayerService) publishSpectrum() {
	s.spectrumMu.Lock()
	runner := s.runner
	enabled := s.spectrumEnabled
	queueTap := s.albumPlayerQueueOpen && s.queueCoverBarsAccurate
	hidden := s.windowHidden
	open := s.albumPlayerOpen
	s.spectrumMu.Unlock()
	if runner == nil || (!enabled && !queueTap) || hidden || !open {
		return
	}

	bands := runner.Frame()
	if s.suppressSpectrum(bands) {
		return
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

// setMainWindowMinimised records the main window's native state, as reported
// by the OS events Wails fires. The webview's own visibility is not consulted:
// a minimised WebView2 does not reliably report hidden, so the state has to
// come from the window itself.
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

// suppressSpectrum skips redundant or near-silent frames (using a small epsilon
// because release decay approaches zero asymptotically) and records emitted ones.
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

// visualizerDelayMs returns the clamped visualizer delay from app settings.
func (s *PlayerService) visualizerDelayMs() int {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return clampVisualizerDelayMs(s.appSettings.General.VisualizerDelayMs)
}

// rebuildRunner installs a new spectrum runner from the current config; caller must not hold spectrumMu.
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

// Snapshot is the bound read the UI calls once on mount and then treats as
// push-updated. It is cheap by the facade's contract, so a stray poll is fine.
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

	return Snapshot{
		State:           stateName(snap.State),
		Path:            snap.Path,
		Title:           title,
		Artist:          artist,
		Album:           album,
		ArtistID:        s.currentArtistID(snap.Path),
		CoverID:         coverID,
		CoverMime:       snap.Meta.Tags.CoverMIME,
		Codec:           snap.Meta.Codec,
		Container:       snap.Meta.Container,
		Position:        snap.Position.Milliseconds(),
		Duration:        snap.Duration.Milliseconds(),
		Volume:          snap.Volume,
		Queue:           rows,
		QueueIdx:        snap.QueueIndex,
		Shuffled:        s.player.Shuffled(),
		Repeat:          repeatName(snap.Repeat),
		Decoder:         snap.Decoder,
		DecoderPref:     s.player.Settings().Decoder,
		Backend:         snap.Backend,
		SampleRate:      snap.Format.Rate,
		Channels:        snap.Format.Ch,
		Error:           lastErr,
		Preview:         preview,
		UpNext:          upNext,
		AutoMixDisabled: autoMixDisabled,
		AutoMixLoading:  autoMixLoading,
		HasVideo:        s.trackHasVideo(snap.Path),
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

// snapshotMeta fills in title, artist, album and coverID from the active queue
// row or catalogue index during the window between a track switch and the
// engine's asynchronous tag resolution landing.
func (s *PlayerService) snapshotMeta(snap molo.Snapshot, rows []QueueRow) (title, artist, album, coverID string) {
	title = snap.Meta.Tags.Title
	artist = snap.Meta.Tags.Artist
	album = snap.Meta.Tags.Album
	coverID = s.snapshotCoverID(snap)
	if snap.Path == "" {
		return title, artist, album, coverID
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

	return title, artist, album, coverID
}

// currentArtistID returns the first credited artist's browse id for a remote
// track, or "" for a local file. It is carried in the snapshot so the settings
// preview can fetch the avatar without a second search; the presence path reads
// the same id from the catalogue index.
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

// snapshotCoverID resolves the canonical artwork id for the active track.
// For catalogued YTM tracks it prefers the stored CoverID already on disk so
// playback, queue rows and library cards share one cache entry without re-hashing.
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

// syncIndex reconciles the tag index with the queue, but only when the queue
// actually changed. Snapshot is polled at 4 Hz, and re-walking an unchanged
// queue on every tick would be pure waste.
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

// syncYTM reconciles the YouTube Music catalogue index with the queue: it
// protects the references the queue holds and bounds the rest. It runs whenever
// the queue changes, alongside the tag index.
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

// equalPaths reports whether two queues hold the same paths in the same order.
// It is the queue's identity for the index: a reorder is a new queue because
// the rows the palette jumps to are positional.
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

// Cover returns the current track's artwork as an inline data URL, or an empty
// string when the track has none. The snapshot carries only the id, so the
// payload a UI redraws at 4 Hz stays small; the bytes cross the bridge once,
// when the id changes. The store keys normalized art by that id, so revisiting
// a track does not re-decode its art.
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
		// The track moved on between the request and this read; answer with
		// nothing rather than the wrong art.
		return ""
	}
	if _, err := s.art.Put(data); err != nil {
		s.log.Warn("cover: skipping undecodable artwork", "error", err)

		return ""
	}
	url, _ := s.art.DataURL(id)

	return url
}

// searchCacheMax bounds the remembered searches. The palette fires one request
// per settled query, so a session accumulates them; past the cap the cache is
// dropped whole, which is cheap and cannot grow unbounded.
const searchCacheMax = 32

// QueueCover returns the artwork of one queued track as an inline data URL, or
// an empty string when it has none. The palette asks only for the rows it is
// about to draw, so a large queue never pays to decode art the user will not
// see. The store keys normalized art by the content id the row carries, so a
// repeat ask and a track that reappears are both served without re-reading the
// file.
func (s *PlayerService) QueueCover(path string) string {
	// A remote reference has no file to read; its art comes from the
	// catalogue, already fetched when the row was added or the track opened.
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
		// The file changed under us; the row's id is stale, so answer nothing
		// rather than art that no longer matches.
		return ""
	}
	if _, err := s.art.Put(data); err != nil {
		s.log.Warn("cover: skipping undecodable artwork", "path", path, "error", err)

		return ""
	}
	url, _ := s.art.DataURL(tags.CoverID)

	return url
}

// ytmCover returns a remote track's artwork as an inline data URL, or "" when
// it has none. It is a plain read for the frontend: a failure means "no art",
// which is not worth the error line.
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

	// The bytes may not be here yet: a row can be drawn from a search result
	// before its art is fetched.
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

// ArtistAvatar returns a YouTube Music artist's avatar as an inline data URL,
// or "" when there is none. It is the settings preview's source: the presence
// itself only needs the URL, but the webview may not load the remote image, so
// the preview asks for the bytes the backend already fetched. The lookup is
// cached in memory and on disk, so repeated asks cost nothing.
func (s *PlayerService) ArtistAvatar(artistID string) string {
	artistID = strings.TrimSpace(artistID)
	if artistID == "" {
		return ""
	}

	return s.ytmProv.artistAvatarDataURL(s.ctx, artistID)
}

// SearchYTMSongs searches YouTube Music and returns the results a listener can
// act on: songs first, then the other kinds, each labelled. The engine is not
// involved; this is catalogue work, and it is the one call here that reaches
// the network.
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

	res, err := s.ytmProv.calls().search(s.ctx, query, "", false)
	if err != nil {
		return nil, err
	}
	results := ytmResults(res)

	// Cache the rows and their catalogue metadata, so a selected result has a
	// title and art to show before its stream is resolved. Every hit is cached,
	// including the kinds the palette cannot play: an album, artist or playlist
	// row still draws its cover, and the cover is served from here by id.
	for _, r := range results {
		s.ytm.put(ytmTrack{
			ID:           r.VideoID,
			Title:        r.Title,
			Artist:       r.Artist,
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

// InsertNextYTM queues a YouTube Music track to play after the current one,
// which is what Enter on a search result means. With a track already sounding
// the queue is spliced after it, so that track keeps playing; with nothing
// sounding there is no "next", so the insert also starts the track.
func (s *PlayerService) InsertNextYTM(videoID string) error {
	ref := ytmRef(videoID)
	if ref == ytmRefPrefix {
		return fmt.Errorf("ytm: no track id")
	}

	return s.command(func() error {
		snap := s.player.Snapshot()
		if snap.QueueIndex >= 0 && (snap.State == molo.Playing || snap.State == molo.Paused) {
			return s.player.InsertQueue(snap.QueueIndex+1, []string{ref})
		}

		return s.player.InsertQueueAndPlay(0, []string{ref})
	})
}

// QueueAndPlayYTM inserts a YouTube Music track after the current one (keeping
// the existing queue) and starts playing it immediately.
func (s *PlayerService) QueueAndPlayYTM(videoID string) error {
	ref := ytmRef(videoID)
	if ref == ytmRefPrefix {
		return fmt.Errorf("ytm: no track id")
	}

	return s.queueAndPlayRefs([]string{ref})
}

// AppendYTM adds a YouTube Music track to the end of the queue without starting
// it, which is what Shift+Enter on a search result means. A live track is left
// alone; an empty queue simply gains its first entry.
func (s *PlayerService) AppendYTM(videoID string) error {
	ref := ytmRef(videoID)
	if ref == ytmRefPrefix {
		return fmt.Errorf("ytm: no track id")
	}

	return s.command(func() error {
		return s.player.InsertQueue(len(s.player.Queue()), []string{ref})
	})
}

// PlayYTMNow replaces the queue with a single YouTube Music track and plays it
// immediately, skipping any currently sounding track.
func (s *PlayerService) PlayYTMNow(videoID string) error {
	ref := ytmRef(videoID)
	if ref == ytmRefPrefix {
		return fmt.Errorf("ytm: no track id")
	}
	s.autoMix.resetMix()

	return s.command(func() error { return s.player.PlayQueue([]string{ref}) })
}

// AddYTMPlaylist resolves a YouTube Music playlist, mix or album and adds its
// tracks to the queue in catalogue order. The input is the share URL a listener
// copies ("...?list=PL..." or "...?list=RD..."), a browse id, or a bare id. A
// mix is fetched from the watch-next queue, a playlist and an album from the
// browse endpoint, and both arrive as the same list. The catalogue metadata of
// every track is cached as it is resolved, so a queue row shows its real title
// and art before anything is played; the queue itself holds only "ytm:<videoId>"
// references, which is all the engine ever sees.
//
// When the queue is empty the playlist starts playing; an existing queue is
// appended to, leaving the current track alone, which is the same rule Add files
// and Add folder follow.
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

	refs := make([]string, 0, len(results))
	for _, r := range results {
		// Cache the catalogue copy under the same reference the queue will
		// carry, so queueRows describes each row without a second lookup.
		s.ytm.put(ytmTrack{
			ID:           r.VideoID,
			Title:        r.Title,
			Artist:       r.Artist,
			Album:        r.Album,
			DurationMs:   r.DurationMs,
			ThumbnailURL: r.Thumbnail,
			ArtistID:     r.ArtistID,
			MediaKind:    r.mediaKind,
		})
		refs = append(refs, ytmRef(r.VideoID))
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

// Options is the static chooser data the UI reads once, because neither list
// changes at runtime.
func (s *PlayerService) Options() Options {
	return Options{
		Codecs:   codecOptions(),
		Backends: backendOptions(),
		Effects:  s.player.EffectKinds(),
	}
}

// SpectrumSchema describes the visualizer controls; SpectrumConfig reports the
// values in force. The transform is display-only, so these never touch the
// engine.
func (s *PlayerService) SpectrumSchema() []spectrum.Param { return spectrum.Schema() }

func (s *PlayerService) SpectrumConfig() SpectrumConfig {
	s.spectrumMu.Lock()
	cfg := s.spectrumCfg
	enabled := s.spectrumEnabled
	s.spectrumMu.Unlock()

	return SpectrumConfig{Bars: cfg.Bars, MinHz: int(cfg.MinHz), MaxHz: int(cfg.MaxHz), FFT: cfg.FFT, Scale: cfg.Scale, Rate: cfg.Rate, Enabled: enabled}
}

// ConfigureSpectrum replaces the visualizer shape. The frame is rebuilt, so the
// range, the points and the transform size all take effect on the next tick.
// Enabled is not part of the shape: it only gates the pump, so it can be
// toggled without rebuilding the runner and losing the live window.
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
	// An off-list rate keeps the default: the slider only offers the stops, so
	// anything else is not a value the panel can produce.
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
	// DelayMs is not part of the payload: it is a persisted preference, so the
	// settings document is read here and every rebuild carries the current
	// value. A save of the document reconfigures the spectrum (see
	// applyAppSettingsLocked), so a new compensation applies on the spot, and
	// a caller echoing the shape payload back cannot erase it by sending zero
	// the field does not carry.
	next.DelayMs = s.visualizerDelayMs()

	s.spectrumMu.Lock()
	wasEnabled := s.spectrumEnabled
	// Rate only reschedules the tick, so it is zeroed out of the shape comparison.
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

// PreviewStart begins previewing the queued track at path, or replaces the
// current preview. It pauses the main track once for the session and resumes it
// when the session ends, so arrow navigation never flaps the main track.
//
// A YouTube Music reference is refused: the preview player is built with the
// built-in sources only (direct URLs and local files), not the YTM provider, so
// it could not open one and the failure would leave the main track paused for a
// session that never produced a sound.
func (s *PlayerService) PreviewStart(path string) error {
	if s.preview == nil {
		return fmt.Errorf("preview is not available")
	}
	if path == "" {
		return fmt.Errorf("preview needs a path")
	}
	if isYTMRef(path) {
		return fmt.Errorf("preview is for local tracks")
	}
	s.preview.play(path)

	return nil
}

// PreviewStop ends the preview and resumes the main track if the session had
// paused it. It is safe to call when no preview is running.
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
		return normalizePreviewConfig(PreviewConfig{})
	}

	return s.preview.config()
}

// SetPreviewConfig replaces the preview window settings. The values are
// normalized, so a UI can send what it has without clamping first.
func (s *PlayerService) SetPreviewConfig(cfg PreviewConfig) error {
	if s.preview == nil {
		return fmt.Errorf("preview is not available")
	}
	s.preview.configure(cfg)

	return nil
}

// LoadPaths adds the chosen files and folders to the queue. When nothing is
// queued yet it replaces the (empty) queue and starts the first track; when a
// queue already exists it appends, so adding a folder does not cut off or reset
// the track that is playing. A folder is expanded to its playable files,
// recursively and sorted, the same way the TUI reads a folder argument.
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

		// A queue already exists, so this is an "add": append without
		// disturbing the current track. Starting the new refs here would jump
		// away from the track the user is on, which is the bug this guards.
		return s.player.InsertQueue(len(existing), queue)
	})
}

// OpenFiles shows the native picker and loads what it returns. The dialog is
// owned by Go so the frontend does not need a file-system permission of its
// own.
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
		return nil // cancelled
	}

	return s.LoadPaths(files)
}

// OpenFolder shows the native folder picker and loads what is playable inside.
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
		return nil // cancelled
	}

	return s.LoadPaths([]string{dir})
}

// SetVolume sets the master gain in [0, 1].
func (s *PlayerService) SetVolume(v float64) error {
	if err := s.command(func() error {
		s.player.SetVolume(clamp01(v))

		return nil
	}); err != nil {
		return err
	}
	s.recordVolume(clamp01(v))

	return nil
}

// recordVolume keeps the last audible level for the state document. A zero is
// mute or a drag to silence, not a level worth restoring, so a restart after a
// muted quit lands on sound instead of silence.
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

// SessionState reads the session state document: the last audible volume and
// the sidebar's width. The frontend reads it once at startup; the values are
// normalized, so a service that has not loaded yet answers the defaults rather
// than zeros.
func (s *PlayerService) SessionState() SessionState {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	return normalizeSessionState(s.state)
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

// stateSaveDelay is the debounce window: the last change in a burst writes the
// document once, half a second after the burst ends.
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
	snapshot := s.state
	if len(s.state.Pins) > 0 {
		snapshot.Pins = append([]Pin(nil), s.state.Pins...)
	}
	s.stateMu.Unlock()

	if err := saveSessionState(snapshot); err != nil {
		s.logger().Warn("state: could not write", "error", err)
	}
}

// TogglePause flips between playing and paused. With nothing playing it starts
// the current queue row, which is what a single play button means.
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

// RemoveQueue drops one entry from the engine queue.
func (s *PlayerService) RemoveQueue(index int) error {
	s.autoMix.clearPendingEOF()
	return s.command(func() error { return s.player.RemoveQueue(index) })
}

// ClearQueue clears both the engine queue and staged Up Next recommendations.
func (s *PlayerService) ClearQueue() error {
	s.autoMix.resetMix()
	return s.command(func() error { return s.player.ClearQueue() })
}

// SetShuffle turns baked shuffle on or off. On, the queue is reordered once and
// advances follow that order; off restores the order the shuffle was taken from.
func (s *PlayerService) SetShuffle(on bool) error {
	return s.command(func() error { return s.player.SetShuffle(on) })
}

// SetRepeat replaces the engine's repeat mode. The three strings are the same
// union the snapshot publishes; anything else is rejected instead of silently
// mapped to off, because the caller is a UI and a typo there must surface on the
// error line rather than play the wrong mode.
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

// repeatFromName maps the three UI strings to the engine enum. The two
// directions live here together so a new mode is added in one place.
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

// SeekTo repositions the current track. Milliseconds keep the bound signature
// plain; the facade takes a time.Duration. It is named SeekTo rather than Seek
// because Seek(int64) error is the io.Seeker shape by signature but not in
// meaning, and a method that almost satisfies an interface should not look like
// it does.
func (s *PlayerService) SeekTo(ms int64) error {
	if ms < 0 {
		ms = 0
	}

	return s.command(func() error { return s.player.Seek(time.Duration(ms) * time.Millisecond) })
}

// SetCodec changes the decoder preference. An empty name means automatic. Per
// the facade, this applies to the next track: SwapDecoder on a live track
// reopens it in place, which the UI confirms with the Swapped event.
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

// QueueRow is one entry in the bound queue view. Title, Artist and Album are
// the tags the tag index resolved for the track; they are empty until the
// resolver lands, and the palette falls back to Name when they are. They are
// on the row rather than behind a second call so the search reads one payload.
// CoverID identifies the track's embedded art; the palette fetches the bytes
// through QueueCover only for the rows on screen.
type QueueRow struct {
	Index   int    `json:"index"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Album   string `json:"album"`
	CoverID string `json:"coverId"`
	Active  bool   `json:"active"`
}

// Snapshot is the whole visible player state in one value, so the frontend has
// a single subscription and a single source of truth.
type Snapshot struct {
	State  string `json:"state"`
	Path   string `json:"path"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// ArtistID is the current remote track's first artist browse id, or "" for
	// a local file. The settings preview uses it to fetch the avatar that the
	// Discord presence shows as its small image.
	ArtistID string `json:"artistId"`
	// CoverID identifies the current artwork; the UI fetches the bytes through
	// Cover(id). It is empty when the track has no art, which is the signal to
	// fall back to the placeholder.
	CoverID string `json:"coverId"`
	// CoverMime is the artwork type the source declared. The shipped UI reads
	// the type from the data URL instead; this is here for a UI that wants the
	// source format, or that renders the bytes itself.
	CoverMime string     `json:"coverMime"`
	Codec     string     `json:"codec"`
	Container string     `json:"container"`
	Position  int64      `json:"position"` // milliseconds
	Duration  int64      `json:"duration"` // milliseconds
	Volume    float64    `json:"volume"`
	Queue     []QueueRow `json:"queue"`
	QueueIdx  int        `json:"queueIdx"`
	// Shuffled reports whether baked shuffle is in force, so the toggle can draw
	// its pressed state from the engine rather than from a local guess.
	Shuffled bool `json:"shuffled"`
	// Repeat is the engine's repeat mode as "off", "all" or "one". A string,
	// not an int: it is self-describing on the wire and matches how the MPRIS
	// loop names are spelled, whereas an int would be an opaque enum the UI
	// would have to decode.
	Repeat  string `json:"repeat"`
	Decoder string `json:"decoder"`
	// DecoderPref is the saved decoder preference, which is what the chooser
	// selects. Decoder is the effective decoder for the current track, which is
	// more specific and would not match any option value.
	DecoderPref string `json:"decoderPref"`
	Backend     string `json:"backend"`
	SampleRate  int    `json:"sampleRate"`
	Channels    int    `json:"channels"`
	Error       string `json:"error"`
	// Preview is the palette's audition state, so the palette can draw the
	// previewing row and its progress from the same payload as everything else.
	Preview PreviewState `json:"preview"`

	// UpNext holds staged Auto Mix suggestions that remain outside the queue
	// until playback exhausts the real queue or the user selects one.
	UpNext          []QueueRow `json:"upNext"`
	AutoMixDisabled bool       `json:"autoMixDisabled"`
	AutoMixLoading  bool       `json:"autoMixLoading"`
	HasVideo        bool       `json:"hasVideo"`
}

// PlaybackSnapshot carries the non-queue fields emitted at 4 Hz.
type PlaybackSnapshot struct {
	State           string       `json:"state"`
	Path            string       `json:"path"`
	Title           string       `json:"title"`
	Artist          string       `json:"artist"`
	Album           string       `json:"album"`
	ArtistID        string       `json:"artistId"`
	CoverID         string       `json:"coverId"`
	CoverMime       string       `json:"coverMime"`
	Codec           string       `json:"codec"`
	Container       string       `json:"container"`
	Position        int64        `json:"position"`
	Duration        int64        `json:"duration"`
	Volume          float64      `json:"volume"`
	QueueIdx        int          `json:"queueIdx"`
	Shuffled        bool         `json:"shuffled"`
	Repeat          string       `json:"repeat"`
	Decoder         string       `json:"decoder"`
	DecoderPref     string       `json:"decoderPref"`
	Backend         string       `json:"backend"`
	SampleRate      int          `json:"sampleRate"`
	Channels        int          `json:"channels"`
	Error           string       `json:"error"`
	Preview         PreviewState `json:"preview"`
	AutoMixDisabled bool         `json:"autoMixDisabled"`
	AutoMixLoading  bool         `json:"autoMixLoading"`
	HasVideo        bool         `json:"hasVideo"`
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

// CodecOption is one decoder choice. Auto is offered as its own row rather than
// hidden, because an empty preference is a real choice the engine understands.
type CodecOption struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// SpectrumConfig is the visualizer shape the UI edits. It is a full read and
// write payload: the frontend always echoes every field back, so a zero value
// is a real value (Enabled false disables the pump) rather than "unset".
type SpectrumConfig struct {
	Bars  int `json:"bars"`
	MinHz int `json:"minHz"`
	MaxHz int `json:"maxHz"`
	// FFT is the transform length. Zero means the shipped default, because no
	// transform can be zero wide.
	FFT int `json:"fft"`
	// Scale is "dynamic" (follow the recent peak) or "fixed" (a pinned
	// -100..0 dBFS window). Empty means dynamic, so a caller that predates the
	// field keeps the dynamic default.
	Scale string `json:"scale"`
	// Rate is the pump's pace in frames per second. Zero means the shipped
	// default, like FFT: a pump cannot tick zero times a second.
	Rate int `json:"rate"`
	// Enabled gates the analysis pump. Off, the tick still fires but the
	// transform is skipped, so a hidden visualizer costs no CPU. The service
	// starts enabled.
	Enabled bool `json:"enabled"`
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

// expand resolves files and folders to a queue of playable paths, deduplicated
// with folders expanded recursively. It mirrors the TUI's argument handling so
// both front ends accept the same input.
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

// emit publishes one event. It is safe to call from any goroutine, and inert
// before the application exists, which makes it safe from a startup path.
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
		State:           snap.State,
		Path:            snap.Path,
		Title:           snap.Title,
		Artist:          snap.Artist,
		Album:           snap.Album,
		ArtistID:        snap.ArtistID,
		CoverID:         snap.CoverID,
		CoverMime:       snap.CoverMime,
		Codec:           snap.Codec,
		Container:       snap.Container,
		Position:        snap.Position,
		Duration:        snap.Duration,
		Volume:          snap.Volume,
		QueueIdx:        snap.QueueIdx,
		Shuffled:        snap.Shuffled,
		Repeat:          snap.Repeat,
		Decoder:         snap.Decoder,
		DecoderPref:     snap.DecoderPref,
		Backend:         snap.Backend,
		SampleRate:      snap.SampleRate,
		Channels:        snap.Channels,
		Error:           snap.Error,
		Preview:         snap.Preview,
		AutoMixDisabled: snap.AutoMixDisabled,
		AutoMixLoading:  snap.AutoMixLoading,
		HasVideo:        snap.HasVideo,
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

func queueRowsEqual(a, b []QueueRow) bool {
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
	pbChanged := !s.hasEmitted || s.lastPlayback != pb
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

// stateName maps the sealed state to the lowercase string the frontend switches
// on, so the UI never depends on the engine's numeric ordering.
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

// queueRows builds the bound queue view, marking the current row and attaching
// the tags the index has resolved so far. A remote reference has no file, so
// its row is described from the catalogue metadata the YouTube Music index
// holds; without that, the row would show the raw "ytm:..." reference.
func (s *PlayerService) queueRows(paths []string, active int) []QueueRow {
	rows := make([]QueueRow, len(paths))
	for i, p := range paths {
		if isYTMRef(p) {
			if _, ok := s.ytm.lookup(p); !ok {
				if cat, found := s.catalogYTMTrack(p); found {
					s.ytm.put(cat)
				}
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

	return rows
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

// ytmQueueRow describes one remote row from the catalogue index. Name stays
// empty until the catalogue answers, so a row the index has not seen reads as
// unnamed rather than showing its "ytm:..." identifier as a title.
func ytmQueueRow(i int, ref string, active int, index *ytmIndex) QueueRow {
	t, _ := index.lookup(ref)

	return QueueRow{
		Index:   i,
		Path:    ref,
		Name:    t.Title,
		Title:   t.Title,
		Artist:  t.Artist,
		Album:   t.Album,
		CoverID: t.coverID(),
		Active:  i == active,
	}
}

// codecOptions lists the decoder choices, Auto first. The label folds the
// registry family into the friendly name the way the TUI does, so "opus-pion"
// reads "Opus Portable" rather than a bare registry key.
func codecOptions() []CodecOption {
	codecs := molo.Codecs()
	out := make([]CodecOption, 0, len(codecs)+1)
	out = append(out, CodecOption{Name: "", Label: "Auto"})
	for _, c := range codecs {
		out = append(out, CodecOption{Name: c.Name, Label: codecLabel(c)})
	}

	return out
}

// backendOptions lists the playback backends with Auto first. It uses the
// user-facing list, so a dev-only sink such as "fake" never appears in the
// Output dropdown even though the engine can still open it by name.
func backendOptions() []string {
	return append([]string{""}, molo.UserBackends()...)
}

// collectDir walks root for playable files, sorted so the queue is
// deterministic. An unreadable subtree is skipped rather than fatal: a
// permission-denied folder should not lose the rest of the album.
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

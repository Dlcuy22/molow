package backend

import (
	"encoding/base64"
	"image"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/overlay"
)

const (
	overlayCoverEdge = 128
	overlayBandFloor = 0.18
	overlayBandKeep  = 3.0 / 4.0
)

type overlayCoverRequest struct {
	id      string
	path    string
	current bool
	retry   bool
}

// overlayState owns the overlay controller and the cover cache backing it.
type overlayState struct {
	active atomic.Bool
	ctrl   atomic.Pointer[overlay.Controller]

	mu      sync.Mutex
	last    overlay.Model
	hasLast bool
	covers  map[string]image.Image
	pending map[string]bool
}

func (s *PlayerService) OverlaySupported() bool {
	return overlay.Supported() && !isServerBuild
}

func (s *PlayerService) overlayEnabledSetting() bool {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.General.OverlayEnabled
}

func (s *PlayerService) overlayOpacitySetting() int {
	s.appSettingsMu.Lock()
	defer s.appSettingsMu.Unlock()

	return s.appSettings.General.OverlayOpacity
}

func (s *PlayerService) initOverlay() {
	if !s.OverlaySupported() || s.overlay.ctrl.Load() != nil {
		return
	}
	ctrl := overlay.NewController(func() { s.toggleOverlay() })
	if err := ctrl.Start(); err != nil {
		s.logger().Warn("overlay: start failed", "error", err)
		return
	}
	s.overlay.mu.Lock()
	if s.overlay.covers == nil {
		s.overlay.covers = make(map[string]image.Image)
	}
	if s.overlay.pending == nil {
		s.overlay.pending = make(map[string]bool)
	}
	s.overlay.mu.Unlock()
	s.overlay.ctrl.Store(ctrl)
	if s.overlayEnabledSetting() {
		s.applyOverlayEnabled(true)
	}
}

func (s *PlayerService) stopOverlay() {
	s.overlay.active.Store(false)
	ctrl := s.overlay.ctrl.Swap(nil)
	if ctrl != nil {
		ctrl.Close()
	}
	s.overlay.mu.Lock()
	s.overlay.covers = nil
	s.overlay.pending = nil
	s.overlay.hasLast = false
	s.overlay.mu.Unlock()
}

// applyOverlayEnabled reflects the persisted overlay switch onto the native
// controller. Non-Windows builds and server mode have nothing to reflect.
func (s *PlayerService) applyOverlayEnabled(enabled bool) {
	if !s.OverlaySupported() {
		return
	}
	ctrl := s.overlay.ctrl.Load()
	if ctrl == nil {
		if !enabled {
			return
		}
		s.initOverlay()
		ctrl = s.overlay.ctrl.Load()
		if ctrl == nil {
			return
		}
	}
	if s.overlay.active.Load() == enabled {
		return
	}
	s.overlay.active.Store(enabled)
	ctrl.SetEnabled(enabled)
	s.overlay.mu.Lock()
	s.overlay.hasLast = false
	s.overlay.mu.Unlock()
	if enabled && s.player != nil {
		s.syncOverlay(s.Snapshot())
	}
	s.syncTrayOverlayItem(enabled)
}

// applyOverlayOpacity updates the card opacity in place. The controller thread
// receives a new model and repaints the same layered window; nothing is respawned.
func (s *PlayerService) applyOverlayOpacity(opacity int) {
	if !s.OverlaySupported() || !s.overlay.active.Load() {
		return
	}
	ctrl := s.overlay.ctrl.Load()
	if ctrl == nil {
		return
	}
	s.overlay.mu.Lock()
	if !s.overlay.hasLast || s.overlay.last.Opacity == opacity {
		s.overlay.mu.Unlock()
		return
	}
	s.overlay.last.Opacity = opacity
	ctrl.SetModel(s.overlay.last)
	s.overlay.mu.Unlock()
}

func (s *PlayerService) toggleOverlay() {
	select {
	case <-s.closing:
		return
	default:
	}
	s.appSettingsMu.Lock()
	next := s.appSettings
	s.appSettingsMu.Unlock()
	next.General.OverlayEnabled = !next.General.OverlayEnabled
	if _, err := s.SetAppSettings(next); err != nil {
		s.logger().Warn("overlay: toggle failed", "error", err)
	}
}

func overlayTracksEqual(a, b overlay.Model) bool {
	return a.Current == b.Current && a.Next == b.Next && a.HasNext == b.HasNext && a.Playing == b.Playing && a.Opacity == b.Opacity
}

func (s *PlayerService) overlayModel(snap Snapshot) (overlay.Model, string, string) {
	m := overlay.Model{Playing: snap.State == "playing", Opacity: s.overlayOpacitySetting()}
	if snap.Title != "" || snap.Artist != "" {
		m.Current = overlay.Track{Title: snap.Title, Artist: snap.Artist, CoverID: snap.CoverID}
	}
	nextPath := ""
	var next *QueueRow
	if len(snap.Queue) > 0 && snap.QueueIdx >= 0 && snap.QueueIdx < len(snap.Queue) {
		switch {
		case snap.Repeat == "one":
			next = &snap.Queue[snap.QueueIdx]
		case snap.QueueIdx+1 < len(snap.Queue):
			next = &snap.Queue[snap.QueueIdx+1]
		case snap.Repeat == "all":
			next = &snap.Queue[0]
		case !snap.AutoMixDisabled && len(snap.UpNext) > 0:
			next = &snap.UpNext[0]
		}
	} else if !snap.AutoMixDisabled && len(snap.UpNext) > 0 {
		next = &snap.UpNext[0]
	}
	if next != nil {
		title := next.Title
		if title == "" {
			title = next.Name
		}
		m.Next = overlay.Track{Title: title, Artist: next.Artist, CoverID: next.CoverID}
		m.HasNext = title != "" || next.Artist != ""
		if m.HasNext {
			nextPath = next.Path
		}
	}
	return m, snap.Path, nextPath
}

// syncOverlay pushes track changes to the overlay. Band frames travel through
// pushOverlayBands instead so this path stays out of the 60 Hz pump.
func (s *PlayerService) syncOverlay(snap Snapshot) {
	ctrl := s.overlay.ctrl.Load()
	if ctrl == nil || !s.overlay.active.Load() {
		return
	}
	m, curPath, nextPath := s.overlayModel(snap)

	var requests []overlayCoverRequest
	s.overlay.mu.Lock()
	if s.overlay.covers == nil {
		s.overlay.covers = make(map[string]image.Image)
	}
	if s.overlay.pending == nil {
		s.overlay.pending = make(map[string]bool)
	}
	if s.overlay.hasLast && overlayTracksEqual(s.overlay.last, m) {
		s.overlay.mu.Unlock()
		return
	}
	s.overlay.last = m
	s.overlay.hasLast = true

	refs := make(map[string]struct{}, 2)
	addRef := func(t overlay.Track) {
		if t.CoverID != "" {
			refs[t.CoverID] = struct{}{}
		}
	}
	addRef(m.Current)
	if m.HasNext {
		addRef(m.Next)
	}
	for id := range s.overlay.covers {
		if _, ok := refs[id]; !ok {
			delete(s.overlay.covers, id)
		}
	}

	request := func(t overlay.Track, path string, current bool) {
		if t.CoverID == "" {
			return
		}
		if _, ok := s.overlay.covers[t.CoverID]; ok {
			return
		}
		if s.overlay.pending[t.CoverID] {
			return
		}
		s.overlay.pending[t.CoverID] = true
		requests = append(requests, overlayCoverRequest{id: t.CoverID, path: path, current: current})
	}
	request(m.Current, curPath, true)
	if m.HasNext {
		request(m.Next, nextPath, false)
	}
	// Post under the lock so two pumps racing on a track change cannot deliver
	// an older model after a newer one.
	ctrl.SetModel(m)
	s.overlay.mu.Unlock()

	for _, req := range requests {
		go s.loadOverlayCover(req)
	}
}

func (s *PlayerService) loadOverlayCover(req overlayCoverRequest) {
	img, ok := s.overlayCoverImage(req)
	if !ok {
		img = nil
	}

	s.overlay.mu.Lock()
	stillRef := s.overlay.hasLast &&
		((s.overlay.last.Current.CoverID == req.id) ||
			(s.overlay.last.HasNext && s.overlay.last.Next.CoverID == req.id))
	if !ok && stillRef && !req.retry && s.overlay.ctrl.Load() != nil {
		// Artwork can be one metadata fetch or index write behind playback;
		// keep the pending slot and try once more before settling on a placeholder.
		req.retry = true
		s.overlay.mu.Unlock()
		time.AfterFunc(1500*time.Millisecond, func() { s.loadOverlayCover(req) })
		return
	}
	delete(s.overlay.pending, req.id)
	if stillRef && img != nil {
		if s.overlay.covers == nil {
			s.overlay.covers = make(map[string]image.Image)
		}
		s.overlay.covers[req.id] = img
	}
	s.overlay.mu.Unlock()

	ctrl := s.overlay.ctrl.Load()
	if ctrl != nil && stillRef && img != nil {
		ctrl.SetCover(req.id, img)
	}
}

func (s *PlayerService) overlayCoverImage(req overlayCoverRequest) (image.Image, bool) {
	if req.id == "" {
		return nil, false
	}
	if s.art != nil {
		if data, _, ok := s.art.ThumbBytes(req.id, overlayCoverEdge); ok {
			if img, err := artwork.Decode(data); err == nil {
				return img, true
			}
		}
	}

	// Load ephemeral YTM art through the in-memory search thumbnail LRU so
	// unviewed queue/Up Next covers render on the overlay without bloating disk.
	if isYTMRef(req.path) && s.ytmProv != nil && s.ytm != nil {
		if data, _, ok := s.ytmSearchCoverBytes(s.ctx, req.path, overlayCoverEdge); ok {
			if img, err := artwork.Decode(data); err == nil {
				return img, true
			}
		}
	}

	if s.art == nil {
		return nil, false
	}

	var url string
	if req.current {
		url = s.Cover(req.id)
	} else if req.path != "" {
		url = s.QueueCover(req.path)
	}
	if url == "" {
		return nil, false
	}
	raw, ok := decodeDataURL(url)
	if !ok {
		return nil, false
	}
	if _, err := s.art.Put(raw); err == nil {
		if data, _, ok := s.art.ThumbBytes(req.id, overlayCoverEdge); ok {
			if img, err := artwork.Decode(data); err == nil {
				return img, true
			}
		}
	}
	if img, err := artwork.Decode(raw); err == nil {
		return img, true
	}
	return nil, false
}

func decodeDataURL(url string) ([]byte, bool) {
	i := strings.IndexByte(url, ',')
	if i < 0 {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(url[i+1:])
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}

// pushOverlayBands reduces the spectrum frame to the six bars shown by the overlay.
func (s *PlayerService) pushOverlayBands(bands []float64) {
	ctrl := s.overlay.ctrl.Load()
	if ctrl == nil || !s.overlay.active.Load() {
		return
	}
	ctrl.SetBands(overlayBands(bands))
}

// overlayBands mirrors the queue CoverBars bucketSpectrum math so the HUD and
// the in-app bars move together: drop the top quarter of the spectrum, blend
// each bucket's average and peak, and keep the same visible floor.
func overlayBands(src []float64) [overlay.Bands]float64 {
	out := [overlay.Bands]float64{}
	for i := range out {
		out[i] = overlayBandFloor
	}
	n := len(src)
	if n == 0 {
		return out
	}
	usable := min(n, max(overlay.Bands, int(float64(n)*overlayBandKeep)))
	for i := range overlay.Bands {
		start := i * usable / overlay.Bands
		end := max(start+1, (i+1)*usable/overlay.Bands)
		if end > usable {
			end = usable
		}
		if end <= start {
			continue
		}
		sum := 0.0
		peak := 0.0
		for _, v := range src[start:end] {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				v = 0
			}
			sum += v
			if v > peak {
				peak = v
			}
		}
		avg := sum / float64(end-start)
		blended := 0.6*avg + 0.4*peak
		if blended < overlayBandFloor {
			blended = overlayBandFloor
		} else if blended > 1 {
			blended = 1
		}
		out[i] = blended
	}
	return out
}

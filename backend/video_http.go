package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	ytm "github.com/dlcuy22/ytm-go"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	videoRoutePrefix = "/video/"
	videoCacheLimit  = 64
	videoExpiryGrace = 30 * time.Second
	// videoChunkBytes caps each upstream googlevideo Range request so the server
	// stays in its initial full-speed burst (~13 Mbps) instead of throttling an
	// open-ended bytes=0- connection down to ~1.5 Mbps.
	videoChunkBytes int64 = 2 * 1024 * 1024
)

type videoCacheKey struct {
	videoID   string
	maxHeight int
}

type videoResolveCall struct {
	done chan struct{}
	vf   ytm.VideoFormat
	err  error
}

type videoFormatCache struct {
	mu             sync.Mutex
	entries        map[videoCacheKey]ytm.VideoFormat
	order          []videoCacheKey
	inflight       map[videoCacheKey]*videoResolveCall
	squareVerified map[string]struct{}
}

func newVideoFormatCache() *videoFormatCache {
	return &videoFormatCache{
		entries:        make(map[videoCacheKey]ytm.VideoFormat),
		inflight:       make(map[videoCacheKey]*videoResolveCall),
		squareVerified: make(map[string]struct{}),
	}
}

func (c *videoFormatCache) isSquareVerified(videoID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.squareVerified[videoID]
	return ok
}

func (c *videoFormatCache) markSquareVerified(videoID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.squareVerified) > 512 {
		clear(c.squareVerified)
	}
	if c.squareVerified == nil {
		c.squareVerified = make(map[string]struct{})
	}
	c.squareVerified[videoID] = struct{}{}
}

func (c *videoFormatCache) get(key videoCacheKey, now time.Time) (ytm.VideoFormat, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	vf, ok := c.entries[key]
	if !ok {
		return ytm.VideoFormat{}, false
	}
	if vf.Expired(now.Add(videoExpiryGrace)) {
		delete(c.entries, key)
		return ytm.VideoFormat{}, false
	}
	return vf, true
}

func (c *videoFormatCache) put(key videoCacheKey, vf ytm.VideoFormat) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.entries[key]; !exists {
		if len(c.order) >= videoCacheLimit {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.entries, oldest)
		}
		c.order = append(c.order, key)
	}
	c.entries[key] = vf
}

func (c *videoFormatCache) delete(key videoCacheKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (s *PlayerService) videoCacheStore() *videoFormatCache {
	s.videoCacheMu.Lock()
	defer s.videoCacheMu.Unlock()
	if s.videoCache == nil {
		s.videoCache = newVideoFormatCache()
	}
	return s.videoCache
}

// assetMiddleware chains the /video/ and /art/ HTTP handlers ahead of Wails'
// static asset server.
func (s *PlayerService) assetMiddleware() application.Middleware {
	artMW := s.artworkMiddleware()
	videoMW := s.videoMiddleware()
	return func(next http.Handler) http.Handler {
		return videoMW(artMW(next))
	}
}

// videoMiddleware intercepts /video/ requests so HTML5 <video> elements can
// stream and seek YouTube video renditions via same-origin HTTP range requests.
func (s *PlayerService) videoMiddleware() application.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, videoRoutePrefix) {
				next.ServeHTTP(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
				return
			}
			s.serveVideo(w, r)
		})
	}
}

func videoMaxHeight(quality string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "off":
		return 0, false
	case "360p":
		return 360, true
	case "480p", "":
		return 480, true
	case "720p":
		return 720, true
	case "1080p":
		return 1080, true
	default:
		return 480, true
	}
}

// VideoBaseURL returns the base URL of the local HTTP video proxy when the
// webview cannot stream media over its custom asset scheme (Linux WebKitGTK),
// or an empty string when relative /video/ URLs work directly.
func (s *PlayerService) VideoBaseURL() string {
	return s.videoProxyBaseURL()
}

func (s *PlayerService) serveVideo(w http.ResponseWriter, r *http.Request) {
	s.serveVideoWithCap(w, r, true)
}

func (s *PlayerService) serveVideoWithCap(w http.ResponseWriter, r *http.Request, capOpenEnded bool) {
	rawRef := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, videoRoutePrefix))
	if rawRef == "" || strings.ContainsAny(rawRef, `/\`) {
		http.NotFound(w, r)
		return
	}

	quality := r.URL.Query().Get("q")
	if quality == "" {
		quality = s.AppSettings().Playback.VideoQuality
	}
	maxHeight, enabled := videoMaxHeight(quality)
	if !enabled {
		http.NotFound(w, r)
		return
	}

	videoID := ytmID(rawRef)
	if videoID == "" {
		// Allow a bare YouTube video ID for convenience, but ignore local paths.
		if strings.Contains(rawRef, ":") {
			http.NotFound(w, r)
			return
		}
		videoID = ytm.CleanSongID(rawRef)
	}
	if videoID == "" || s.ytmProv == nil {
		http.NotFound(w, r)
		return
	}

	ref := rawRef
	if !isYTMRef(ref) {
		ref = ytmRef(videoID)
	}

	vf, err := s.resolveVideoFormat(r.Context(), ref, videoID, maxHeight)
	if err != nil {
		s.logger().Info("video: unavailable", "videoID", videoID, "maxHeight", maxHeight, "error", err)
		if errors.Is(err, ytm.ErrStreamNotFound) || errors.Is(err, ytm.ErrContentNotAvailable) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}

	if err := s.proxyVideoRange(w, r, ref, videoID, maxHeight, vf, capOpenEnded); err != nil {
		if r.Context().Err() == nil {
			s.logger().Info("video: proxy failed", "videoID", videoID, "error", err)
		}
	}
}

func (s *PlayerService) resolveVideoFormat(ctx context.Context, ref, videoID string, maxHeight int) (ytm.VideoFormat, error) {
	mediaKind := s.ytmProv.cachedMediaKind(ref)
	if mediaKind == ytmMediaSong {
		return ytm.VideoFormat{}, ytm.ErrStreamNotFound
	}
	cache := s.videoCacheStore()
	key := videoCacheKey{videoID: videoID, maxHeight: maxHeight}
	if vf, ok := cache.get(key, time.Now()); ok {
		return vf, nil
	}

	cache.mu.Lock()
	if call, ok := cache.inflight[key]; ok {
		cache.mu.Unlock()
		select {
		case <-call.done:
			return call.vf, call.err
		case <-ctx.Done():
			return ytm.VideoFormat{}, ctx.Err()
		}
	}
	call := &videoResolveCall{done: make(chan struct{})}
	cache.inflight[key] = call
	cache.mu.Unlock()

	defer func() {
		cache.mu.Lock()
		delete(cache.inflight, key)
		close(call.done)
		cache.mu.Unlock()
	}()

	if mediaKind == ytmMediaUnknown && s.ytmProv.hasMediaKindResolver() {
		mediaKind = s.ytmProv.resolveTrackMediaKind(ctx, ref)
	}
	if mediaKind == ytmMediaSong {
		call.err = ytm.ErrStreamNotFound
		return ytm.VideoFormat{}, ytm.ErrStreamNotFound
	}

	calls, err := s.ytmProv.callsFor(ref)
	if err != nil {
		call.err = err
		return ytm.VideoFormat{}, err
	}
	if calls.resolveVideo == nil {
		call.err = ytm.ErrStreamNotFound
		return ytm.VideoFormat{}, ytm.ErrStreamNotFound
	}

	preferredCodec := ytm.VideoCodecH264
	if runtime.GOOS == "linux" {
		// WebKitGTK's GStreamer pipeline handles WebM/VP9 (matroskademux) cleanly
		// for push-mode byte-range seeking and avoids qtdemux fMP4 seek hangs.
		preferredCodec = ytm.VideoCodecVP9
	}
	opts := ytm.StreamOptions{
		Video:      true,
		MaxHeight:  maxHeight,
		VideoCodec: preferredCodec,
	}
	streams, err := calls.resolveVideo(ctx, videoID, opts)
	if err != nil {
		call.err = err
		return ytm.VideoFormat{}, err
	}
	if onlySquareVideoFormats(streams.VideoFormats) {
		if mediaKind == ytmMediaUnknown {
			call.err = ytm.ErrStreamNotFound
			return ytm.VideoFormat{}, ytm.ErrStreamNotFound
		}
		if mediaKind == ytmMediaVideo && s.ytmProv.hasMediaKindResolver() && !cache.isSquareVerified(videoID) {
			verified := s.ytmProv.verifyTrackMediaKind(ctx, ref)
			if verified == ytmMediaSong {
				s.healTrackMediaKind(ref, ytmMediaSong)
				call.err = ytm.ErrStreamNotFound
				return ytm.VideoFormat{}, ytm.ErrStreamNotFound
			}
			if verified == ytmMediaVideo {
				cache.markSquareVerified(videoID)
			}
		}
	}
	vf, ok := pickVideoFormatForOS(streams.VideoFormats, maxHeight, runtime.GOOS)
	if !ok || vf.URL == "" {
		call.err = ytm.ErrStreamNotFound
		return ytm.VideoFormat{}, ytm.ErrStreamNotFound
	}

	s.logger().Info(
		"video: resolved",
		"videoID", videoID,
		"maxHeight", maxHeight,
		"itag", vf.Itag,
		"codec", vf.Codec,
		"size", fmt.Sprintf("%dx%d", vf.Width, vf.Height),
		"mime", vf.MimeType,
		"formats", len(streams.VideoFormats),
	)

	cache.put(key, vf)
	call.vf = vf
	return vf, nil
}

// onlySquareVideoFormats reports whether every sized rendition in formats is
// strictly square (e.g. YouTube's auto-generated album art track streams).
func onlySquareVideoFormats(formats []ytm.VideoFormat) bool {
	hasSized := false
	for _, f := range formats {
		if f.URL == "" || f.Width <= 0 || f.Height <= 0 {
			continue
		}
		hasSized = true
		if f.Width != f.Height {
			return false
		}
	}
	return hasSized
}

// pickVideoFormat selects the best playable rendition with an explicit codec
// fallback chain: H.264 (avc1) -> VP9 (vp9) -> AV1 (av01).
func pickVideoFormat(formats []ytm.VideoFormat, maxHeight int) (ytm.VideoFormat, bool) {
	return pickVideoFormatForOS(formats, maxHeight, "")
}

// pickVideoFormatForOS prefers WebM/VP9 on Linux where GStreamer's qtdemux
// cannot push-seek fragmented H.264 MP4 streams, and H.264 elsewhere.
func pickVideoFormatForOS(formats []ytm.VideoFormat, maxHeight int, goos string) (ytm.VideoFormat, bool) {
	pool := make([]ytm.VideoFormat, 0, len(formats))
	for _, f := range formats {
		if f.URL != "" {
			pool = append(pool, f)
		}
	}
	if len(pool) == 0 {
		return ytm.VideoFormat{}, false
	}

	if maxHeight > 0 {
		capped := make([]ytm.VideoFormat, 0, len(pool))
		for _, f := range pool {
			if f.Height > 0 && f.Height <= maxHeight {
				capped = append(capped, f)
			}
		}
		if len(capped) > 0 {
			pool = capped
		}
	}

	codecRank := func(codec string) int {
		c := strings.ToLower(codec)
		// h264 hwdec on webkit is just stupidly hard to work with.
		if goos == "linux" {
			switch c {
			case string(ytm.VideoCodecVP9), "vp09":
				return 0
			case string(ytm.VideoCodecH264), "h264":
				return 1
			case string(ytm.VideoCodecAV1):
				return 2
			default:
				return 3
			}
		}
		switch c {
		// for some reason on windows webview2, h264 hwdec is not a pain in the ass.
		case string(ytm.VideoCodecH264), "h264":
			return 0
		case string(ytm.VideoCodecVP9), "vp09":
			return 1
		case string(ytm.VideoCodecAV1):
			return 2
		default:
			return 3
		}
	}

	sort.SliceStable(pool, func(i, j int) bool {
		ri, rj := codecRank(pool[i].Codec), codecRank(pool[j].Codec)
		if ri != rj {
			return ri < rj
		}
		if pool[i].Height != pool[j].Height {
			return pool[i].Height > pool[j].Height
		}
		if pool[i].Fps != pool[j].Fps {
			return pool[i].Fps > pool[j].Fps
		}
		if pool[i].Bitrate != pool[j].Bitrate {
			return pool[i].Bitrate > pool[j].Bitrate
		}
		return pool[i].Itag < pool[j].Itag
	})

	return pool[0], true
}

func parseByteRange(hdr string, total int64) (start, end int64, isRange, openEnded, ok bool) {
	if hdr == "" {
		return 0, total - 1, false, true, true
	}
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, true, false, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if idx := strings.IndexByte(spec, ','); idx >= 0 {
		spec = strings.TrimSpace(spec[:idx])
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, true, false, false
	}
	left := strings.TrimSpace(spec[:dash])
	right := strings.TrimSpace(spec[dash+1:])

	if left == "" {
		suffix, err := strconv.ParseInt(right, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, true, false, false
		}
		if suffix >= total {
			return 0, total - 1, true, false, true
		}
		return total - suffix, total - 1, true, false, true
	}

	s, err := strconv.ParseInt(left, 10, 64)
	if err != nil || s < 0 || s >= total {
		return 0, 0, true, false, false
	}
	if right == "" {
		return s, total - 1, true, true, true
	}
	e, err := strconv.ParseInt(right, 10, 64)
	if err != nil || e < s {
		return 0, 0, true, false, false
	}
	if e >= total {
		e = total - 1
	}
	return s, e, true, false, true
}

func (s *PlayerService) proxyVideoRange(w http.ResponseWriter, r *http.Request, ref, videoID string, maxHeight int, vf ytm.VideoFormat, capOpenEnded bool) error {
	if vf.ContentLength > 0 {
		return s.proxyVideoChunkedWithCap(w, r, ref, videoID, maxHeight, vf, videoChunkBytes, capOpenEnded)
	}
	return s.proxyVideoSingle(w, r, ref, videoID, maxHeight, vf)
}

func (s *PlayerService) proxyVideoChunked(w http.ResponseWriter, r *http.Request, ref, videoID string, maxHeight int, vf ytm.VideoFormat, chunkSize int64) error {
	return s.proxyVideoChunkedWithCap(w, r, ref, videoID, maxHeight, vf, chunkSize, true)
}

func (s *PlayerService) proxyVideoChunkedWithCap(w http.ResponseWriter, r *http.Request, ref, videoID string, maxHeight int, vf ytm.VideoFormat, chunkSize int64, capOpenEnded bool) error {
	total := vf.ContentLength
	start, end, isRange, openEnded, ok := parseByteRange(r.Header.Get("Range"), total)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		http.Error(w, http.StatusText(http.StatusRequestedRangeNotSatisfiable), http.StatusRequestedRangeNotSatisfiable)
		return nil
	}
	// Cap open-ended GET responses to one chunk window so buffered webview
	// transports (such as Windows WebView2 WebResourceRequested) flush the
	// initial media window immediately instead of downloading the whole file.
	// Real streaming HTTP transports (such as Linux WebKitGTK's loopback proxy)
	// stream directly and expect the full length on open-ended responses.
	if capOpenEnded && openEnded && r.Method != http.MethodHead && chunkSize > 0 && end-start+1 > chunkSize {
		end = start + chunkSize - 1
		isRange = true
	}

	contentType := vf.MimeType
	if contentType == "" {
		contentType = "video/mp4"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	status := http.StatusOK
	if isRange {
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}

	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return nil
	}

	httpClient := s.ytmProv.http
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	flusher, _ := w.(http.Flusher)

	headerWritten := false
	for cur := start; cur <= end; {
		chunkEnd := cur + chunkSize - 1
		if chunkEnd > end {
			chunkEnd = end
		}

		var resp *http.Response
		for attempt := range len(ytmRefusedWaits) + 1 {
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, vf.URL, nil)
			if err != nil {
				if !headerWritten {
					http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
				}
				return err
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", cur, chunkEnd))

			resp, err = httpClient.Do(req)
			if err != nil {
				if !headerWritten && r.Context().Err() == nil {
					http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
				}
				return err
			}

			if resp.StatusCode == http.StatusForbidden && attempt < len(ytmRefusedWaits) && !headerWritten {
				resp.Body.Close()
				s.logger().Info("video: stream refused, refreshing url", "videoID", videoID, "maxHeight", maxHeight, "attempt", attempt+1)
				if werr := s.ytmProv.prepareRefusedVideoRetry(r.Context(), attempt); werr != nil {
					http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
					return werr
				}
				s.videoCacheStore().delete(videoCacheKey{videoID: videoID, maxHeight: maxHeight})
				if refreshed, rerr := s.resolveVideoFormat(r.Context(), ref, videoID, maxHeight); rerr == nil {
					vf = refreshed
					s.ytmProv.noteRefusedRecovered()
					continue
				}
				http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
				return errors.New("ytm: video url forbidden after refresh")
			}
			break
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			if resp.StatusCode == http.StatusForbidden {
				s.ytmProv.noteRefusedExhausted()
			}
			s.logger().Info("video: upstream status", "videoID", videoID, "status", resp.StatusCode, "range", fmt.Sprintf("bytes=%d-%d", cur, chunkEnd))
			resp.Body.Close()
			if !headerWritten {
				http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			}
			return fmt.Errorf("ytm: upstream video status %d", resp.StatusCode)
		}

		if !headerWritten {
			w.WriteHeader(status)
			headerWritten = true
		}

		n, err := io.Copy(w, resp.Body)
		resp.Body.Close()
		if flusher != nil {
			flusher.Flush()
		}
		cur += n
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}

	return nil
}

func (s *PlayerService) proxyVideoSingle(w http.ResponseWriter, r *http.Request, ref, videoID string, maxHeight int, vf ytm.VideoFormat) error {
	httpClient := s.ytmProv.http
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	for attempt := range len(ytmRefusedWaits) + 1 {
		req, err := http.NewRequestWithContext(r.Context(), r.Method, vf.URL, nil)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return err
		}

		// Always send a Range header upstream on GET so googlevideo does not
		// throttle the transfer to ~32 KiB/s.
		if rng := r.Header.Get("Range"); rng != "" {
			req.Header.Set("Range", rng)
		} else if r.Method == http.MethodGet {
			req.Header.Set("Range", "bytes=0-")
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			if r.Context().Err() != nil {
				return err
			}
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return err
		}

		if resp.StatusCode == http.StatusForbidden && attempt < len(ytmRefusedWaits) {
			resp.Body.Close()
			s.logger().Info("video: stream refused, refreshing url", "videoID", videoID, "maxHeight", maxHeight, "attempt", attempt+1)
			if werr := s.ytmProv.prepareRefusedVideoRetry(r.Context(), attempt); werr != nil {
				http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
				return werr
			}
			s.videoCacheStore().delete(videoCacheKey{videoID: videoID, maxHeight: maxHeight})
			if refreshed, rerr := s.resolveVideoFormat(r.Context(), ref, videoID, maxHeight); rerr == nil {
				vf = refreshed
				s.ytmProv.noteRefusedRecovered()
				continue
			}
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return errors.New("ytm: video url forbidden after refresh")
		}
		if resp.StatusCode >= http.StatusBadRequest {
			if resp.StatusCode == http.StatusForbidden {
				s.ytmProv.noteRefusedExhausted()
			}
			s.logger().Info("video: upstream status", "videoID", videoID, "status", resp.StatusCode, "range", req.Header.Get("Range"))
		}

		defer resp.Body.Close()

		contentType := resp.Header.Get("Content-Type")
		if contentType == "" {
			contentType = vf.MimeType
		}
		if contentType == "" {
			contentType = "video/mp4"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "private, max-age=60")
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			w.Header().Set("Content-Length", cl)
		}
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			w.Header().Set("Content-Range", cr)
		}

		w.WriteHeader(resp.StatusCode)
		if r.Method == http.MethodHead {
			return nil
		}
		_, err = io.Copy(w, resp.Body)
		return err
	}

	return nil
}

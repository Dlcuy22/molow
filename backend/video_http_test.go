package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"

	ytm "github.com/dlcuy22/ytm-go"
)

func TestVideoHTTPProxy(t *testing.T) {
	const payload = "0123456789abcdef"

	var lastRange atomic.Value
	var reqCount atomic.Int32
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		lastRange.Store(r.Header.Get("Range"))
		if n == 1 && r.URL.Query().Get("stale") == "1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		if r.Header.Get("Range") == "bytes=4-7" {
			w.Header().Set("Content-Range", "bytes 4-7/16")
			w.Header().Set("Content-Length", "4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(payload[4:8]))
			return
		}
		w.Header().Set("Content-Range", "bytes 0-15/16")
		w.Header().Set("Content-Length", "16")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte(payload))
	}))
	defer mediaSrv.Close()

	var resolveCalls atomic.Int32
	var gotOpts ytm.StreamOptions
	svc := &PlayerService{
		ytmProv: &ytmProvider{
			http: mediaSrv.Client(),
			resolveVideo: func(_ context.Context, songID string, opts ytm.StreamOptions) (*ytm.Streams, error) {
				gotOpts = opts
				n := resolveCalls.Add(1)
				u := mediaSrv.URL + "/stream?stale=1"
				if n > 1 {
					u = mediaSrv.URL + "/stream"
				}
				return &ytm.Streams{
					VideoID: songID,
					VideoFormats: []ytm.VideoFormat{{
						Itag:     135,
						MimeType: `video/mp4; codecs="avc1.4d401e"`,
						Codec:    "avc1",
						Width:    854,
						Height:   480,
						URL:      u,
					}},
				}, nil
			},
		},
	}
	handler := svc.assetMiddleware()(http.NotFoundHandler())

	// 1. Cold request without Range: refreshes past initial 403 and sends bytes=0-.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video/ytm:BFSmN6fQ_04?q=480p", nil))
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rec.Code)
	}
	if rec.Body.String() != payload {
		t.Fatalf("body = %q, want %q", rec.Body.String(), payload)
	}
	if got := lastRange.Load(); got != "bytes=0-" {
		t.Fatalf("upstream Range = %v, want bytes=0-", got)
	}
	wantCodec := ytm.VideoCodecH264
	if runtime.GOOS == "linux" {
		wantCodec = ytm.VideoCodecVP9
	}
	if !gotOpts.Video || gotOpts.MaxHeight != 480 || gotOpts.VideoCodec != wantCodec {
		t.Fatalf("opts = %+v, want Video=true MaxHeight=480 codec=%s", gotOpts, wantCodec)
	}
	if resolveCalls.Load() != 2 {
		t.Fatalf("resolveCalls = %d, want 2 (initial + 403 refresh)", resolveCalls.Load())
	}

	// 2. Cached range request forwards Range: bytes=4-7 without re-resolving.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/video/ytm:BFSmN6fQ_04?q=480p", nil)
	req2.Header.Set("Range", "bytes=4-7")
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusPartialContent || rec2.Body.String() != "4567" {
		t.Fatalf("range status=%d body=%q, want 206 '4567'", rec2.Code, rec2.Body.String())
	}
	if resolveCalls.Load() != 2 {
		t.Fatalf("resolveCalls = %d, want 2 (cache hit)", resolveCalls.Load())
	}

	// 3. Quality off returns 404.
	recOff := httptest.NewRecorder()
	handler.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/video/ytm:BFSmN6fQ_04?q=off", nil))
	if recOff.Code != http.StatusNotFound {
		t.Fatalf("off status = %d, want 404", recOff.Code)
	}
}

func TestPickVideoFormatChain(t *testing.T) {
	vp9 := ytm.VideoFormat{Itag: 244, Codec: "vp9", Height: 480, Bitrate: 500_000, URL: "https://example/vp9"}
	av1 := ytm.VideoFormat{Itag: 397, Codec: "av01", Height: 480, Bitrate: 700_000, URL: "https://example/av1"}
	h264 := ytm.VideoFormat{Itag: 135, Codec: "avc1", Height: 480, Bitrate: 400_000, URL: "https://example/h264"}

	got, ok := pickVideoFormat([]ytm.VideoFormat{av1, vp9, h264}, 480)
	if !ok || got.Codec != "avc1" {
		t.Fatalf("got %+v (ok=%v), want avc1", got, ok)
	}

	got, ok = pickVideoFormat([]ytm.VideoFormat{av1, vp9}, 480)
	if !ok || got.Codec != "vp9" {
		t.Fatalf("got %+v (ok=%v), want vp9 fallback when h264 absent", got, ok)
	}

	got, ok = pickVideoFormat([]ytm.VideoFormat{av1}, 480)
	if !ok || got.Codec != "av01" {
		t.Fatalf("got %+v (ok=%v), want av01 fallback when h264/vp9 absent", got, ok)
	}

	gotLinux, ok := pickVideoFormatForOS([]ytm.VideoFormat{av1, h264, vp9}, 480, "linux")
	if !ok || gotLinux.Codec != "vp9" {
		t.Fatalf("linux got %+v (ok=%v), want vp9", gotLinux, ok)
	}

	gotLinuxFallback, ok := pickVideoFormatForOS([]ytm.VideoFormat{av1, h264}, 480, "linux")
	if !ok || gotLinuxFallback.Codec != "avc1" {
		t.Fatalf("linux fallback got %+v (ok=%v), want avc1 when vp9 absent", gotLinuxFallback, ok)
	}
}

func TestVideoHTTPProxyChunked(t *testing.T) {
	const payload = "0123456789abcdef"

	var ranges []string
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		ranges = append(ranges, rng)
		s, e, _, _, ok := parseByteRange(rng, int64(len(payload)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte(payload[s : e+1]))
	}))
	defer mediaSrv.Close()

	svc := &PlayerService{
		ytmProv: &ytmProvider{http: mediaSrv.Client()},
	}
	vf := ytm.VideoFormat{
		Itag:          135,
		MimeType:      "video/mp4",
		ContentLength: int64(len(payload)),
		URL:           mediaSrv.URL + "/stream",
	}

	// Open-ended GET is capped to chunkSize (5 bytes) so buffered transports return immediately.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/video/ytm:zz2a9Q2Wru0?q=480p", nil)
	req.Header.Set("Range", "bytes=3-")
	if err := svc.proxyVideoChunked(rec, req, "ytm:zz2a9Q2Wru0", "zz2a9Q2Wru0", 480, vf, 5); err != nil {
		t.Fatalf("proxyVideoChunked open-ended error: %v", err)
	}
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rec.Code)
	}
	if rec.Header().Get("Content-Range") != "bytes 3-7/16" {
		t.Fatalf("Content-Range = %q, want bytes 3-7/16", rec.Header().Get("Content-Range"))
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("Cache-Control = %q, want private, max-age=300", rec.Header().Get("Cache-Control"))
	}
	if rec.Body.String() != "34567" {
		t.Fatalf("body = %q, want 34567", rec.Body.String())
	}
	if len(ranges) != 1 || ranges[0] != "bytes=3-7" {
		t.Fatalf("open-ended ranges = %v, want [bytes=3-7]", ranges)
	}

	// Explicit bounded range spanning multiple chunks copies all requested chunks.
	ranges = nil
	recBounded := httptest.NewRecorder()
	reqBounded := httptest.NewRequest(http.MethodGet, "/video/ytm:zz2a9Q2Wru0?q=480p", nil)
	reqBounded.Header.Set("Range", "bytes=3-14")
	if err := svc.proxyVideoChunked(recBounded, reqBounded, "ytm:zz2a9Q2Wru0", "zz2a9Q2Wru0", 480, vf, 5); err != nil {
		t.Fatalf("proxyVideoChunked bounded error: %v", err)
	}
	if recBounded.Header().Get("Content-Range") != "bytes 3-14/16" || recBounded.Body.String() != payload[3:15] {
		t.Fatalf("bounded = (%q, %q), want (bytes 3-14/16, %q)", recBounded.Header().Get("Content-Range"), recBounded.Body.String(), payload[3:15])
	}
	wantRanges := []string{"bytes=3-7", "bytes=8-12", "bytes=13-14"}
	if len(ranges) != len(wantRanges) {
		t.Fatalf("ranges = %v, want %v", ranges, wantRanges)
	}
	for i := range wantRanges {
		if ranges[i] != wantRanges[i] {
			t.Fatalf("ranges[%d] = %q, want %q", i, ranges[i], wantRanges[i])
		}
	}

	// Uncapped streaming HTTP open-ended range streams all remaining chunks without truncating Content-Length.
	ranges = nil
	recUncapped := httptest.NewRecorder()
	reqUncapped := httptest.NewRequest(http.MethodGet, "/video/ytm:zz2a9Q2Wru0?q=480p", nil)
	reqUncapped.Header.Set("Range", "bytes=3-")
	if err := svc.proxyVideoChunkedWithCap(recUncapped, reqUncapped, "ytm:zz2a9Q2Wru0", "zz2a9Q2Wru0", 480, vf, 5, false); err != nil {
		t.Fatalf("proxyVideoChunkedWithCap uncapped error: %v", err)
	}
	if recUncapped.Code != http.StatusPartialContent {
		t.Fatalf("uncapped status = %d, want 206", recUncapped.Code)
	}
	if recUncapped.Header().Get("Content-Range") != "bytes 3-15/16" || recUncapped.Body.String() != payload[3:] {
		t.Fatalf("uncapped = (%q, %q), want (bytes 3-15/16, %q)", recUncapped.Header().Get("Content-Range"), recUncapped.Body.String(), payload[3:])
	}
}

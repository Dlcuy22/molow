package discordrpc

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/artwork"
)

// jpegCover builds a small opaque PNG, which the encoder will turn into a JPEG
// thumbnail. The exact content does not matter, only that it decodes.
func jpegCover(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 0x80, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}

	return buf.Bytes()
}

// TestUploaderUploadsOncePerCoverHash pins the core promise: the same cover
// bytes are uploaded once, and the second ask reuses the link without calling
// upload again.
func TestUploaderUploadsOncePerCoverHash(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	raw := jpegCover(t)
	var uploads int
	u := &ImageUploader{
		urls:     make(map[string]cachedUpload),
		inflight: make(map[string]*uploadCall),
		upload: func(context.Context, []byte) (string, error) {
			uploads++

			return "https://host/art.jpg", nil
		},
		alive: func(context.Context, string) bool { return true },
	}

	first, err := u.GetImageURL(context.Background(), raw)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := u.GetImageURL(context.Background(), raw)
	if err != nil {
		t.Fatalf("second: %v", err)
	}

	if first != "https://host/art.jpg" || second != first {
		t.Fatalf("urls = %q/%q, want the same link", first, second)
	}
	if uploads != 1 {
		t.Fatalf("uploads = %d, want 1", uploads)
	}
}

// TestUploaderReuploadsWhenLinkDies pins the liveness rule: a cached link that
// no longer serves an image is dropped and the cover re-uploaded.
func TestUploaderReuploadsWhenLinkDies(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	raw := jpegCover(t)
	var uploads int
	alive := true
	u := &ImageUploader{
		urls:     make(map[string]cachedUpload),
		inflight: make(map[string]*uploadCall),
		upload: func(context.Context, []byte) (string, error) {
			uploads++

			return "https://host/art.jpg", nil
		},
		alive: func(context.Context, string) bool { return alive },
	}

	if _, err := u.GetImageURL(context.Background(), raw); err != nil {
		t.Fatalf("first: %v", err)
	}
	// The link stops answering, so the next ask must re-upload.
	alive = false
	if _, err := u.GetImageURL(context.Background(), raw); err != nil {
		t.Fatalf("second: %v", err)
	}

	if uploads != 2 {
		t.Fatalf("uploads = %d, want 2 (re-upload after a dead link)", uploads)
	}
}

// TestUploaderReuploadsWhenLinkExpires pins the TTL rule: even a live link is
// refreshed once it is older than the TTL.
func TestUploaderReuploadsWhenLinkExpires(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	raw := jpegCover(t)
	var uploads int
	u := &ImageUploader{
		urls:     make(map[string]cachedUpload),
		inflight: make(map[string]*uploadCall),
		upload: func(context.Context, []byte) (string, error) {
			uploads++

			return "https://host/art.jpg", nil
		},
		alive: func(context.Context, string) bool { return true },
	}

	if _, err := u.GetImageURL(context.Background(), raw); err != nil {
		t.Fatalf("first: %v", err)
	}
	// Backdate the entry past the TTL.
	key := contentKey(raw)
	u.mu.Lock()
	u.urls[key] = cachedUpload{URL: u.urls[key].URL, SavedAt: time.Now().Add(-2 * urlTTL)}
	u.mu.Unlock()

	if _, err := u.GetImageURL(context.Background(), raw); err != nil {
		t.Fatalf("second: %v", err)
	}

	if uploads != 2 {
		t.Fatalf("uploads = %d, want 2 (refresh after TTL)", uploads)
	}
}

// TestUploaderCoalescesConcurrentAsks pins the single-flight rule: many asks for
// one cover at once cost one upload.
func TestUploaderCoalescesConcurrentAsks(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	raw := jpegCover(t)
	var mu sync.Mutex
	var uploads int
	release := make(chan struct{})
	u := &ImageUploader{
		urls:     make(map[string]cachedUpload),
		inflight: make(map[string]*uploadCall),
		upload: func(context.Context, []byte) (string, error) {
			<-release
			mu.Lock()
			uploads++
			mu.Unlock()

			return "https://host/art.jpg", nil
		},
		alive: func(context.Context, string) bool { return true },
	}

	const n = 8
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			if _, err := u.GetImageURL(context.Background(), raw); err != nil {
				t.Errorf("GetImageURL: %v", err)
			}
		}()
	}
	// Let the goroutines pile onto the in-flight call, then release the upload.
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if uploads != 1 {
		t.Fatalf("uploads = %d, want 1 (concurrent asks coalesced)", uploads)
	}
}

// TestEncodeThumbBoundsTheUpload pins the size rule: a large cover is downscaled
// by the artwork store before upload, so a multi-megabyte original never leaves
// the machine.
func TestEncodeThumbBoundsTheUpload(t *testing.T) {
	// A 1000x1000 opaque image.
	big := image.NewRGBA(image.Rect(0, 0, 1000, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1000; x++ {
			big.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 0x40, A: 0xff})
		}
	}
	var src bytes.Buffer
	if err := png.Encode(&src, big); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}

	art, err := artwork.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := art.Put(src.Bytes())
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	encoded, mime, ok := art.Bytes(id)
	if !ok {
		t.Fatal("Bytes missed after Put")
	}
	if mime != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg for opaque art", mime)
	}
	img, _, err := image.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if b := img.Bounds(); b.Dx() > artwork.MaxEdge || b.Dy() > artwork.MaxEdge {
		t.Fatalf("bounds = %dx%d, want both <= %d", b.Dx(), b.Dy(), artwork.MaxEdge)
	}
}

func TestValidateTmpfilesURL(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"https://tmpfiles.org/dl/123/art.jpg", "https://tmpfiles.org/dl/123/art.jpg"},
		{"http://tmpfiles.org/123/art.jpg", "https://tmpfiles.org/123/art.jpg"},
		{"https://cdn.tmpfiles.org/dl/123/art.jpg", "https://cdn.tmpfiles.org/dl/123/art.jpg"},
	}
	for _, tc := range valid {
		got, err := validateTmpfilesURL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("validateTmpfilesURL(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"https://evil.example/dl/123/art.jpg",
		"https://nottmpfiles.org/dl/123/art.jpg",
		"https://127.0.0.1/dl/123/art.jpg",
	}
	for _, raw := range invalid {
		if got, err := validateTmpfilesURL(raw); err == nil {
			t.Fatalf("validateTmpfilesURL(%q) = %q, want error", raw, got)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestUploaderGetImageURLByIDReusesStoreAndCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	raw := jpegCover(t)
	art, err := artwork.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := art.Put(raw)
	if err != nil {
		t.Fatal(err)
	}

	var postCalls int
	u := NewImageUploader(art, nil)
	u.client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.Method == http.MethodPost && req.URL.String() == uploadAPI:
				postCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"status":"success","data":{"url":"https://tmpfiles.org/999/art.jpg"}}`)),
				}, nil
			case req.Method == http.MethodGet && req.URL.String() == "https://tmpfiles.org/999/art.jpg":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(strings.NewReader(`<a href="https://tmpfiles.org/dl/999/art.jpg">dl</a>`)),
				}, nil
			case req.Method == http.MethodGet && req.URL.String() == "https://tmpfiles.org/dl/999/art.jpg":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
					Body:       io.NopCloser(strings.NewReader("jpg")),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
		}),
	}

	got, err := u.GetImageURLByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetImageURLByID: %v", err)
	}
	want := "https://tmpfiles.org/dl/999/art.jpg"
	if got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}

	// GetImageURL with the original cover bytes shares the same key and cache entry.
	got2, err := u.GetImageURL(context.Background(), raw)
	if err != nil {
		t.Fatalf("GetImageURL: %v", err)
	}
	if got2 != want {
		t.Fatalf("cached url = %q, want %q", got2, want)
	}
	if postCalls != 1 {
		t.Fatalf("upload POST calls = %d, want 1", postCalls)
	}
}

func TestUploaderHTTPStatusAndContextCancellation(t *testing.T) {
	u := NewImageUploader(nil, nil)
	u.client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if err := req.Context().Err(); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       io.NopCloser(strings.NewReader("<html>busy</html>")),
			}, nil
		}),
	}

	if _, err := u.UploadImage(context.Background(), []byte("jpg"), "image/jpeg"); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("err = %v, want HTTP 503 error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := u.GetImageURL(ctx, jpegCover(t)); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

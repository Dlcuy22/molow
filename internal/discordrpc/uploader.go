// Package discordrpc renders the player's now-playing state into a Discord
// Rich Presence activity over the local Discord IPC socket.
//
// It is a desktop integration, not the account-level presence the Android
// client uses: Discord's IPC SET_ACTIVITY command needs no OAuth, only a
// registered application id and a running Discord client. Artwork travels as
// either a public https URL Discord fetches itself or a registered asset key;
// raw bytes are uploaded to a temporary host first, because the IPC command
// takes a string. The card header reads "Listening to <artist>" because the
// activity carries the artist as its name, the same field the reference client
// sets.
//
// Key components:
//   - Manager: owns the IPC connection and the periodic re-sync
//   - TrackInfo: the snapshot of playback the UI pushes
//   - activity: the card, mapped to the wire shape in activity.go
//   - ipcClient: the handshake and SET_ACTIVITY transport in ipc.go
//   - ImageUploader: turns raw bytes into an https URL Discord will render
package discordrpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dlcuy22/molow/internal/artwork"
)

// uploadAPI is the temporary host raw artwork is posted to. Discord refuses a
// data URL, so bytes have to become a public link; the host serves the file
// with an image content type, which is what makes Discord render it.
const uploadAPI = "https://tmpfiles.org/api/v1/upload"

// uploadTimeout bounds one upload and its scrape, so a hung host cannot pin the
// sync goroutine.
const uploadTimeout = 20 * time.Second

// checkTimeout bounds the liveness probe of a cached URL. It is shorter than an
// upload because a slow answer is treated as "not alive" and the art is simply
// re-uploaded.
const checkTimeout = 5 * time.Second

// urlTTL bounds how long a cached upload URL is trusted. The temporary host
// expires links, and Discord silently refuses a dead one, so a stale entry is
// dropped and the art re-uploaded rather than shown broken forever.
const urlTTL = 24 * time.Hour

// artEdge bounds the artwork side sent to Discord. The presence draws the cover
// a few dozen pixels wide, so 200px is already generous at any display scale
// and keeps the upload to tens of kilobytes instead of the multi-megabyte
// original.
const artEdge = 200

type apiResponse struct {
	Status string `json:"status"`
	Data   struct {
		URL string `json:"url"`
	} `json:"data"`
}

// cachedUpload is one remembered upload: the public URL and when it was
// resolved, so an expired or dead link can be discarded.
type cachedUpload struct {
	URL     string    `json:"url"`
	SavedAt time.Time `json:"savedAt"`
}

// ImageUploader turns raw artwork into an https URL Discord renders. The cache
// is keyed by a hash of the original cover bytes, so the same album cover
// across many tracks is uploaded once, and the manager's periodic re-send never
// re-uploads anything. The cache is consulted before the network, and a cached
// link is reused only while it still answers as an image.
type ImageUploader struct {
	client *http.Client
	log    *slog.Logger
	art    *artwork.Store

	// upload posts a resized cover and returns its link; alive reports whether a
	// cached link still serves an image. They are fields so a test can drive the
	// cache without the network; production sets them in NewImageUploader.
	upload func(ctx context.Context, raw []byte) (string, error)
	alive  func(ctx context.Context, url string) bool

	mu        sync.Mutex
	urls      map[string]cachedUpload // cover hash -> resolved URL
	inflight  map[string]*uploadCall  // cover hash -> in-progress upload
	cachePath string
}

// uploadCall lets concurrent asks for one cover share a single upload.
type uploadCall struct {
	done chan struct{}
	url  string
	err  error
}

// NewImageUploader returns an uploader backed by art and its on-disk upload
// cache. A nil logger falls back to the default.
func NewImageUploader(art *artwork.Store, log *slog.Logger) *ImageUploader {
	if log == nil {
		log = slog.Default()
	}
	u := &ImageUploader{
		client:   &http.Client{Timeout: uploadTimeout},
		log:      log,
		art:      art,
		urls:     make(map[string]cachedUpload),
		inflight: make(map[string]*uploadCall),
	}
	u.upload = u.uploadCover
	u.alive = u.urlAlive
	if dir := art.Dir(); dir != "" {
		u.cachePath = filepath.Join(dir, "uploads.json")
		u.load()
	}

	return u
}

// GetImageURL returns an https URL for the artwork bytes, uploading a resized
// copy the first time. The key is a hash of the original bytes, so identical
// covers map to one upload. A cached URL is reused while it is unexpired and
// still answers as an image; otherwise the art is re-uploaded.
func (u *ImageUploader) GetImageURL(ctx context.Context, raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := contentKey(raw)

	return u.getOrUpload(ctx, key, func(ctx context.Context) (string, error) {
		return u.upload(ctx, raw)
	})
}

// GetImageURLByID returns an https URL for an already-cached artwork store ID,
// reusing a live link or uploading the stored normalized image without
// re-decoding the original cover bytes. Returns ("", nil) when the store does
// not hold id.
func (u *ImageUploader) GetImageURLByID(ctx context.Context, id string) (string, error) {
	if id == "" || u.art == nil {
		return "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	return u.getOrUpload(ctx, id, func(ctx context.Context) (string, error) {
		data, mime, ok := u.art.Bytes(id)
		if !ok || len(data) == 0 {
			return "", nil
		}

		return u.UploadImage(ctx, data, mime)
	})
}

func (u *ImageUploader) getOrUpload(ctx context.Context, key string, fn func(context.Context) (string, error)) (string, error) {
	if url, ok := u.cachedAlive(ctx, key); ok {
		return url, nil
	}

	// One upload per cover even under concurrent asks: the first caller does
	// the work, the rest wait for its result.
	u.mu.Lock()
	if call, ok := u.inflight[key]; ok {
		u.mu.Unlock()
		select {
		case <-call.done:
			return call.url, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &uploadCall{done: make(chan struct{})}
	u.inflight[key] = call
	u.mu.Unlock()

	url, err := fn(ctx)

	u.mu.Lock()
	call.url, call.err = url, err
	delete(u.inflight, key)
	if err == nil && url != "" {
		u.urls[key] = cachedUpload{URL: url, SavedAt: time.Now()}
	}
	snapshot := u.snapshotLocked()
	u.mu.Unlock()
	close(call.done)

	if err == nil && url != "" {
		u.persist(snapshot)
	}

	return url, err
}

// cachedAlive returns a cached URL when it is unexpired and still serves an
// image. A dead or expired link returns false so the caller re-uploads.
func (u *ImageUploader) cachedAlive(ctx context.Context, key string) (string, bool) {
	u.mu.Lock()
	entry, ok := u.urls[key]
	u.mu.Unlock()
	if !ok || time.Since(entry.SavedAt) >= urlTTL {
		return "", false
	}
	if !u.alive(ctx, entry.URL) {
		u.mu.Lock()
		delete(u.urls, key)
		u.mu.Unlock()

		return "", false
	}

	return entry.URL, true
}

// uploadCover ensures the artwork is normalized in the store and posts it,
// returning the direct link without re-decoding already cached covers.
func (u *ImageUploader) uploadCover(ctx context.Context, raw []byte) (string, error) {
	if u.art != nil {
		id, err := u.art.Put(raw)
		if err != nil {
			return "", err
		}
		data, mime, ok := u.art.Bytes(id)
		if !ok || len(data) == 0 {
			return "", nil
		}

		return u.UploadImage(ctx, data, mime)
	}
	img, err := artwork.Decode(raw)
	if err != nil {
		return "", err
	}
	thumb, mime, err := artwork.Encode(artwork.Resize(img, artEdge))
	if err != nil {
		return "", err
	}
	if len(thumb) == 0 {
		return "", nil
	}

	return u.UploadImage(ctx, thumb, mime)
}

func (u *ImageUploader) httpClient() *http.Client {
	if u.client != nil {
		return u.client
	}

	return &http.Client{Timeout: uploadTimeout}
}

// urlAlive probes a cached URL: a 2xx answer whose content type is an image
// means Discord can still fetch it. Any other outcome, including a network
// error, reads as "not alive", so the cover is re-uploaded rather than shown
// broken.
func (u *ImageUploader) urlAlive(ctx context.Context, url string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "molo/1.0")

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	// Drain a little so the connection can be reused, but do not read a body we
	// are throwing away.
	_, _ = io.CopyN(io.Discard, resp.Body, 512)

	return resp.StatusCode >= 200 && resp.StatusCode < 300 &&
		strings.HasPrefix(resp.Header.Get("Content-Type"), "image/")
}

// UploadImage posts the encoded bytes and resolves the direct download link.
func (u *ImageUploader) UploadImage(ctx context.Context, raw []byte, mime string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ext := "jpg"
	if strings.Contains(mime, "png") {
		ext = "png"
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "art."+ext)
	if err != nil {
		return "", fmt.Errorf("create form file: %w", err)
	}
	if _, err = part.Write(raw); err != nil {
		return "", fmt.Errorf("write image bytes: %w", err)
	}
	writer.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadAPI, body)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("upload request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("upload HTTP %d", resp.StatusCode)
	}

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	var parsed apiResponse
	if err = json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if parsed.Data.URL == "" {
		return "", fmt.Errorf("upload API returned no url (status=%q)", parsed.Status)
	}

	pageURL, err := validateTmpfilesURL(parsed.Data.URL)
	if err != nil {
		return "", fmt.Errorf("upload API returned invalid url: %w", err)
	}

	// tmpfiles.org serves the raw file only at a timestamped download link;
	// the page URL returns HTML, which Discord will not render. Scrape the real
	// href, and fall back to the legacy /dl/ rewrite if the page changes.
	if dlURL, err := u.scrapeDownloadURL(ctx, pageURL); err == nil {
		return dlURL, nil
	} else if ctx.Err() != nil {
		return "", ctx.Err()
	}

	fallback := strings.Replace(pageURL, "org/", "org/dl/", 1)

	return validateTmpfilesURL(fallback)
}

func validateTmpfilesURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host != "tmpfiles.org" && !strings.HasSuffix(host, ".tmpfiles.org") {
		return "", fmt.Errorf("unexpected host %q", host)
	}

	return u.String(), nil
}

var dlHrefRe = regexp.MustCompile(`href="([^"]*dl/[^"]+)"`)

// scrapeDownloadURL fetches the temporary file page and extracts the direct
// download link it embeds.
func (u *ImageUploader) scrapeDownloadURL(ctx context.Context, pageURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", fmt.Errorf("build scrape request: %w", err)
	}
	req.Header.Set("User-Agent", "molo/1.0")

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("scrape page request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("scrape HTTP %d", resp.StatusCode)
	}

	html, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read page: %w", err)
	}

	m := dlHrefRe.FindSubmatch(html)
	if m == nil {
		return "", fmt.Errorf("no download link found in page")
	}

	dl := string(m[1])
	if strings.HasPrefix(dl, "//") {
		dl = "https:" + dl
	} else if !strings.HasPrefix(dl, "http") {
		if !strings.HasPrefix(dl, "/") {
			dl = "/" + dl
		}
		dl = "https://tmpfiles.org" + dl
	}

	return validateTmpfilesURL(dl)
}

// load reads the persisted hash-to-url map. A missing or corrupt file is
// ignored: the cache only saves uploads, so starting empty is harmless.
func (u *ImageUploader) load() {
	if u.cachePath == "" {
		return
	}
	raw, err := os.ReadFile(u.cachePath)
	if err != nil {
		return
	}
	var m map[string]cachedUpload
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	u.urls = m
}

// snapshotLocked copies the map for a write outside the lock. The caller holds
// u.mu.
func (u *ImageUploader) snapshotLocked() map[string]cachedUpload {
	out := make(map[string]cachedUpload, len(u.urls))
	for k, v := range u.urls {
		out[k] = v
	}

	return out
}

// persist writes the cache. It is best effort: a failure only means an upload
// is repeated next run.
func (u *ImageUploader) persist(m map[string]cachedUpload) {
	if u.cachePath == "" {
		return
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return
	}
	if err := os.WriteFile(u.cachePath, raw, 0o644); err != nil {
		u.log.Debug("artwork: could not persist upload map", "error", err)
	}
}

// contentKey is a stable id for one blob of original cover bytes, so the same
// artwork maps to one cached URL and one upload.
func contentKey(raw []byte) string {
	return artwork.ID(raw)
}

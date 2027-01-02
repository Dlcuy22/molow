// Disclaimer
//
// No Affiliation:
// This project and its contributors are not affiliated with, authorized by,
// endorsed by, or in any way officially connected with Google LLC, YouTube, or
// any of their subsidiaries or affiliates. This is an independent, non-profit,
// and unofficial integration built for desktop playback.
//
// Trademarks:
// The names "Google" and "YouTube Music", as well as related names, marks,
// emblems, and images, are registered trademarks of their respective owners.
// Any use of these trademarks is for identification and reference purposes only
// and does not imply any association with the trademark holders. There is no
// intention to infringe upon these trademarks or cause harm to their holders.
//
// Limitation of Liability:
// This software is provided "AS IS", and you use it at your own risk. In no
// event shall the developers or contributors be liable for any claim, damages,
// or other liability, including any legal consequences, arising from, out of,
// or in connection with the software or the use or other dealings in it. The
// responsibility for any and all outcomes of using this software rests entirely
// with the user.
//
// YouTube Music as an audio source for the engine.
//
// This file is the consumer half of the provider seam: the engine knows nothing
// about YouTube, and everything network-facing lives here, in the UI module.
// The provider resolves a "ytm:<videoId>" reference into a Source whose Opener
// hands the engine a decoder over the track bytes.
//
// The track is downloaded directly to a temporary file on disk using bounded
// ranged GETs so long streams do not exhaust memory or trigger open-ended range
// throttling. Completed tracks within the trackcache budget are promoted in
// place via an atomic rename and opened as seekable local files.
//
// The default Opus path uses seamless playback: a forward-only decoder plays
// the download as it arrives on disk through trackcache.StreamBuffer, and
// Source.Upgrade swaps in a whole-track seekable decoder once the body is
// complete, so the first sound does not wait for the last byte.

package backend

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molo/core"
	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molo/provider"
	"github.com/dlcuy22/molo/stream"
	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/downloadtrack"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

const (
	// ytmRefPrefix is the scheme that marks a reference as a YouTube Music
	// track. It is the only thing the engine sees, so it must not look like a
	// filesystem path.
	ytmRefPrefix = "ytm:"

	ytmMediaUnknown = ""
	ytmMediaSong    = "song"
	ytmMediaVideo   = "video"

	// ytmMaxTrackBytes bounds one track downloaded to disk. A 10-hour Opus set
	// fits well under this; the bound exists so a wrong Content-Length or an
	// endless body cannot fill the disk.
	ytmMaxTrackBytes = 1 << 30

	// ytmChunkBytes bounds one ranged GET. googlevideo throttles open-ended
	// "bytes=0-" requests on long streams to ~32 KiB/s, while bounded 8 MiB
	// chunks run at full speed and keep normal tracks to a single request.
	ytmChunkBytes = 8 << 20

	// ytmMaxThumbBytes bounds one thumbnail download. Art is decorative, so a
	// body past this is dropped rather than kept.
	ytmMaxThumbBytes = 4 << 20

	// ytmHTTPTimeout bounds one thumbnail or small non-chunked fetch.
	ytmHTTPTimeout = 60 * time.Second

	// ytmHeaderTimeout and ytmChunkTimeout bound response headers and each 8 MiB
	// media chunk individually so multi-hour tracks do not hit a whole-body limit.
	ytmHeaderTimeout = 15 * time.Second
	ytmChunkTimeout  = 60 * time.Second

	ytmChunkRetries = 2

	// ytmSampleRate is the rate the WebM/Opus reader always outputs. It is what
	// converts a duration in milliseconds to the engine's frame domain.
	ytmSampleRate = 48000

	// ytmIndexMax bounds the catalogue metadata cache. Search results fill it,
	// so without a bound a long session would grow it with every query.
	ytmIndexMax = 512

	// ytmSearchThumbMax and ytmSearchThumbEdge bound the in-memory LRU for
	// ephemeral search thumbnails so unselected hits never write to
	// artwork.Store on disk while staying sharp on card grids.
	ytmSearchThumbMax  = 64
	ytmSearchThumbEdge = artwork.MaxEdge

	// ytmPlaylistMaxTracks and ytmPlaylistMaxPages bound one playlist add. A
	// long playlist is still bounded work: the walk stops at the track cap, or
	// at the page cap if the catalogue keeps handing back continuations. The
	// bounds are stated rather than silent so a truncated add is a known limit.
	ytmPlaylistMaxTracks = 1000
	ytmPlaylistMaxPages  = 40
)

// ytmRef builds the queue reference for a video id. CleanSongID strips the
// "MPED" prefix some catalogue responses carry, so the same track has one ref
// however it was reached.
func ytmRef(id string) string { return ytmRefPrefix + ytm.CleanSongID(id) }

// ytmID reads the video id back out of either an unscoped ("ytm:<videoId>") or
// scoped ("ytm:<libraryId>:<videoId>") reference.
func ytmID(ref string) string {
	kind, _, nativeID, ok := library.ParseRemoteRef(ref)
	if !ok || kind != library.KindYTM {
		return ""
	}

	return ytm.CleanSongID(nativeID)
}

// ytmRefLibraryID returns the owning library id when ref is a scoped YTM
// reference ("ytm:<libraryId>:<videoId>"), or "" for unscoped refs.
func ytmRefLibraryID(ref string) string {
	kind, libID, _, ok := library.ParseRemoteRef(ref)
	if !ok || kind != library.KindYTM {
		return ""
	}

	return libID
}

func isYTMRef(ref string) bool {
	kind, _, nativeID, ok := library.ParseRemoteRef(ref)

	return ok && kind == library.KindYTM && nativeID != ""
}

func canonicalYTMIndexKey(ref string) string {
	if id := ytmID(ref); id != "" {
		return ytmRefPrefix + id
	}

	return ref
}

// ytmTrack is what the UI knows about one video id: the catalogue metadata and,
// once it has been fetched, the artwork bytes. It is the row's identity, so it
// carries no URL the UI would have to fetch itself.
type ytmTrack struct {
	ID         string
	Title      string
	Artist     string
	Album      string
	DurationMs int64

	// AlbumLoaded records that the album was looked up, so an artist or track
	// with no album is not re-requested on every play. It is separate from Album
	// because "" is both "no album" and "not looked up yet".
	AlbumLoaded bool

	// ArtistID is the browse id of the first credited artist. It is the key the
	// avatar lookup uses, and it is kept even when no avatar has been resolved
	// yet, so the lookup can happen later.
	ArtistID string

	// Artists keeps all structured artist credits in display order so the UI
	// can link each credited artist independently.
	Artists []library.ArtistRef

	// ArtistThumbURL is the resolved avatar URL, or "" when the artist has none
	// or has not been looked up. It is a URL rather than bytes because only the
	// Discord presence consumes it, and Discord fetches an https URL itself.
	ArtistThumbURL string

	// ThumbnailURL is the high quality art URL from the catalogue. It is kept
	// so the art can be fetched lazily, when a row is drawn or the track is
	// played, rather than for every search result at once.
	ThumbnailURL string

	// CoverID is the canonical artwork store id when the cover is already cached
	// on disk, so catalogue rows and playback share one cache entry after restart.
	CoverID string

	// Thumb is the fetched art, filled on the first fetch and reused after.
	Thumb []byte

	// MediaKind records whether the track is an audio-only song ("song") or a
	// playable video ("video"), so song playback never fetches video streams.
	MediaKind string
}

// coverID identifies the artwork for the UI. It prefers a canonical artwork
// store id, then the content hash once bytes are fetched, then a URL hash.
func (t ytmTrack) coverID() string {
	if t.CoverID != "" {
		return t.CoverID
	}
	if len(t.Thumb) > 0 {
		return artwork.ID(t.Thumb)
	}
	if t.ThumbnailURL != "" {
		return ytmURLID(t.ThumbnailURL)
	}

	return ""
}

// ytmURLID is a short, stable id for a thumbnail URL. It keeps the long signed
// URL out of the 4 Hz snapshot while still changing when the art changes.
func ytmURLID(url string) string {
	h := fnv.New64a()
	_, _ = io.WriteString(h, url)

	return "ytm-" + strconv.FormatUint(h.Sum64(), 16)
}

// ytmIndex caches the metadata of every video id the session has seen, so a
// queue row for a remote ref shows the real title, artist and art instead of
// the reference string. It is filled from search results and from the provider
// when a track is opened.
type ytmIndex struct {
	mu      sync.Mutex
	entries map[string]ytmTrack
}

func newYTMIndex() *ytmIndex {
	return &ytmIndex{entries: make(map[string]ytmTrack)}
}

// put records a track under its reference. An entry with no thumbnail URL keeps
// any art already fetched, so a later search hit cannot erase the bytes.
func (x *ytmIndex) put(t ytmTrack) {
	ref := ytmRef(t.ID)
	if ref == ytmRefPrefix {
		return
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	prev := x.entries[ref]
	if t.Title == "" {
		t.Title = prev.Title
	}
	if t.Artist == "" {
		t.Artist = prev.Artist
	}
	if t.DurationMs <= 0 {
		t.DurationMs = prev.DurationMs
	}
	if t.ThumbnailURL == "" {
		t.ThumbnailURL = prev.ThumbnailURL
	}
	if t.CoverID == "" {
		t.CoverID = prev.CoverID
	}
	if len(t.Thumb) == 0 {
		t.Thumb = prev.Thumb
	}
	// The album name, the artist id and its resolved avatar are filled in by
	// later, separate lookups, so a subsequent search hit that carries none of
	// them must not erase what is already known.
	if t.Album == "" {
		t.Album = prev.Album
	}
	if !t.AlbumLoaded {
		t.AlbumLoaded = prev.AlbumLoaded
	}
	if t.ArtistID == "" {
		t.ArtistID = prev.ArtistID
	}
	if len(t.Artists) == 0 {
		t.Artists = prev.Artists
	}
	if t.ArtistThumbURL == "" {
		t.ArtistThumbURL = prev.ArtistThumbURL
	}
	if t.MediaKind == "" {
		t.MediaKind = prev.MediaKind
	}
	x.entries[ref] = t
}

func (x *ytmIndex) setMediaKind(ref, kind string) {
	kind = normalizeYTMMediaKind(kind)
	if kind == ytmMediaUnknown {
		return
	}
	key := canonicalYTMIndexKey(ref)
	x.mu.Lock()
	defer x.mu.Unlock()
	t, ok := x.entries[key]
	if !ok {
		t = ytmTrack{ID: ytmID(ref)}
	}
	if t.ID == "" {
		return
	}
	t.MediaKind = kind
	x.entries[key] = t
}

// setAlbum records the resolved album name on an existing entry, marking it
// looked up so a track with no album is not queried again.
func (x *ytmIndex) setAlbum(ref, album string) {
	ref = canonicalYTMIndexKey(ref)
	x.mu.Lock()
	defer x.mu.Unlock()
	t, ok := x.entries[ref]
	if !ok {
		return
	}
	t.Album = album
	t.AlbumLoaded = true
	x.entries[ref] = t
}

// setArtist records the resolved avatar (and the artist id it belongs to) on an
// existing entry, leaving the rest alone.
func (x *ytmIndex) setArtist(ref, artistID, avatarURL string) {
	ref = canonicalYTMIndexKey(ref)
	x.mu.Lock()
	defer x.mu.Unlock()
	t, ok := x.entries[ref]
	if !ok {
		return
	}
	if artistID != "" {
		t.ArtistID = artistID
	}
	t.ArtistThumbURL = avatarURL
	x.entries[ref] = t
}

// lookup returns the cached track for a reference.
func (x *ytmIndex) lookup(ref string) (ytmTrack, bool) {
	ref = canonicalYTMIndexKey(ref)
	x.mu.Lock()
	defer x.mu.Unlock()
	t, ok := x.entries[ref]

	return t, ok
}

// setThumb records fetched artwork for a reference, leaving the rest of the
// entry alone.
func (x *ytmIndex) setThumb(ref string, thumb []byte) {
	ref = canonicalYTMIndexKey(ref)
	x.mu.Lock()
	defer x.mu.Unlock()
	t, ok := x.entries[ref]
	if !ok {
		return
	}
	t.Thumb = thumb
	x.entries[ref] = t
}

// prune bounds the index. It drops entries that are not in the protected set,
// and only once the cap is exceeded, so a reference cached for a search and
// not yet in the queue survives the gap between the play command and the
// control loop installing the queue.
func (x *ytmIndex) prune(protected map[string]struct{}) {
	canonicalProtected := make(map[string]struct{}, len(protected))
	for ref := range protected {
		canonicalProtected[canonicalYTMIndexKey(ref)] = struct{}{}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.entries) <= ytmIndexMax {
		return
	}
	for ref := range x.entries {
		if len(x.entries) <= ytmIndexMax {
			return
		}
		if _, ok := canonicalProtected[ref]; ok {
			continue
		}
		delete(x.entries, ref)
	}
}

// ytmProvider resolves YouTube Music references. It implements
// provider.AudioProvider.
type ytmProvider struct {
	index     *ytmIndex
	art       *artwork.Store
	tracks    *trackcache.Store
	downloads *downloadtrack.Store
	http      *http.Client

	// artists caches resolved artist avatars for the presence's small image. It
	// is separate from the track index because one artist can front many tracks.
	artists *ytmArtistIndex

	// avatarMu guards artistID -> artwork cover ID so repeated settings previews
	// hit the shared artwork store's bounded LRU without re-fetching HTTP bytes.
	avatarMu  sync.Mutex
	avatarIDs map[string]string

	// searchThumbs keeps ephemeral Ctrl+F search thumbnails in RAM only so
	// browsing search results never writes unselected artwork to disk.
	searchThumbMu sync.Mutex
	searchThumbs  *memThumbLRU

	// openCached records whether the latest Open for each ref hit trackcache
	// so the engine's DebugTrack log line reports cached=yes or cached=no.
	openCachedMu sync.Mutex
	openCached   map[string]bool

	// sheetMu guards the lyric sheets. The now-playing column reads a sheet
	// every time it redraws, and a sheet is immutable for a track, so resolving
	// one twice only costs requests. A nil entry records a track known to have
	// no lyrics, so that answer is not fetched again either.
	sheetMu sync.Mutex
	sheets  map[string]*ytm.Lyrics
	sheetAt []string

	log *slog.Logger

	// seamless selects the fast-start path for Opus: Open returns a forward-only
	// Opener over a background download plus an Upgrade that wraps the completed
	// body in a seekable decoder. Production enables it; tests can set it false
	// to exercise whole-track buffered fetches.
	seamless bool

	// chunkBytes overrides ytmChunkBytes in tests so multi-chunk 206 transfers
	// and mid-stream resume can be exercised on small fixtures.
	chunkBytes int64

	// resolve, search, loadArtist, loadPlaylist, loadMix, loadSong and lyrics
	// are the network calls, indirected so a test can drive the provider and the
	// service without touching YouTube. In production they are the client's own
	// methods; the client is also kept so the account methods stay reachable, and
	// so a stored session can be attached after startup without rebuilding the
	// provider.
	//
	// apiMu guards the whole set: a sign-in swaps every call at once while a
	// track may be opening or a search running, so readers take a snapshot
	// through calls rather than touch the fields directly.
	apiMu              sync.RWMutex
	client             *ytm.Client
	clientResolver     func(ref string) (*ytm.Client, error)
	defaultClient      func() *ytm.Client
	resolve            func(context.Context, string) (*ytm.Streams, error)
	resolveVideo       func(context.Context, string, ytm.StreamOptions) (*ytm.Streams, error)
	resolveMediaKind   func(context.Context, string) (string, error)
	search             func(context.Context, string, string, bool) (*ytm.SearchResults, error)
	searchContinuation func(context.Context, string) ([]ytm.MediaItem, string, error)
	searchSuggestions  func(context.Context, string) ([]ytm.SearchSuggestion, error)
	loadArtist         func(context.Context, string) (*ytm.Artist, error)
	loadPlaylist       func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error)
	loadMix            func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error)
	songRadio          func(context.Context, string, *string, []ytm.RadioBuilderModifier) (*ytm.RadioData, error)
	loadSong           func(context.Context, string) (*ytm.Song, error)
	lyrics             func(context.Context, string) (*ytm.Lyrics, error)

	// retrying marks a resolve between connectivity retries, for the play button spinner.
	retrying atomic.Bool

	// retrySleep is a field so tests can record waits instead of sitting through them.
	retrySleep func(ctx context.Context, d time.Duration) error

	// onConnectionFailed fires once when retries exhaust on a connectivity error.
	onConnectionFailed func()

	// rotate replaces the anonymous session the client is using. YouTube refuses
	// a media URL by the visitor that asked for it, so a fresh visitor is what
	// an app restart gives and what a refused stream needs. It is a field so a
	// test can drive the recovery without a client.
	rotate func()

	// refuseMu serializes refusal recovery across downloads. refuseGen
	// counts recoveries and refuseUntil holds the shared cooldown.
	refuseMu    sync.Mutex
	refuseGen   uint64
	refuseUntil time.Time

	// catalogTrack resolves metadata and cached CoverID from the SQLite library
	// when the in-memory index does not have the track yet (e.g. after restart).
	catalogTrack func(ref string) (ytmTrack, bool)

	// saveRemoteMeta backfills hydrated thumbnail URL, artist ID, and album
	// back into SQLite when a catalogued track predates those columns.
	saveRemoteMeta func(ref, thumbnailURL, artistID, album string)

	// saveRemoteMediaKind persists resolved track media_kind ('song'/'video')
	// back into SQLite so restarts skip re-classification.
	saveRemoteMediaKind func(ref, mediaKind string)

	mediaKindMu       sync.Mutex
	mediaKindInflight map[string]*mediaKindCall

	streams *trackcache.StreamTracker
}

type mediaKindCall struct {
	done chan struct{}
	kind string
}

// ytmCalls is one consistent snapshot of the provider's network surface. A
// sign-in replaces the client, and a reader that mixed an old resolve with a
// new search would be talking to two sessions at once.
type ytmCalls struct {
	resolve            func(context.Context, string) (*ytm.Streams, error)
	resolveVideo       func(context.Context, string, ytm.StreamOptions) (*ytm.Streams, error)
	search             func(context.Context, string, string, bool) (*ytm.SearchResults, error)
	searchContinuation func(context.Context, string) ([]ytm.MediaItem, string, error)
	searchSuggestions  func(context.Context, string) ([]ytm.SearchSuggestion, error)
	loadArtist         func(context.Context, string) (*ytm.Artist, error)
	loadPlaylist       func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error)
	loadMix            func(context.Context, string, *ytm.BuiltInContinuation) (*ytm.Playlist, error)
	songRadio          func(context.Context, string, *string, []ytm.RadioBuilderModifier) (*ytm.RadioData, error)
	loadSong           func(context.Context, string) (*ytm.Song, error)
	lyrics             func(context.Context, string) (*ytm.Lyrics, error)
}

func callsFromClient(client *ytm.Client, log *slog.Logger) ytmCalls {
	if client == nil {
		return ytmCalls{}
	}
	if log != nil {
		client.SetLogger(log)
	}
	return ytmCalls{
		resolve:            client.GetStream,
		resolveVideo:       client.GetStreamWithOptions,
		search:             client.Search,
		searchContinuation: client.GetSearchContinuation,
		searchSuggestions:  client.GetSearchSuggestions,
		loadArtist:         client.LoadArtist,
		loadPlaylist: func(ctx context.Context, id string, cont *ytm.BuiltInContinuation) (*ytm.Playlist, error) {
			return client.LoadPlaylist(ctx, id, cont, nil, nil, false)
		},
		loadMix:   client.GetMix,
		songRadio: client.GetSongRadio,
		loadSong:  client.LoadSong,
		lyrics:    client.GetSongLyricsTimed,
	}
}

func overlayCalls(base, over ytmCalls) ytmCalls {
	if over.resolve != nil {
		base.resolve = over.resolve
	}
	if over.resolveVideo != nil {
		base.resolveVideo = over.resolveVideo
	}
	if over.search != nil {
		base.search = over.search
	}
	if over.searchContinuation != nil {
		base.searchContinuation = over.searchContinuation
	}
	if over.searchSuggestions != nil {
		base.searchSuggestions = over.searchSuggestions
	}
	if over.loadArtist != nil {
		base.loadArtist = over.loadArtist
	}
	if over.loadPlaylist != nil {
		base.loadPlaylist = over.loadPlaylist
	}
	if over.loadMix != nil {
		base.loadMix = over.loadMix
	}
	if over.songRadio != nil {
		base.songRadio = over.songRadio
	}
	if over.loadSong != nil {
		base.loadSong = over.loadSong
	}
	if over.lyrics != nil {
		base.lyrics = over.lyrics
	}
	return base
}

func (p *ytmProvider) overridesLocked() ytmCalls {
	return ytmCalls{
		resolve:            p.resolve,
		resolveVideo:       p.resolveVideo,
		search:             p.search,
		searchContinuation: p.searchContinuation,
		searchSuggestions:  p.searchSuggestions,
		loadArtist:         p.loadArtist,
		loadPlaylist:       p.loadPlaylist,
		loadMix:            p.loadMix,
		songRadio:          p.songRadio,
		loadSong:           p.loadSong,
		lyrics:             p.lyrics,
	}
}

// callsWithPublicSurface keeps authenticated catalogue/playlist calls on
// authedClient while routing unauthenticated endpoints (GetStream, LoadArtist,
// LoadSong, GetSongLyricsTimed) through publicClient so "logged_in":"0"
// markers in unauthenticated responses cannot taint authedClient.SignedIn().
func callsWithPublicSurface(authedClient, publicClient *ytm.Client, log *slog.Logger) ytmCalls {
	base := callsFromClient(authedClient, log)
	if publicClient != nil && publicClient != authedClient {
		pub := callsFromClient(publicClient, log)
		if pub.resolve != nil {
			base.resolve = pub.resolve
		}
		if pub.resolveVideo != nil {
			base.resolveVideo = pub.resolveVideo
		}
		if pub.loadArtist != nil {
			base.loadArtist = pub.loadArtist
		}
		if pub.loadSong != nil {
			base.loadSong = pub.loadSong
		}
		if pub.lyrics != nil {
			base.lyrics = pub.lyrics
		}
	}
	return base
}

// searchCalls returns the call surface for a palette search: the anonymous
// setting swaps in the public client, anything else keeps the default
// signed-in resolution. Test overrides still win either way.
func (p *ytmProvider) searchCalls(anon bool) ytmCalls {
	if !anon {
		return p.calls()
	}
	p.apiMu.RLock()
	client := p.client
	over := p.overridesLocked()
	log := p.log
	p.apiMu.RUnlock()

	var base ytmCalls
	if client != nil {
		base = callsFromClient(client, log)
	}
	return overlayCalls(base, over)
}

// calls reads the default network surface under the lock, preferring the active
// or primary YTM library session when managed by ytmManager, while allowing any
// non-nil test override field to win.
func (p *ytmProvider) calls() ytmCalls {
	p.apiMu.RLock()
	dc := p.defaultClient
	client := p.client
	over := p.overridesLocked()
	log := p.log
	p.apiMu.RUnlock()

	var base ytmCalls
	if dc != nil {
		if c := dc(); c != nil {
			base = callsWithPublicSurface(c, client, log)
		}
	}
	if base.resolve == nil && client != nil {
		base = callsFromClient(client, log)
	}
	base.resolve = p.withRetryResolve(base.resolve)
	base.resolveVideo = p.withRetryResolveVideo(base.resolveVideo)
	return overlayCalls(base, over)
}

// callsFor resolves the network surface for a specific YTM ref. Scoped refs
// use that library's session exclusively; unscoped refs use default fallback.
func (p *ytmProvider) callsFor(ref string) (ytmCalls, error) {
	p.apiMu.RLock()
	resolver := p.clientResolver
	client := p.client
	over := p.overridesLocked()
	log := p.log
	p.apiMu.RUnlock()

	if resolver != nil {
		resolved, err := resolver(ref)
		if err != nil {
			return ytmCalls{}, err
		}
		if resolved != nil {
			base := callsWithPublicSurface(resolved, client, log)
			base.resolve = p.withRetryResolve(base.resolve)
			base.resolveVideo = p.withRetryResolveVideo(base.resolveVideo)
			return overlayCalls(base, over), nil
		}
	}
	return p.calls(), nil
}

// ytmResolveMaxRetries bounds how many times a failed connection is
// retried before the user is told the library is unreachable.
const ytmResolveMaxRetries = 3

var ytmResolveRetryWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// isConnectivityError reports network failure (DNS, dial, timeout) rather
// than a bad answer from the service. Only those are worth retrying.
func isConnectivityError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (p *ytmProvider) sleepRetry(ctx context.Context, d time.Duration) error {
	if p.retrySleep != nil {
		return p.retrySleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryStreams retries connectivity failures with backoff. Exhaustion on
// a connectivity error fires onConnectionFailed once.
func (p *ytmProvider) retryStreams(ctx context.Context, attempt func() (*ytm.Streams, error)) (*ytm.Streams, error) {
	streams, err := attempt()
	for retry := 0; err != nil && isConnectivityError(err) && retry < ytmResolveMaxRetries; retry++ {
		p.retrying.Store(true)
		p.logger().Debug("ytm: connection failed, retrying resolve", "attempt", retry+2, "wait", ytmResolveRetryWaits[retry], "error", err)
		if werr := p.sleepRetry(ctx, ytmResolveRetryWaits[retry]); werr != nil {
			p.retrying.Store(false)
			return nil, werr
		}
		streams, err = attempt()
	}
	wasRetrying := p.retrying.Swap(false)
	if err != nil && wasRetrying && isConnectivityError(err) {
		p.logger().Warn("ytm: connection failed after retries", "error", err)
		if p.onConnectionFailed != nil {
			p.onConnectionFailed()
		}
	}

	return streams, err
}

func (p *ytmProvider) withRetryResolve(call func(context.Context, string) (*ytm.Streams, error)) func(context.Context, string) (*ytm.Streams, error) {
	if call == nil {
		return nil
	}

	return func(ctx context.Context, id string) (*ytm.Streams, error) {
		return p.retryStreams(ctx, func() (*ytm.Streams, error) { return call(ctx, id) })
	}
}

func (p *ytmProvider) withRetryResolveVideo(call func(context.Context, string, ytm.StreamOptions) (*ytm.Streams, error)) func(context.Context, string, ytm.StreamOptions) (*ytm.Streams, error) {
	if call == nil {
		return nil
	}

	return func(ctx context.Context, id string, opts ytm.StreamOptions) (*ytm.Streams, error) {
		return p.retryStreams(ctx, func() (*ytm.Streams, error) { return call(ctx, id, opts) })
	}
}

// ytmClient builds the client every network call goes through. The library logs
// recovered parse panics instead of returning an empty list in silence, but only
// when it has a logger.
func ytmClient(log *slog.Logger) *ytm.Client {
	client := ytm.NewClient()
	client.SetLogger(log)

	return client
}

func newYTMHTTPClient() *http.Client {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := tr.Clone()
		cloned.ResponseHeaderTimeout = ytmHeaderTimeout

		return &http.Client{Transport: cloned}
	}

	return &http.Client{
		Transport: &http.Transport{ResponseHeaderTimeout: ytmHeaderTimeout},
	}
}

func newYTMProvider(index *ytmIndex, art *artwork.Store, seamless bool, log *slog.Logger) *ytmProvider {
	if log == nil {
		log = slog.Default()
	}
	p := &ytmProvider{
		index:        index,
		art:          art,
		artists:      newYTMArtistIndex(),
		avatarIDs:    make(map[string]string),
		searchThumbs: newMemThumbLRU(ytmSearchThumbMax),
		sheets:       make(map[string]*ytm.Lyrics),
		log:          log,
		http:         newYTMHTTPClient(),
		seamless:     seamless,
	}
	p.installClient(ytmClient(log))
	p.rotate = p.rotateIdentity

	return p
}

// installClient swaps the backing client under apiMu while leaving any explicit
// test override function fields untouched.
func (p *ytmProvider) installClient(client *ytm.Client) {
	if client != nil {
		client.SetLogger(p.log)
	}
	p.apiMu.Lock()
	defer p.apiMu.Unlock()
	p.client = client
}

// rotateIdentity replaces the anonymous session. A stream refusal is bound to
// the visitor that minted the URL, and the catalogue keeps answering under the
// same visitor, so a new client is the restart the refusal needs. A signed-in
// session is carried over: playback is anonymous either way, but search and the
// library are not.
func (p *ytmProvider) rotateIdentity() {
	p.apiMu.RLock()
	var auth *ytm.AuthState
	if p.client != nil {
		auth = p.client.Auth()
	}
	p.apiMu.RUnlock()

	fresh := ytmClient(p.log)
	if auth != nil {
		fresh.SetAuth(auth)
	}
	p.installClient(fresh)
}

func (p *ytmProvider) Name() string { return "ytm" }

func (p *ytmProvider) Match(ref string) bool { return isYTMRef(ref) }

// Open resolves a reference into a playable Source. A track already cached on
// disk opens directly from the cache without calling YouTube. On a cache miss,
// the stream lookup and artwork fetch happen here on the build worker and the
// audio download runs in Opener, caching completed streams for later replays.
func (p *ytmProvider) Open(ctx context.Context, ref string) (provider.Source, error) {
	if err := ctx.Err(); err != nil {
		return provider.Source{}, err
	}
	id := ytmID(ref)
	if id == "" {
		return provider.Source{}, fmt.Errorf("ytm: %q carries no track id", ref)
	}
	persist := !isNoCacheStream(ctx)

	dlKey := downloadKeyFor(ref)
	if p.downloads != nil && dlKey != "" {
		if dlPath, ok := p.downloads.Path(dlKey); ok {
			if persist {
				p.setOpenCached(ref, true)
			}
			tags := downloadtrack.ReadFileTags(dlPath)
			track := p.trackFor(ref, nil)
			track.Title = firstNonEmpty(track.Title, tags.Title)
			track.Artist = firstNonEmpty(track.Artist, tags.Artist)
			track.Album = firstNonEmpty(track.Album, tags.Album)
			if len(tags.Cover) > 0 {
				track.Thumb = tags.Cover
			} else {
				track = p.hydrateTrackThumb(ctx, ref, track)
			}
			src := ytmSourceMeta(track)
			if len(tags.Cover) > 0 && tags.CoverMIME != "" {
				src.Meta.Tags.CoverMIME = tags.CoverMIME
			}
			src.Opener = func(stop <-chan struct{}) (decode.Decoder, error) {
				if rf, _, ok := p.downloads.Get(dlKey); ok {
					dec, err := openSeekableContainer(rf)
					if err != nil {
						_ = rf.Close()
						return nil, err
					}
					return wrapClosingDecoder(dec, rf), nil
				}
				return p.fetchRemoteDecoder(ctx, stop, ref, id)
			}
			src.Probe = func(mode core.DurationMode) (core.StreamInfo, error) {
				if track.DurationMs > 0 {
					return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: ytmFrames(track.DurationMs)}, nil
				}
				if dec, err := decode.Default.Open(dlPath); err == nil {
					info := dec.Info()
					_ = dec.Close()
					if info.Duration() > 0 {
						return info, nil
					}
				}
				return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: -1}, nil
			}
			return src, nil
		}
	}

	if p.tracks != nil && p.tracks.Has(id) {
		if persist {
			p.setOpenCached(ref, true)
		}
		p.logger().Debug("trackcache: hit", "id", id)
		track := p.hydrateTrackThumb(ctx, ref, p.trackFor(ref, nil))
		// A cached track may have gained art or an album since it was stored,
		// so the pair is refreshed on every hit. PutMeta keeps the download
		// time, so this does not reorder the cached list.
		if err := p.tracks.PutMeta(id, ytmCacheMeta(ref, track)); err != nil {
			p.logger().Debug("trackcache: meta write failed", "id", id, "error", err)
		}
		src := ytmSourceMeta(track)
		var infoMu sync.Mutex
		var openedInfo core.StreamInfo
		recordInfo := func(info core.StreamInfo) {
			info = ytmWithDuration(info, track.DurationMs)
			if info.Duration() <= 0 {
				return
			}
			infoMu.Lock()
			openedInfo = info
			infoMu.Unlock()
			if ms := info.Duration().Milliseconds(); ms > 0 {
				t, _ := p.index.lookup(ref)
				if t.DurationMs <= 0 {
					t.ID = firstNonEmpty(t.ID, id)
					t.DurationMs = ms
					p.index.put(t)
				}
			}
		}
		src.Opener = func(stop <-chan struct{}) (decode.Decoder, error) {
			if rc, _, ok := p.tracks.Get(id); ok {
				if persist {
					p.setOpenCached(ref, true)
				}
				dec, err := openSeekableContainer(rc)
				if err != nil {
					_ = rc.Close()

					return nil, err
				}
				recordInfo(dec.Info())

				return wrapClosingDecoder(dec, rc), nil
			}

			// The file was evicted between Open and Opener; fall back to a
			// fresh remote fetch.
			if persist {
				p.setOpenCached(ref, false)
			}
			p.logger().Debug("trackcache: evicted before open, falling back to network", "id", id)

			dec, err := p.fetchRemoteDecoder(ctx, stop, ref, id)
			if err != nil {
				return nil, err
			}
			recordInfo(dec.Info())

			return dec, nil
		}
		baseProbe := src.Probe
		src.Probe = func(mode core.DurationMode) (core.StreamInfo, error) {
			infoMu.Lock()
			info := openedInfo
			infoMu.Unlock()
			if info.Duration() > 0 {
				return info, nil
			}
			if rc, _, ok := p.tracks.Get(id); ok {
				defer rc.Close()
				if dec, err := openSeekableContainer(rc); err == nil {
					info = dec.Info()
					_ = dec.Close()
					recordInfo(info)
					if info.Duration() > 0 {
						return info, nil
					}
				}
			}
			if baseProbe != nil {
				return baseProbe(mode)
			}

			return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: -1}, nil
		}

		return src, nil
	}

	if persist {
		p.setOpenCached(ref, false)
	}
	if p.tracks != nil {
		p.logger().Debug("trackcache: miss", "id", id)
	}

	calls, err := p.callsFor(ref)
	if err != nil {
		return provider.Source{}, err
	}
	streams, err := calls.resolve(ctx, id)
	if err != nil {
		return provider.Source{}, err
	}
	best, ok := streams.Best()
	if !ok {
		return provider.Source{}, fmt.Errorf("ytm: no audio format for %s", id)
	}

	track := p.hydrateTrackThumb(ctx, ref, p.trackFor(ref, streams))
	src := ytmSourceMeta(track)

	url := best.URL
	expires := best.ExpiresAt
	contentLen := best.ContentLength

	// renew resolves the track again and replaces the signed URL. It is shared by
	// the expiry refresh and the refusal retry, because both need a URL minted
	// under the session that is current now.
	renew := func() (string, time.Time, error) {
		c, err := p.callsFor(ref)
		if err != nil {
			return "", time.Time{}, err
		}
		fresh, err := c.resolve(ctx, id)
		if err != nil {
			return "", time.Time{}, err
		}
		f, ok := fresh.Best()
		if !ok {
			return "", time.Time{}, fmt.Errorf("ytm: no audio format for %s", id)
		}
		url = f.URL
		expires = f.ExpiresAt
		if f.ContentLength > 0 {
			contentLen = f.ContentLength
		}

		return url, expires, nil
	}

	// refresh re-resolves only an expired URL: the streamer calls the opener
	// again on the reopen-and-discard seek fallback and on a decoder swap, so a
	// URL that still works must not cost a request.
	refresh := func() error {
		if expires.IsZero() || !time.Now().After(expires) {
			return nil
		}
		_, _, err := renew()

		return err
	}

	buf := trackcache.NewStreamBuffer(id, p.tracks, p.logger())
	buf.SetPersist(persist)
	buf.SetMeta(ytmCacheMeta(ref, track))
	if persist {
		p.streams.Track(ref, buf)
	}
	if contentLen > 0 {
		buf.SetTotal(contentLen)
	}
	var once sync.Once
	start := func(stop <-chan struct{}) {
		once.Do(func() {
			if err := refresh(); err != nil {
				buf.Finish(err)

				return
			}
			if err := buf.InitFile(); err != nil {
				buf.Finish(err)

				return
			}
			go func() {
				err := p.download(ctx, stop, url, expires, contentLen, ytmMaxTrackBytes, buf, renew)
				buf.Finish(err)
			}()
		})
	}

	if src.Probe == nil {
		src.Probe = func(core.DurationMode) (core.StreamInfo, error) {
			if err := buf.Wait(ctx); err != nil {
				return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: -1}, err
			}
			dec, err := openSeekableBufferDecoder(buf)
			if err != nil {
				return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: -1}, err
			}
			info := ytmWithDuration(dec.Info(), track.DurationMs)
			_ = dec.Close()
			if ms := info.Duration().Milliseconds(); ms > 0 {
				t, _ := p.index.lookup(ref)
				if t.DurationMs <= 0 {
					t.ID = firstNonEmpty(t.ID, id)
					t.DurationMs = ms
					p.index.put(t)
				}
			}

			return info, nil
		}
	}

	if p.seamless && best.Codec == ytm.CodecOpus {
		// Fast start: forward-only while downloading; AAC waits for completion.
		src.Opener = func(stop <-chan struct{}) (decode.Decoder, error) {
			start(stop)
			r, err := buf.Reader()
			if err != nil {
				return nil, err
			}
			dec, err := decode.NewWebMOpusFactory().OpenReader(r)
			if err != nil {
				_ = r.Close()

				return nil, err
			}

			return wrapClosingDecoder(dec, r), nil
		}
		src.Upgrade = func(uctx context.Context) (stream.Opener, error) {
			// The opener normally starts the download already; starting here
			// too keeps a caller that upgrades first from waiting on a body
			// nobody fetched.
			start(nil)
			if err := buf.Wait(uctx); err != nil {
				return nil, err
			}

			return func(<-chan struct{}) (decode.Decoder, error) {
				return openSeekableBufferDecoder(buf)
			}, nil
		}

		return src, nil
	}

	src.Opener = func(stop <-chan struct{}) (decode.Decoder, error) {
		start(stop)
		if err := buf.WaitStop(ctx, stop); err != nil {
			return nil, err
		}

		return openSeekableBufferDecoder(buf)
	}

	return src, nil
}

func (p *ytmProvider) hydrateTrackThumb(ctx context.Context, ref string, track ytmTrack) ytmTrack {
	if len(track.Thumb) == 0 && track.CoverID != "" && p.art != nil {
		if data, _, ok := p.art.Bytes(track.CoverID); ok {
			track.Thumb = data
		}
	}
	if len(track.Thumb) == 0 && track.ThumbnailURL != "" {
		if thumb := p.thumbFor(ctx, track.ThumbnailURL); len(thumb) > 0 {
			track.Thumb = thumb
			if p.art != nil {
				if cid, err := p.art.Put(thumb); err == nil && cid != "" {
					track.CoverID = cid
				}
			}
			p.index.setThumb(ref, thumb)
		}
	}
	p.index.put(track)

	return track
}

func ytmSourceMeta(track ytmTrack) provider.Source {
	src := provider.Source{
		Meta: meta.Meta{
			Tags: meta.Tags{
				Title:  track.Title,
				Artist: track.Artist,
				Album:  track.Album,
			},
		},
	}
	// The now-playing artwork rides in the meta the way a tagged file's does,
	// so the existing cover path needs no special case for a remote track.
	if len(track.Thumb) > 0 {
		src.Meta.Tags.Cover = track.Thumb
		src.Meta.Tags.CoverMIME = http.DetectContentType(track.Thumb)
	}
	if frames := ytmFrames(track.DurationMs); frames >= 0 {
		src.Meta.Stream = core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: frames}
		src.Probe = func(core.DurationMode) (core.StreamInfo, error) {
			return core.StreamInfo{Format: core.CanonicalFormat, TotalFrames: frames}, nil
		}
	}

	return src
}

func (p *ytmProvider) fetchRemoteDecoder(ctx context.Context, stop <-chan struct{}, ref, id string) (decode.Decoder, error) {
	calls, err := p.callsFor(ref)
	if err != nil {
		return nil, err
	}
	streams, err := calls.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	best, ok := streams.Best()
	if !ok {
		return nil, fmt.Errorf("ytm: no audio format for %s", id)
	}
	buf := trackcache.NewStreamBuffer(id, p.tracks, p.logger())
	buf.SetPersist(!isNoCacheStream(ctx))
	buf.SetMeta(ytmCacheMeta(ref, p.trackFor(ref, nil)))
	if err := buf.InitFile(); err != nil {
		buf.Finish(err)

		return nil, err
	}
	renew := func() (string, time.Time, error) {
		c, rerr := p.callsFor(ref)
		if rerr != nil {
			return "", time.Time{}, rerr
		}
		fresh, rerr := c.resolve(ctx, id)
		if rerr != nil {
			return "", time.Time{}, rerr
		}
		f, ok := fresh.Best()
		if !ok {
			return "", time.Time{}, fmt.Errorf("ytm: no audio format for %s", id)
		}

		return f.URL, f.ExpiresAt, nil
	}
	err = p.download(ctx, stop, best.URL, best.ExpiresAt, best.ContentLength, ytmMaxTrackBytes, buf, renew)
	buf.Finish(err)
	if err != nil {
		return nil, err
	}

	return openSeekableBufferDecoder(buf)
}

// ytmWithDuration fills an unknown stream length from the catalogue duration.
// The AAC renditions are 44.1 kHz, and the M4A reader reports those as an
// unknown frame count because their duration is not a whole number of canonical
// frames; a stream that already states a duration is left alone.
func ytmWithDuration(info core.StreamInfo, durationMs int64) core.StreamInfo {
	if info.Duration() <= 0 && durationMs > 0 {
		if info.Format.Rate <= 0 {
			info.Format = core.CanonicalFormat
		}
		info.TotalFrames = ytmFrames(durationMs)
	}

	return info
}

// playlist walks a playlist's pages, flattening each into the rows the service
// caches and queues, and reports the catalogue's own title for the list. The
// walk is bounded so a runaway continuation cannot spin: it stops at the track
// cap, or at the page cap if the catalogue keeps handing back tokens. A nil
// continuation ends it, so a single-page playlist costs one request.
//
// A mix id ("RD…") is walked the same way, but its pages come from the
// watch-next queue: the browse endpoint refuses the type.
func (p *ytmProvider) playlist(ctx context.Context, id string) ([]YTMResult, string, error) {
	return p.playlistWith(ctx, id, p.calls())
}

func (p *ytmProvider) playlistWith(ctx context.Context, id string, calls ytmCalls) ([]YTMResult, string, error) {
	out, name, _, err := p.playlistPageWith(ctx, id, calls)
	return out, name, err
}

func (p *ytmProvider) playlistPageWith(ctx context.Context, id string, calls ytmCalls) ([]YTMResult, string, bool, error) {
	var out []YTMResult
	name := ""
	seen := make(map[string]struct{})
	var cont *ytm.BuiltInContinuation
	load := calls.loadPlaylist
	if ytm.IsMixID(id) {
		load = calls.loadMix
	}
	if load == nil {
		return nil, "", false, fmt.Errorf("ytm: playlist loader unavailable")
	}

	complete := true
	for page := 0; page < ytmPlaylistMaxPages; page++ {
		pl, err := load(ctx, id, cont)
		if err != nil {
			if page > 0 && len(out) > 0 && !errors.Is(err, ytm.ErrSessionExpired) {
				complete = false
				break
			}
			return nil, "", false, err
		}
		if pl == nil {
			break
		}
		// The first page names the list. A continuation page repeats it, and a
		// mix may name a different station per page, so only the first counts.
		if name == "" {
			name = strings.TrimSpace(pl.Name)
		}
		for _, r := range ytmPlaylistResults(pl) {
			if _, ok := seen[r.VideoID]; ok {
				continue
			}
			seen[r.VideoID] = struct{}{}
			out = append(out, r)
			if len(out) >= ytmPlaylistMaxTracks {
				return out, name, pl.Continuation == nil, nil
			}
		}
		if pl.Continuation == nil {
			break
		}
		cont = pl.Continuation
		if page+1 == ytmPlaylistMaxPages {
			complete = false
		}
	}

	return out, name, complete, nil
}

// songRadioPage loads one page of YouTube Music's song radio ("RDAMVM") for
// seedRef, honoring seedRef's owning library session when present.
func (p *ytmProvider) songRadioPage(ctx context.Context, seedRef string, continuation *string) ([]YTMResult, string, error) {
	if p == nil {
		return nil, "", fmt.Errorf("ytm: song radio unavailable")
	}
	id := ytmID(seedRef)
	if id == "" {
		return nil, "", fmt.Errorf("ytm: %q carries no track id", seedRef)
	}
	calls, err := p.callsFor(seedRef)
	if err != nil {
		return nil, "", err
	}
	if calls.songRadio == nil {
		return nil, "", fmt.Errorf("ytm: song radio unavailable")
	}
	data, err := calls.songRadio(ctx, id, continuation, nil)
	if err != nil {
		return nil, "", err
	}
	if data == nil {
		return nil, "", nil
	}

	return ytmSongsToResults(data.Items, ""), data.Continuation, nil
}

// trackFor merges the catalogue metadata already cached for a reference with
// what the stream lookup reported, preferring the catalogue copy: it is the one
// that carries the album and the artwork.
func (p *ytmProvider) trackFor(ref string, streams *ytm.Streams) ytmTrack {
	t, _ := p.index.lookup(ref)
	if p.catalogTrack != nil && (t.CoverID == "" || t.Title == "" || t.Artist == "" || t.Album == "" || t.ThumbnailURL == "" || t.ArtistID == "" || t.MediaKind == "") {
		if cat, ok := p.catalogTrack(ref); ok {
			t.Title = firstNonEmpty(t.Title, cat.Title)
			t.Artist = firstNonEmpty(t.Artist, cat.Artist)
			t.Album = firstNonEmpty(t.Album, cat.Album)
			t.CoverID = firstNonEmpty(t.CoverID, cat.CoverID)
			t.ThumbnailURL = firstNonEmpty(t.ThumbnailURL, cat.ThumbnailURL)
			t.ArtistID = firstNonEmpty(t.ArtistID, cat.ArtistID)
			t.MediaKind = firstNonEmpty(t.MediaKind, cat.MediaKind)
			if t.DurationMs <= 0 {
				t.DurationMs = cat.DurationMs
			}
		}
	}
	if streams != nil {
		t.ID = firstNonEmpty(t.ID, streams.VideoID, ytmID(ref))
		t.Title = firstNonEmpty(t.Title, streams.Title)
		t.Artist = firstNonEmpty(t.Artist, streams.Author)
		if t.DurationMs <= 0 {
			t.DurationMs = streams.DurationMs
		}
	} else {
		t.ID = firstNonEmpty(t.ID, ytmID(ref))
	}

	return t
}

// artistArtFor resolves the avatar URL for a cached track, looking it up and
// caching it on the first ask. It is called from the presence update, off the
// playback path, so the browse round trip never delays a track's start.
func (p *ytmProvider) artistArtFor(ctx context.Context, ref string) string {
	t, ok := p.index.lookup(ref)
	if !ok {
		return ""
	}
	if t.ArtistThumbURL != "" {
		return t.ArtistThumbURL
	}
	url := p.artistArt(ctx, t.ArtistID)
	if url != "" {
		p.index.setArtist(ref, t.ArtistID, url)
	}

	return url
}

// hydrateSongMeta ensures a cached YTM track has its thumbnail URL, artist ID,
// and album populated. When any of those is missing and the watch endpoint has
// not been queried yet, one loadSong call fills all three and backfills SQLite.
func (p *ytmProvider) hydrateSongMeta(ctx context.Context, ref string) ytmTrack {
	t, ok := p.index.lookup(ref)
	if !ok && p.catalogTrack != nil {
		if cat, found := p.catalogTrack(ref); found {
			t = cat
			p.index.put(cat)
			t, _ = p.index.lookup(ref)
		}
	}
	t.ID = firstNonEmpty(t.ID, ytmID(ref))
	if t.ID == "" {
		return t
	}
	if t.AlbumLoaded || (t.ThumbnailURL != "" && t.ArtistID != "" && t.Album != "") {
		return t
	}

	calls, err := p.callsFor(ref)
	if err != nil || calls.loadSong == nil {
		return t
	}
	loadSong := calls.loadSong

	song, err := loadSong(ctx, t.ID)
	if err != nil || song == nil {
		// Leave AlbumLoaded false on a transient failure so a later play retries.
		return t
	}

	t.Title = firstNonEmpty(t.Title, song.Name)
	t.Artist = firstNonEmpty(t.Artist, ytmArtists(song.Artists))
	if refs := ytmArtistRefs(song.Artists); len(refs) > 0 {
		t.Artists = refs
	}
	t.ThumbnailURL = firstNonEmpty(t.ThumbnailURL, ytmThumb(song.Thumbnail))
	t.ArtistID = firstNonEmpty(t.ArtistID, ytmFirstArtistID(song.Artists))
	t.Album = firstNonEmpty(t.Album, ytmAlbum(song.Album))
	t.AlbumLoaded = true
	p.index.put(t)
	if p.saveRemoteMeta != nil {
		p.saveRemoteMeta(ref, t.ThumbnailURL, t.ArtistID, t.Album)
	}

	return t
}

// albumFor returns the album name for a cached track, looking it up once and
// caching the outcome.
func (p *ytmProvider) albumFor(ctx context.Context, ref string) string {
	t, ok := p.index.lookup(ref)
	if !ok {
		return ""
	}
	if t.AlbumLoaded || t.Album != "" {
		return t.Album
	}

	return p.hydrateSongMeta(ctx, ref).Album
}

var ytmInnerTubeBaseURL = "https://music.youtube.com"

func normalizeYTMMediaKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case ytmMediaVideo:
		return ytmMediaVideo
	case ytmMediaSong, "podcast":
		return ytmMediaSong
	default:
		return ytmMediaUnknown
	}
}

func ytmSongMediaKind(t ytm.SongType) string {
	switch t {
	case ytm.SongTypeVideo:
		return ytmMediaVideo
	default:
		return ytmMediaUnknown
	}
}

func classifyInnerTubePlayerMeta(musicVideoType string, thumbs []ytm.Thumbnail) string {
	switch strings.TrimSpace(musicVideoType) {
	case "MUSIC_VIDEO_TYPE_ATV", "MUSIC_VIDEO_TYPE_PODCAST_EPISODE", "MUSIC_VIDEO_TYPE_PRIVATE_VIDEO":
		return ytmMediaSong
	case "":
	default:
		return ytmMediaVideo
	}
	for _, th := range thumbs {
		if th.Width > 0 && th.Height > 0 {
			if th.Width != th.Height {
				return ytmMediaVideo
			}
			return ytmMediaSong
		}
	}
	return ytmMediaUnknown
}

func (p *ytmProvider) cachedMediaKind(ref string) string {
	if p == nil || !isYTMRef(ref) {
		return ytmMediaUnknown
	}
	if p.index != nil {
		if t, ok := p.index.lookup(ref); ok && t.MediaKind != "" {
			return normalizeYTMMediaKind(t.MediaKind)
		}
	}
	if p.catalogTrack != nil {
		if cat, ok := p.catalogTrack(ref); ok && cat.MediaKind != "" {
			kind := normalizeYTMMediaKind(cat.MediaKind)
			if p.index != nil && kind != "" {
				p.index.setMediaKind(ref, kind)
			}
			return kind
		}
	}
	return ytmMediaUnknown
}

func (p *ytmProvider) hasMediaKindResolver() bool {
	if p == nil {
		return false
	}
	p.apiMu.RLock()
	has := p.resolveMediaKind != nil || p.client != nil || p.defaultClient != nil || p.clientResolver != nil || p.loadSong != nil
	p.apiMu.RUnlock()
	return has
}

func (p *ytmProvider) resolveTrackMediaKind(ctx context.Context, ref string) string {
	if p == nil || !isYTMRef(ref) {
		return ytmMediaUnknown
	}
	if cached := p.cachedMediaKind(ref); cached != ytmMediaUnknown {
		return cached
	}
	id := ytmID(ref)
	if id == "" {
		return ytmMediaUnknown
	}

	key := canonicalYTMIndexKey(ref)
	p.mediaKindMu.Lock()
	if p.mediaKindInflight == nil {
		p.mediaKindInflight = make(map[string]*mediaKindCall)
	}
	if call, ok := p.mediaKindInflight[key]; ok {
		p.mediaKindMu.Unlock()
		select {
		case <-call.done:
			return call.kind
		case <-ctx.Done():
			return ytmMediaUnknown
		}
	}
	call := &mediaKindCall{done: make(chan struct{})}
	p.mediaKindInflight[key] = call
	p.mediaKindMu.Unlock()

	defer func() {
		p.mediaKindMu.Lock()
		delete(p.mediaKindInflight, key)
		close(call.done)
		p.mediaKindMu.Unlock()
	}()

	kind := p.queryTrackMediaKind(ctx, ref, id)

	if kind != ytmMediaUnknown {
		if p.index != nil {
			p.index.setMediaKind(ref, kind)
		}
		if p.saveRemoteMediaKind != nil {
			p.saveRemoteMediaKind(ref, kind)
		}
	}
	call.kind = kind
	return kind
}

// verifyTrackMediaKind queries InnerTube directly, bypassing cached media_kind,
// so stale cached misclassifications can be confirmed and healed.
func (p *ytmProvider) verifyTrackMediaKind(ctx context.Context, ref string) string {
	if p == nil || !isYTMRef(ref) {
		return ytmMediaUnknown
	}
	id := ytmID(ref)
	if id == "" {
		return ytmMediaUnknown
	}

	return p.queryTrackMediaKind(ctx, ref, id)
}

func (p *ytmProvider) queryTrackMediaKind(ctx context.Context, ref, id string) string {
	p.apiMu.RLock()
	custom := p.resolveMediaKind
	hasOverrideLoadSong := p.loadSong != nil
	hasClient := p.client != nil || p.defaultClient != nil || p.clientResolver != nil
	p.apiMu.RUnlock()

	switch {
	case custom != nil:
		if k, err := custom(ctx, id); err == nil {
			return normalizeYTMMediaKind(k)
		}
	case hasOverrideLoadSong:
		if calls, err := p.callsFor(ref); err == nil && calls.loadSong != nil {
			if song, lerr := calls.loadSong(ctx, id); lerr == nil && song != nil {
				return ytmSongMediaKind(song.Type)
			}
		}
	case hasClient:
		return p.fetchInnerTubeMediaKind(ctx, id)
	}

	return ytmMediaUnknown
}

func (p *ytmProvider) fetchInnerTubeMediaKind(ctx context.Context, videoID string) string {
	if p == nil || p.http == nil || videoID == "" {
		return ytmMediaUnknown
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"context": map[string]any{
			"client": ytm.GetContextWebRemix(ytm.DefaultHL),
		},
		"videoId":        videoID,
		"contentCheckOk": true,
		"racyCheckOk":    true,
	})
	if err != nil {
		return ytmMediaUnknown
	}

	url := strings.TrimRight(ytmInnerTubeBaseURL, "/") + "/youtubei/v1/player?prettyPrint=false"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return ytmMediaUnknown
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ytm.YtmUserAgent)

	resp, err := p.http.Do(req)
	if err != nil {
		return ytmMediaUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ytmMediaUnknown
	}

	var parsed struct {
		VideoDetails struct {
			MusicVideoType string `json:"musicVideoType"`
			Thumbnail      struct {
				Thumbnails []ytm.Thumbnail `json:"thumbnails"`
			} `json:"thumbnail"`
		} `json:"videoDetails"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&parsed); err != nil {
		return ytmMediaUnknown
	}

	return classifyInnerTubePlayerMeta(parsed.VideoDetails.MusicVideoType, parsed.VideoDetails.Thumbnail.Thumbnails)
}

var ytmThumbRetryBackoff = []time.Duration{
	250 * time.Millisecond,
	750 * time.Millisecond,
}

type ytmHTTPStatusError struct {
	code   int
	status string
}

func (e *ytmHTTPStatusError) Error() string {
	return fmt.Sprintf("ytm: media request returned %s", e.status)
}

func isRetryableThumbErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var statusErr *ytmHTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.code == http.StatusRequestTimeout ||
			statusErr.code == http.StatusTooManyRequests ||
			statusErr.code >= 500
	}
	if errors.Is(err, errYTMRefused) {
		return false
	}
	return true
}

// thumbFor fetches one thumbnail, best effort. Art is decorative, so a failure
// returns nothing rather than failing the track. Transient network/5xx errors
// get bounded retries while 404s immediately fall through to the next candidate.
func (p *ytmProvider) thumbFor(ctx context.Context, url string) []byte {
	cands := thumbCandidates(url)
	if sized, ok := sizedYTMThumbURL(url, artwork.MaxEdge); ok && sized != url {
		cands = append([]string{sized}, cands...)
	}
	for _, cand := range cands {
		for attempt := 0; ; attempt++ {
			if ctx.Err() != nil {
				return nil
			}
			data, err := p.fetch(ctx, nil, cand, ytmMaxThumbBytes)
			if err == nil && len(data) > 0 {
				return data
			}
			if attempt >= len(ytmThumbRetryBackoff) || !isRetryableThumbErr(err) {
				break
			}
			timer := time.NewTimer(ytmThumbRetryBackoff[attempt])
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}
	}

	return nil
}

// ytvStillURL matches video-host still forms (".../vi/ID/NAME.jpg" and
// ".../vi_webp/ID/NAME.webp"), whose filename can be traded for a higher-res
// still. Signed song-artwork and avatar URLs must not be touched.
var (
	ytvStillURL      = regexp.MustCompile(`^(https?://[^/]+)/vi(?:_webp)?/([^/?]+)/[a-z0-9]+\.(?:jpg|webp)(?:[?#].*)?$`)
	googleArtHostRE  = regexp.MustCompile(`(?:^|\.)(?:googleusercontent\.com|ggpht\.com)$`)
	googleArtSizeRE  = regexp.MustCompile(`=(?:w\d+-h\d+|s\d+)([^/?#]*)(?:[?#]|$)`)
)

// sizedYTMThumbURL rewrites a YouTube CDN thumbnail URL to match edge so the
// server can proxy the bytes straight through without decoding or resizing.
func sizedYTMThumbURL(rawURL string, edge int) (string, bool) {
	if rawURL == "" {
		return "", false
	}
	edge = artwork.NormalizeThumbEdge(edge)
	if m := ytvStillURL.FindStringSubmatch(rawURL); m != nil {
		if edge <= 256 {
			return m[1] + "/vi/" + m[2] + "/mqdefault.jpg", true
		}

		return "", false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || !googleArtHostRE.MatchString(strings.ToLower(parsed.Hostname())) {
		return "", false
	}
	loc := googleArtSizeRE.FindStringSubmatchIndex(rawURL)
	if loc == nil {
		return "", false
	}
	tail := rawURL[loc[2]:loc[3]]
	end := loc[1]
	if end > loc[0] && (rawURL[end-1] == '?' || rawURL[end-1] == '#') {
		end--
	}
	var replacement string
	if strings.HasPrefix(rawURL[loc[0]:], "=w") {
		replacement = fmt.Sprintf("=w%d-h%d%s", edge, edge, tail)
	} else {
		replacement = fmt.Sprintf("=s%d%s", edge, tail)
	}

	return rawURL[:loc[0]] + replacement + rawURL[end:], true
}

func isYTMVideoThumb(url string) bool {
	if url == "" {
		return false
	}
	return ytvStillURL.MatchString(url) || strings.Contains(url, "/vi_webp/")
}

// isUpgradedYTMVideoThumb reports whether url already points to a clean
// high-resolution YouTube video still.
func isUpgradedYTMVideoThumb(url string) bool {
	if strings.Contains(url, "?") {
		return false
	}
	return strings.HasSuffix(url, "/maxresdefault.jpg") || strings.HasSuffix(url, "/sddefault.jpg")
}

// thumbCandidates lists the URLs worth trying for one thumbnail, best first.
// A video-category track lists only its feed thumbnails (often letterboxed
// 480x360 hqdefault or signed ?sqp= crops), while the host keeps clean larger
// stills at /vi/ID/maxresdefault.jpg and /vi/ID/sddefault.jpg. Stripping the
// query string is required because YouTube's ?sqp= token is bound to the
// original dimensions and 404s on larger stills. The listed URL stays last.
func thumbCandidates(url string) []string {
	m := ytvStillURL.FindStringSubmatch(url)
	if m == nil {
		return []string{url}
	}
	base := m[1] + "/vi/" + m[2] + "/"
	maxres := base + "maxresdefault.jpg"
	sd := base + "sddefault.jpg"
	if url == maxres {
		return []string{url}
	}
	if url == sd {
		return []string{maxres, sd}
	}
	return []string{maxres, sd, url}
}

// resolveBestThumbURL probes upgraded YouTube video still URLs via HEAD and
// returns the highest-resolution still that exists, falling back to rawURL.
func (p *ytmProvider) resolveBestThumbURL(ctx context.Context, rawURL string) string {
	if rawURL == "" || p == nil || p.http == nil || isUpgradedYTMVideoThumb(rawURL) {
		return rawURL
	}
	cands := thumbCandidates(rawURL)
	if len(cands) <= 1 {
		return rawURL
	}
	for _, cand := range cands[:len(cands)-1] {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, cand, nil)
		if err != nil {
			continue
		}
		resp, err := p.http.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return cand
		}
	}
	return rawURL
}

// errYTMRefused marks a media request the host answered with 403, which
// usually succeeds on a paced retry under the same visitor.
var errYTMRefused = errors.New("ytm: media request refused")

// ytmRefusedWaits paces retries after a media 403. The last attempt rotates
// the session, because a fresh visitor asked for at once is refused as often.
var ytmRefusedWaits = []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}

// ytmRefusedCooldown is the shared pause after a download exhausts its
// retries, so queued tracks wait once instead of each hammering the host.
var ytmRefusedCooldown = 30 * time.Second

// fetch reads one small URL whole into memory through a single ranged GET,
// bounded by limit and ytmHTTPTimeout.
func (p *ytmProvider) fetch(parent context.Context, stop <-chan struct{}, url string, limit int64) ([]byte, error) {
	var data []byte
	err := p.doRange(parent, stop, url, "bytes=0-", ytmHTTPTimeout, func(resp *http.Response) error {
		var rerr error
		data, rerr = io.ReadAll(io.LimitReader(resp.Body, limit+1))

		return rerr
	})
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("ytm: media body exceeds %d bytes", limit)
	}

	return data, nil
}

type ytmByteSink interface {
	SetTotal(int64)
	Append([]byte) error
}

// download streams one URL into buf in bounded Range chunks, stopping at limit
// bytes. Bounded ranges avoid googlevideo's open-ended throttle on long tracks,
// and resuming from offset lets transient chunk errors or a rotated session
// continue without re-fetching earlier bytes.
func (p *ytmProvider) download(
	parent context.Context,
	stop <-chan struct{},
	url string,
	expires time.Time,
	contentLen int64,
	limit int64,
	buf ytmByteSink,
	renew func() (string, time.Time, error),
) error {
	if parent == nil {
		parent = context.Background()
	}

	var offset int64
	total := contentLen
	refusedAttempts := 0
	refuseGen := p.refuseGeneration()
	retries := 0
	chunkSize := p.chunkSize()
	chunk := make([]byte, 64<<10)

	for {
		if err := parent.Err(); err != nil {
			return err
		}
		select {
		case <-stop:
			return context.Canceled
		default:
		}

		if !expires.IsZero() && time.Now().After(expires) && renew != nil {
			nextURL, nextExp, err := renew()
			if err != nil {
				return err
			}
			url = nextURL
			expires = nextExp
		}

		end := offset + chunkSize - 1
		if total > 0 && end >= total {
			end = total - 1
		}
		rangeHdr := fmt.Sprintf("bytes=%d-%d", offset, end)

		var chunkRead int64
		var isPartial bool
		var serverTotal int64

		err := p.doRange(parent, stop, url, rangeHdr, ytmChunkTimeout, func(resp *http.Response) error {
			if resp.StatusCode == http.StatusOK {
				if offset > 0 {
					return fmt.Errorf("ytm: server ignored Range at offset %d", offset)
				}
			} else {
				isPartial = true
				if start, _, crTotal, ok := parseContentRange(resp.Header.Get("Content-Range")); ok {
					if start != offset {
						return fmt.Errorf("ytm: unexpected range start %d, want %d", start, offset)
					}
					serverTotal = crTotal
					if serverTotal > 0 {
						buf.SetTotal(serverTotal)
					}
				}
			}

			for {
				n, rerr := resp.Body.Read(chunk)
				if n > 0 {
					if offset+chunkRead+int64(n) > limit {
						return fmt.Errorf("ytm: media body exceeds %d bytes", limit)
					}
					if werr := buf.Append(chunk[:n]); werr != nil {
						return werr
					}
					chunkRead += int64(n)
				}
				if rerr != nil {
					if errors.Is(rerr, io.EOF) {
						return nil
					}

					return rerr
				}
			}
		})

		if errors.Is(err, errYTMRefused) && renew != nil && refusedAttempts < len(ytmRefusedWaits) {
			attempt := refusedAttempts
			refusedAttempts++
			p.logger().Debug("ytm: stream refused, retrying", "attempt", attempt+1)
			nextURL, nextExp, rerr := p.recoverRefusedAttempt(parent, stop, refuseGen, attempt, renew)
			if rerr != nil {
				return rerr
			}
			url = nextURL
			expires = nextExp
			refuseGen = p.refuseGeneration()

			continue
		}

		if err != nil {
			// Resume partial-content transfers on transient chunk errors so a
			// multi-hour download does not lose minutes of progress; full-body
			// 200 responses are not resumed to avoid duplicating bytes.
			if isPartial && retries < ytmChunkRetries && parent.Err() == nil && !stopClosed(stop) {
				offset += chunkRead
				retries++
				if renew != nil && !expires.IsZero() && time.Now().After(expires) {
					if nextURL, nextExp, rerr := renew(); rerr == nil {
						url = nextURL
						expires = nextExp
					}
				}

				continue
			}

			if errors.Is(err, errYTMRefused) {
				p.noteRefusedExhausted()
			}

			return err
		}

		if !isPartial {
			return nil
		}
		if chunkRead == 0 {
			return io.ErrUnexpectedEOF
		}
		offset += chunkRead
		if total == 0 && serverTotal > 0 {
			total = serverTotal
		}
		if (total > 0 && offset >= total) || (total == 0 && chunkRead < chunkSize) {
			return nil
		}
		retries = 0
	}
}

func (p *ytmProvider) chunkSize() int64 {
	if p != nil && p.chunkBytes > 0 {
		return p.chunkBytes
	}

	return ytmChunkBytes
}

func stopClosed(stop <-chan struct{}) bool {
	if stop == nil {
		return false
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func parseContentRange(hdr string) (start, end, total int64, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(hdr), "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rangePart, totalPart, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, 0, false
	}
	startStr, endStr, found := strings.Cut(rangePart, "-")
	if !found {
		return 0, 0, 0, false
	}
	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	if totalPart != "*" {
		t, err := strconv.ParseInt(totalPart, 10, 64)
		if err != nil {
			return 0, 0, 0, false
		}
		total = t
	}

	return s, e, total, true
}

// refuseGeneration returns the recovery counter a download snapshots on entry.
func (p *ytmProvider) refuseGeneration() uint64 {
	p.refuseMu.Lock()
	defer p.refuseMu.Unlock()

	return p.refuseGen
}

// noteRefusedExhausted starts the shared cooldown after a download gives up.
func (p *ytmProvider) noteRefusedExhausted() {
	p.refuseMu.Lock()
	defer p.refuseMu.Unlock()

	p.refuseUntil = time.Now().Add(ytmRefusedCooldown)
}

// noteRefusedRecovered records a completed recovery for other downloads.
func (p *ytmProvider) noteRefusedRecovered() {
	p.refuseMu.Lock()
	defer p.refuseMu.Unlock()

	p.refuseGen++
}

// rotatePublicClient swaps the anonymous session. Callers hold refuseMu when
// the swap is part of a recovery sequence.
func (p *ytmProvider) rotatePublicClient() {
	p.logger().Warn("ytm: stream refused, starting a new session")
	if p.rotate != nil {
		p.rotate()
	}
}

// waitRefusedSleep sleeps for d unless the parent ends or stop closes first.
func waitRefusedSleep(parent context.Context, stop <-chan struct{}, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-parent.Done():
		return parent.Err()
	case <-stop:
		return context.Canceled
	case <-t.C:
		return nil
	}
}

// refusedWaitLocked returns the attempt wait, stretched over a running
// cooldown it consumes. Caller holds refuseMu.
func (p *ytmProvider) refusedWaitLocked(attempt int) time.Duration {
	wait := ytmRefusedWaits[attempt]
	if !p.refuseUntil.IsZero() {
		if rem := time.Until(p.refuseUntil); rem > wait {
			wait = rem
		}
		p.refuseUntil = time.Time{}
	}

	return wait
}

// paceRefusedRetryLocked waits out the attempt backoff and rotates the
// session on the last attempt. Caller holds refuseMu.
func (p *ytmProvider) paceRefusedRetryLocked(parent context.Context, stop <-chan struct{}, attempt int) error {
	if err := waitRefusedSleep(parent, stop, p.refusedWaitLocked(attempt)); err != nil {
		return err
	}
	if attempt == len(ytmRefusedWaits)-1 {
		p.rotatePublicClient()
	}

	return nil
}

// recoverRefusedAttempt answers one refused chunk under refuseMu. A stale
// seenGen only re-resolves, because another download already recovered.
func (p *ytmProvider) recoverRefusedAttempt(
	parent context.Context,
	stop <-chan struct{},
	seenGen uint64,
	attempt int,
	renew func() (string, time.Time, error),
) (string, time.Time, error) {
	p.refuseMu.Lock()
	defer p.refuseMu.Unlock()

	if p.refuseGen != seenGen {
		if !p.refuseUntil.IsZero() {
			if err := waitRefusedSleep(parent, stop, p.refusedWaitLocked(attempt)); err != nil {
				return "", time.Time{}, err
			}
		}

		return renew()
	}
	if err := p.paceRefusedRetryLocked(parent, stop, attempt); err != nil {
		return "", time.Time{}, err
	}
	url, expires, err := renew()
	if err != nil {
		return "", time.Time{}, err
	}
	p.refuseGen++

	return url, expires, nil
}

// prepareRefusedVideoRetry paces a video refresh after a 403 like audio
// retries do. The caller re-resolves and reports success afterwards.
func (p *ytmProvider) prepareRefusedVideoRetry(ctx context.Context, attempt int) error {
	p.refuseMu.Lock()
	defer p.refuseMu.Unlock()

	return p.paceRefusedRetryLocked(ctx, nil, attempt)
}

// doRange issues one ranged GET bounded by timeout and stop, handing the live
// response to consume. A 403 returns errYTMRefused from the headers alone.
func (p *ytmProvider) doRange(
	parent context.Context,
	stop <-chan struct{},
	url string,
	rangeHdr string,
	timeout time.Duration,
	consume func(*http.Response) error,
) error {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	if stop != nil {
		done := make(chan struct{})
		defer close(done)
		go func() {
			select {
			case <-stop:
				cancel()
			case <-done:
			}
		}()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", rangeHdr)

	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		if resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("%w: %s", errYTMRefused, resp.Status)
		}

		return &ytmHTTPStatusError{code: resp.StatusCode, status: resp.Status}
	}

	return consume(resp)
}

// fetchThumb fills in the artwork of a cached track, so a queue row can draw it
// without a second lookup. It is called off the lock, from the UI thread.
func (p *ytmProvider) fetchThumb(ref string) []byte {
	t, ok := p.index.lookup(ref)
	if !ok {
		return nil
	}
	if len(t.Thumb) > 0 {
		return t.Thumb
	}
	data := p.thumbFor(context.Background(), t.ThumbnailURL)
	if len(data) > 0 {
		p.index.setThumb(ref, data)
	}

	return data
}

// ytmFrames converts a duration in milliseconds to the engine's 48 kHz frame
// domain. An unknown duration is -1, which the engine reports as "not yet
// known" rather than as a zero length track.
func ytmFrames(durationMs int64) int64 {
	if durationMs <= 0 {
		return -1
	}

	return durationMs * ytmSampleRate / 1000
}

// YTMResult is one search hit, flattened for the frontend. Kind is the label a
// row shows; only a song is playable today, and a row says so rather than
// offering a control that does nothing.
type YTMResult struct {
	VideoID    string `json:"videoId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	DurationMs int64  `json:"durationMs"`
	Kind       string `json:"kind"`
	Explicit   bool   `json:"explicit"`
	Thumbnail  string `json:"thumbnail"`
	// ArtistID is the first credited artist's browse id, carried so the
	// presence's avatar lookup has a key without a second search. It is empty
	// when the catalogue named no artist.
	ArtistID  string              `json:"artistId"`
	Artists   []library.ArtistRef `json:"artists,omitempty"`
	Playable  bool                `json:"playable"`
	mediaKind string
}

// ytmResults flattens a search response into the rows the palette shows, songs
// first. A song from the catalogue is playable; an album, artist or playlist is
// listed with its kind and marked not playable, so the palette can show it
// without pretending it can be played. A video is playable too, but it is a
// video, so it sorts after every song.
//
// Order is stable within each bucket, and duplicates are dropped, because the
// same song can appear in more than one shelf.
func ytmResults(res *ytm.SearchResults) []YTMResult {
	if res == nil {
		return nil
	}

	var songs, videos, others []YTMResult
	seen := make(map[string]struct{})

	add := func(r YTMResult, bucket *[]YTMResult) {
		// Dedupe on the item's identity alone, not on the kind: the same song
		// can be offered by a song shelf and a video shelf at once, and both
		// map to one video id. The id is the identity; the title is the
		// fallback for an item the catalogue gave no id.
		key := r.VideoID
		if key == "" {
			key = "\x00" + r.Title
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		*bucket = append(*bucket, r)
	}

	for _, cat := range res.Categories {
		for _, item := range cat.Layout.Items {
			switch it := item.(type) {
			case *ytm.Song:
				if it == nil {
					continue
				}
				thumb := ytmThumb(it.Thumbnail)
				isVideo := it.Type == ytm.SongTypeVideo || (it.Type == "" && isYTMVideoThumb(thumb))
				r := YTMResult{
					VideoID:    ytm.CleanSongID(it.ID),
					Title:      it.Name,
					Artist:     ytmArtists(it.Artists),
					Album:      ytmAlbum(it.Album),
					DurationMs: it.DurationMs,
					Kind:       "Song",
					Explicit:   it.IsExplicit,
					Thumbnail:  thumb,
					ArtistID:   ytmFirstArtistID(it.Artists),
					Artists:    ytmArtistRefs(it.Artists),
					Playable:   true,
				}
				if isVideo {
					r.Kind = "Video"
					r.mediaKind = ytmMediaVideo
					add(r, &videos)

					continue
				}
				add(r, &songs)
			case *ytm.Playlist:
				if it == nil {
					continue
				}
				kind := "Playlist"
				if it.Type == ytm.PlaylistTypeAlbum {
					kind = "Album"
				}
				add(YTMResult{
					VideoID:   it.ID,
					Title:     it.Name,
					Artist:    ytmArtists(it.Artists),
					Kind:      kind,
					Thumbnail: ytmThumb(it.Thumbnail),
				}, &others)
			case *ytm.Artist:
				if it == nil {
					continue
				}
				add(YTMResult{
					VideoID:   it.ID,
					Title:     it.Name,
					Kind:      "Artist",
					Thumbnail: ytmThumb(it.Thumbnail),
				}, &others)
			}
		}
	}

	out := make([]YTMResult, 0, len(songs)+len(videos)+len(others))
	out = append(out, songs...)
	out = append(out, videos...)

	return append(out, others...)
}

// ytmPlaylistID extracts a playlist id from the input a listener gives: the
// share URL they copy, a "VL"-prefixed browse id, or a bare id. It returns ""
// when nothing usable is there.
func ytmPlaylistID(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	// A share URL carries the id as its list= parameter; the query string is
	// the only place the id is guaranteed to be, so it is read first.
	if i := strings.Index(input, "list="); i != -1 {
		input = input[i+len("list="):]
		if j := strings.IndexByte(input, '&'); j != -1 {
			input = input[:j]
		}
	}
	// CleanPlaylistID strips the "MPSP" prefix the editor uses; the browse
	// call adds "VL" itself, so a bare id is exactly what LoadPlaylist wants.
	return ytm.CleanPlaylistID(strings.TrimSpace(input))
}

// ytmPlaylistResults flattens a loaded playlist's tracks into the same rows a
// search yields, so the catalogue index and the queue share one shape. Order is
// the catalogue's, and a repeated id is kept once: a playlist can list a track
// twice, but the queue should not.
func ytmPlaylistResults(p *ytm.Playlist) []YTMResult {
	if p == nil {
		return nil
	}
	fallbackAlbum := ""
	if p.Type == ytm.PlaylistTypeAlbum {
		// An album's tracks often carry no per-track album credit; the
		// playlist name is the album, which is a fact, not a guess.
		fallbackAlbum = strings.TrimSpace(p.Name)
	}

	return ytmSongsToResults(p.Items, fallbackAlbum)
}

func ytmSongsToResults(items []ytm.Song, fallbackAlbum string) []YTMResult {
	out := make([]YTMResult, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		id := ytm.CleanSongID(it.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		album := ytmAlbum(it.Album)
		if album == "" {
			album = fallbackAlbum
		}
		thumb := ytmThumb(it.Thumbnail)
		kind := "Song"
		mediaKind := ytmMediaUnknown
		if it.Type == ytm.SongTypeVideo || (it.Type == "" && isYTMVideoThumb(thumb)) {
			kind = "Video"
			mediaKind = ytmMediaVideo
		}
		out = append(out, YTMResult{
			VideoID:    id,
			Title:      it.Name,
			Artist:     ytmArtists(it.Artists),
			Album:      album,
			DurationMs: it.DurationMs,
			Kind:       kind,
			Explicit:   it.IsExplicit,
			Thumbnail:  thumb,
			ArtistID:   ytmFirstArtistID(it.Artists),
			Artists:    ytmArtistRefs(it.Artists),
			Playable:   true,
			mediaKind:  mediaKind,
		})
	}

	return out
}

// ytmArtists joins the credited artists, dropping blanks so a partly populated
// credit does not render a dangling separator.
func ytmArtists(artists []ytm.Artist) string {
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		if name := strings.TrimSpace(a.Name); name != "" {
			names = append(names, name)
		}
	}

	return strings.Join(names, ", ")
}

// ytmFirstArtistID returns the browse id of the first credited artist, which is
// the key an avatar lookup uses. It is empty when no credit carries an id.
func ytmFirstArtistID(artists []ytm.Artist) string {
	for _, a := range artists {
		if id := strings.TrimSpace(a.ID); id != "" {
			return id
		}
	}

	return ""
}

// ytmArtistRefs returns the ordered structured artist credits with non-empty names.
func ytmArtistRefs(artists []ytm.Artist) []library.ArtistRef {
	if len(artists) == 0 {
		return nil
	}
	out := make([]library.ArtistRef, 0, len(artists))
	for _, a := range artists {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		out = append(out, library.ArtistRef{
			Name: name,
			ID:   strings.TrimSpace(a.ID),
		})
	}
	if len(out) == 0 {
		return nil
	}

	return out
}

func ytmAlbum(album *ytm.Playlist) string {
	if album == nil {
		return ""
	}

	return strings.TrimSpace(album.Name)
}

func ytmThumb(t *ytm.ThumbnailProvider) string {
	if t == nil {
		return ""
	}

	return t.GetThumbnailURL(ytm.ThumbnailQualityHigh)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}

	return ""
}

type memThumb struct {
	key  string
	data []byte
	mime string
}

type memThumbLRU struct {
	cap   int
	order *list.List
	items map[string]*list.Element
}

func newMemThumbLRU(capacity int) *memThumbLRU {
	return &memThumbLRU{
		cap:   capacity,
		order: list.New(),
		items: make(map[string]*list.Element, capacity),
	}
}

func (c *memThumbLRU) get(key string) ([]byte, string, bool) {
	if elem, ok := c.items[key]; ok {
		c.order.MoveToFront(elem)
		v := elem.Value.(*memThumb)

		return v.data, v.mime, true
	}

	return nil, "", false
}

func (c *memThumbLRU) put(key string, data []byte, mime string) {
	if elem, ok := c.items[key]; ok {
		v := elem.Value.(*memThumb)
		v.data = data
		v.mime = mime
		c.order.MoveToFront(elem)

		return
	}
	if c.order.Len() >= c.cap {
		if back := c.order.Back(); back != nil {
			c.order.Remove(back)
			delete(c.items, back.Value.(*memThumb).key)
		}
	}
	elem := c.order.PushFront(&memThumb{key: key, data: data, mime: mime})
	c.items[key] = elem
}

// searchThumbBytes fetches a search result thumbnail into the bounded in-memory
// LRU without writing to artwork.Store on disk. When YouTube's CDN supports
// the requested edge directly, the bytes are cached verbatim without decoding
// or resizing.
func (p *ytmProvider) searchThumbBytes(ctx context.Context, ref, rawURL string, edge int) ([]byte, string, bool) {
	if ref == "" || rawURL == "" {
		return nil, "", false
	}
	edge = artwork.NormalizeThumbEdge(edge)
	key := ref + "@" + strconv.Itoa(edge)

	p.searchThumbMu.Lock()
	if p.searchThumbs == nil {
		p.searchThumbs = newMemThumbLRU(ytmSearchThumbMax)
	}
	if data, mime, ok := p.searchThumbs.get(key); ok {
		p.searchThumbMu.Unlock()
		p.logger().Debug("artwork: search thumb hit", "ref", ref, "edge", edge)

		return data, mime, true
	}
	p.searchThumbMu.Unlock()

	var encoded []byte
	var mime string
	if sizedURL, ok := sizedYTMThumbURL(rawURL, edge); ok {
		if raw, err := p.fetch(ctx, nil, sizedURL, ytmMaxThumbBytes); err == nil && len(raw) > 0 {
			encoded = raw
			mime = http.DetectContentType(raw)
		}
	}
	if len(encoded) == 0 {
		raw := p.thumbFor(ctx, rawURL)
		if len(raw) == 0 {
			return nil, "", false
		}
		encoded = raw
		mime = http.DetectContentType(raw)
		if img, err := artwork.Decode(raw); err == nil {
			if out, m, err := artwork.Encode(artwork.Resize(img, edge)); err == nil {
				encoded = out
				mime = m
			}
		}
	}

	p.searchThumbMu.Lock()
	p.searchThumbs.put(key, encoded, mime)
	p.searchThumbMu.Unlock()
	p.logger().Debug("artwork: search thumb cached in memory", "ref", ref, "edge", edge, "bytes", len(encoded))

	return encoded, mime, true
}

func (p *ytmProvider) setOpenCached(ref string, cached bool) {
	if p == nil || ref == "" {
		return
	}
	p.openCachedMu.Lock()
	if p.openCached == nil {
		p.openCached = make(map[string]bool)
	}
	if len(p.openCached) > 64 {
		clear(p.openCached)
	}
	p.openCached[ref] = cached
	p.openCachedMu.Unlock()
}

func (p *ytmProvider) lastOpenCached(ref string) (bool, bool) {
	if p == nil || ref == "" {
		return false, false
	}
	p.openCachedMu.Lock()
	cached, ok := p.openCached[ref]
	p.openCachedMu.Unlock()

	return cached, ok
}

type ytmFileSink struct {
	f          *os.File
	title      string
	written    int64
	total      int64
	onProgress func(title string, downloaded, total int64)
}

func (s *ytmFileSink) SetTotal(total int64) {
	if total <= 0 {
		return
	}
	s.total = total
	if s.onProgress != nil {
		s.onProgress(s.title, s.written, s.total)
	}
}

func (s *ytmFileSink) Append(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if _, err := s.f.Write(p); err != nil {
		return err
	}
	s.written += int64(len(p))
	if s.onProgress != nil {
		s.onProgress(s.title, s.written, s.total)
	}

	return nil
}

// DownloadTrack resolves metadata, cover art, and audio for req.Ref, embeds
// the tags inside the audio container (remuxing WebM Opus into Ogg Opus), and
// saves the file into req.Dst without going through trackcache.
func (p *ytmProvider) DownloadTrack(ctx context.Context, req TrackDownloadRequest) error {
	if p == nil || req.Dst == nil {
		return errors.New("ytm: download unavailable")
	}
	_, libID, id, ok := library.ParseRemoteRef(req.Ref)
	if !ok || id == "" {
		id = ytmID(req.Ref)
	}
	libID = firstNonEmpty(libID, req.LibraryID)
	if id == "" {
		return fmt.Errorf("ytm: %q carries no track id", req.Ref)
	}

	track := p.trackFor(req.Ref, nil)
	if track.Title == "" && p.catalogTrack != nil {
		if cat, found := p.catalogTrack(req.Ref); found {
			track = cat
			p.index.put(cat)
		}
	}
	if p.tracks != nil {
		if cm, ok := p.tracks.Meta(id); ok {
			track.Title = firstNonEmpty(track.Title, cm.Title)
			track.Artist = firstNonEmpty(track.Artist, cm.Artist)
			track.Album = firstNonEmpty(track.Album, cm.Album)
			track.CoverID = firstNonEmpty(track.CoverID, cm.CoverID)
			track.ThumbnailURL = firstNonEmpty(track.ThumbnailURL, cm.ThumbnailURL)
			track.MediaKind = firstNonEmpty(track.MediaKind, cm.MediaKind)
			if track.DurationMs <= 0 {
				track.DurationMs = cm.DurationMs
			}
			p.index.put(track)
		}
	}

	if p.tracks != nil {
		if rc, cachedSize, ok := p.tracks.Get(id); ok {
			if track.Title == "" || track.Artist == "" || (track.CoverID == "" && track.ThumbnailURL == "") {
				track = p.hydrateSongMeta(ctx, req.Ref)
			}
			if len(track.Thumb) == 0 && track.CoverID != "" && p.art != nil {
				if data, _, found := p.art.Bytes(track.CoverID); found {
					track.Thumb = data
				}
			}
			if len(track.Thumb) == 0 {
				track = p.hydrateTrackThumb(ctx, req.Ref, track)
			}
			fallbackExt := cachedReaderExt(rc, ".webm")
			tmpPath, cerr := copyReaderToTemp(ctx, rc, cachedSize, 0, req.Dst.Dir(), ".molow-ytm-*", track.Title, req.OnProgress)
			_ = rc.Close()
			if cerr == nil {
				rawExt := detectCachedAudioExt(tmpPath, fallbackExt)
				var coverMIME string
				if len(track.Thumb) > 0 {
					coverMIME = http.DetectContentType(track.Thumb)
				}
				dmeta := downloadtrack.TrackMeta{
					Title:      track.Title,
					Artist:     track.Artist,
					Album:      track.Album,
					DurationMs: track.DurationMs,
					Cover:      track.Thumb,
					CoverMIME:  coverMIME,
				}
				if ferr := finalizeDownloadedTrack(req.Ref, libID, req.Folder, rawExt, tmpPath, dmeta, req.Dst); ferr == nil {
					p.logger().Info("downloadtrack: copied from cache", "ref", req.Ref, "folder", req.Folder)
					return nil
				} else {
					p.logger().Debug("downloadtrack: cached copy unusable, falling back to network", "ref", req.Ref, "error", ferr)
				}
			} else if tmpPath != "" {
				_ = os.Remove(tmpPath)
			}
		}
	}

	track = p.hydrateSongMeta(ctx, req.Ref)

	calls, err := p.callsFor(req.Ref)
	if err != nil {
		return err
	}
	streams, err := calls.resolve(ctx, id)
	if err != nil {
		return err
	}
	best, ok := streams.Best()
	if !ok {
		return fmt.Errorf("ytm: no audio format for %s", id)
	}
	track = p.hydrateTrackThumb(ctx, req.Ref, p.trackFor(req.Ref, streams))

	url := best.URL
	expires := best.ExpiresAt
	contentLen := best.ContentLength
	renew := func() (string, time.Time, error) {
		c, rerr := p.callsFor(req.Ref)
		if rerr != nil {
			return "", time.Time{}, rerr
		}
		fresh, rerr := c.resolve(ctx, id)
		if rerr != nil {
			return "", time.Time{}, rerr
		}
		f, ok := fresh.Best()
		if !ok {
			return "", time.Time{}, fmt.Errorf("ytm: no audio format for %s", id)
		}
		url = f.URL
		expires = f.ExpiresAt
		if f.ContentLength > 0 {
			contentLen = f.ContentLength
		}

		return url, expires, nil
	}

	rawExt := ".webm"
	if best.Codec == ytm.CodecAAC {
		rawExt = ".m4a"
	}
	tmp, err := os.CreateTemp(req.Dst.Dir(), ".molow-ytm-*"+rawExt)
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupPath := tmpPath
	defer func() {
		if cleanupPath != "" {
			_ = os.Remove(cleanupPath)
		}
	}()

	sink := &ytmFileSink{
		f:          tmp,
		title:      track.Title,
		total:      contentLen,
		onProgress: req.OnProgress,
	}
	if req.OnProgress != nil {
		req.OnProgress(track.Title, 0, contentLen)
	}
	dlErr := p.download(ctx, ctx.Done(), url, expires, contentLen, ytmMaxTrackBytes, sink, renew)
	closeErr := tmp.Close()
	if dlErr != nil {
		return dlErr
	}
	if closeErr != nil {
		return closeErr
	}
	cleanupPath = ""

	var coverMIME string
	if len(track.Thumb) > 0 {
		coverMIME = http.DetectContentType(track.Thumb)
	}
	dmeta := downloadtrack.TrackMeta{
		Title:      track.Title,
		Artist:     track.Artist,
		Album:      track.Album,
		DurationMs: track.DurationMs,
		Cover:      track.Thumb,
		CoverMIME:  coverMIME,
	}
	return finalizeDownloadedTrack(req.Ref, libID, req.Folder, rawExt, tmpPath, dmeta, req.Dst)
}

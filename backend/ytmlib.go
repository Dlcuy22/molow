package backend

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlcuy22/molow/internal/library"
	libhome "github.com/dlcuy22/molow/internal/library/home"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

const (
	ytmLikedPlaylistRemoteID = "LM"
	ytmTickInterval          = 15 * time.Minute
	ytmFocusStaleAge         = 5 * time.Minute
	ytmOpenStaleAge          = 10 * time.Minute
	ytmStage1TTL             = 30 * time.Minute
	ytmTracksStaleAge        = 1 * time.Hour
	ytmBackoffInitial        = 1 * time.Minute
	ytmBackoffMax            = 1 * time.Hour
	ytmTombstoneTTL          = 10 * time.Minute
	ytmHydrateWorkers        = 2
	ytmMaxLikedSongs         = 1000
	ytmMaxPlaylistPages      = 20
)

type ytmAccountOps struct {
	getAccounts             func(context.Context) ([]ytm.Account, error)
	loadLikedPlaylist       func(context.Context) ([]YTMResult, bool, error)
	getLikedSongs           func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error)
	getLikedSongsCont       func(context.Context, string) ([]ytm.Song, *ytm.BuiltInContinuation, error)
	getLibraryPlaylists     func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error)
	getLibraryPlaylistsCont func(context.Context, string) ([]ytm.Playlist, *ytm.BuiltInContinuation, error)
	loadPlaylist            func(context.Context, string) ([]YTMResult, string, error)
	setSongLiked            func(context.Context, string, ytm.SongLikedStatus) error
	setPlaylistSaved        func(context.Context, string, bool) error
	createPlaylist          func(context.Context, ytm.CreatePlaylistOptions) (string, error)
	addSongsToPlaylist      func(context.Context, string, []string, ytm.DedupeMode) error
	loadPlaylistForEdit     func(context.Context, string) (*ytm.Playlist, error)
	editPlaylist            func(context.Context, string, []ytm.PlaylistEditAction) error
	deletePlaylist          func(context.Context, string) error
	getAddToPlaylistTargets func(context.Context, string) ([]ytm.AddToPlaylistTarget, error)
	getHistory              func(context.Context) ([]ytm.HistoryEntry, bool, error)
	sendFeedback            func(context.Context, ...string) error
	markWatched             func(context.Context, string) error
}

func (s *PlayerService) ytmAccountClient(libraryID string) (*ytm.Client, error) {
	return s.ytmManager().accountClient(libraryID)
}

func (s *PlayerService) accountOps(client *ytm.Client) ytmAccountOps {
	ops := ytmAccountOps{
		loadPlaylist: func(ctx context.Context, id string) ([]YTMResult, string, error) {
			p := s.ytmManager().activeProvider()
			if p == nil {
				return nil, "", fmt.Errorf("ytm: provider unavailable")
			}
			if client != nil {
				return p.playlistWith(ctx, id, callsFromClient(client, s.logger()))
			}
			return p.playlist(ctx, id)
		},
	}
	if client != nil {
		ops.loadLikedPlaylist = func(ctx context.Context) ([]YTMResult, bool, error) {
			p := s.ytmManager().activeProvider()
			if p == nil {
				return nil, false, fmt.Errorf("ytm: provider unavailable")
			}
			rows, _, complete, err := p.playlistPageWith(ctx, ytmLikedPlaylistRemoteID, callsFromClient(client, s.logger()))
			if err != nil {
				if !client.SignedIn() {
					return nil, false, ytm.ErrSessionExpired
				}
				return nil, false, err
			}
			if !client.SignedIn() {
				return nil, false, ytm.ErrSessionExpired
			}
			return rows, complete, nil
		}
		ops.getAccounts = client.GetAccounts
		ops.getLikedSongs = client.GetLikedSongs
		ops.getLikedSongsCont = client.GetLikedSongsContinuation
		ops.getLibraryPlaylists = client.GetLibraryPlaylists
		ops.getLibraryPlaylistsCont = client.GetLibraryPlaylistsContinuation
		ops.setSongLiked = client.SetSongLiked
		ops.setPlaylistSaved = client.SetPlaylistSaved
		ops.createPlaylist = client.CreatePlaylist
		ops.addSongsToPlaylist = client.AddSongsToPlaylistOpts
		ops.loadPlaylistForEdit = func(ctx context.Context, id string) (*ytm.Playlist, error) {
			return client.LoadPlaylist(ctx, id, nil, nil, nil, false)
		}
		ops.editPlaylist = client.EditPlaylist
		ops.deletePlaylist = client.DeleteAccountPlaylist
		ops.getAddToPlaylistTargets = client.GetAddToPlaylistTargets
		ops.getHistory = client.GetHistory
		ops.sendFeedback = client.SendFeedback
		ops.markWatched = client.MarkSongAsWatched
	}
	if s.ytmOpsOverride != nil {
		s.ytmOpsOverride(&ops)
	}
	return ops
}

func ytmLibraryID(channelID string) string {
	id := strings.TrimSpace(channelID)
	if id == "" {
		return "ytm_default"
	}
	return "ytm_" + id
}

func isYTMBuiltInLikedID(remoteID string) bool {
	return remoteID == ytmLikedPlaylistRemoteID || remoteID == "VLLM"
}

// ytmSource adapts a signed-in YouTube Music account and its SQLite mirror to
// the shared library.Source contract.
type ytmSource struct {
	svc    *PlayerService
	store  *sqlite.Store
	id     string
	syncer *ytmSyncer

	hydrateMu  sync.Mutex
	inFlight   map[string]chan struct{}
	refreshing map[string]bool

	homeMu      sync.Mutex
	homeFetchMu sync.Mutex
	homeCache   *ytmHomeCacheEntry
	homeGenres  *ytmGenreCache
	homeDeps    *ytmHomeDeps
}

func newYTMSource(svc *PlayerService, store *sqlite.Store, id string) *ytmSource {
	src := &ytmSource{
		svc:        svc,
		store:      store,
		id:         id,
		inFlight:   make(map[string]chan struct{}),
		refreshing: make(map[string]bool),
		homeGenres: newYTMGenreCache(),
	}
	if svc != nil {
		src.syncer = newYTMSyncer(src.syncCtx(nil), ytmSyncerConfig{
			id: id,
			lastSyncFn: func() int64 {
				if src.store == nil {
					return 0
				}
				at, _ := src.store.SyncTime(id, "playlists")
				return at
			},
			canSyncFn: func() bool {
				if src.isExpired() {
					return false
				}
				_, err := svc.ytmAccountClient(id)
				return err == nil || svc.ytmOpsOverride != nil
			},
			runFn: func(ctx context.Context) error {
				return svc.runYTMLibrarySync(ctx, id)
			},
			onErrorFn: func() {
				svc.emit(eventLibrary, LibraryProgress{LibraryID: id, State: "error"})
			},
		})
	}
	return src
}

func (s *PlayerService) registerYTM(row library.Library) *ytmSource {
	s.libMu.Lock()
	old, _ := s.libs[row.ID].(*ytmSource)
	s.libMu.Unlock()
	if old != nil {
		old.syncer.stop()
	}

	src := newYTMSource(s, s.libStore, row.ID)
	s.libMu.Lock()
	s.libs[row.ID] = src
	s.libMu.Unlock()
	return src
}

func (s *PlayerService) stopYTMSyncers() {
	s.libMu.Lock()
	var syncers []*ytmSyncer
	for _, srcAny := range s.libs {
		if src, ok := srcAny.(*ytmSource); ok && src.syncer != nil {
			syncers = append(syncers, src.syncer)
		}
	}
	s.libMu.Unlock()
	for _, syn := range syncers {
		syn.stop()
	}
}

func (s *PlayerService) triggerYTMSync(libraryID string, kind syncTrigger) {
	if src, ok := s.librarySource(libraryID); ok {
		if ytmSrc, ok := src.(*ytmSource); ok && ytmSrc.syncer != nil {
			ytmSrc.syncer.trigger(kind)
		}
	}
}

// notifyWindowFocused triggers a staleness-gated pull for signed-in YTM
// libraries and watched remote playlists in local libraries when the app window
// regains focus.
func (s *PlayerService) notifyWindowFocused() {
	s.libMu.Lock()
	var syncers []*ytmSyncer
	for _, srcAny := range s.libs {
		if src, ok := srcAny.(*ytmSource); ok && src.syncer != nil {
			syncers = append(syncers, src.syncer)
		}
	}
	for _, syn := range s.localSyncers {
		if syn != nil {
			syncers = append(syncers, syn)
		}
	}
	s.libMu.Unlock()
	for _, syn := range syncers {
		syn.trigger(syncTriggerFocus)
	}
}

// ensureYTMLibrary upserts the KindYTM library row for creds, stores its
// encrypted credentials, and registers its source runtime.
func (s *PlayerService) ensureYTMLibrary(creds *Credentials) (string, error) {
	if creds == nil {
		return "", ErrNoCredentials
	}
	s.libMu.Lock()
	store := s.libStore
	s.libMu.Unlock()
	if store == nil {
		return "", fmt.Errorf("library: store is not available")
	}

	id := ytmLibraryID(creds.ChannelID)
	credID := ""
	if existing, err := store.LibraryRow(id); err == nil && existing.CredentialID != "" {
		credID = existing.CredentialID
	} else if cid, err := newCredentialID(); err == nil {
		credID = cid
	}
	cs, csErr := s.credentials()
	if csErr == nil && credID != "" {
		if err := cs.Save(credID, library.KindYTM, creds); err != nil {
			return "", err
		}
	}

	name := firstNonEmpty(strings.TrimSpace(creds.Name), strings.TrimSpace(creds.Email), "YouTube Music")
	row, err := store.AddLibraryRow(sqlite.LibraryRow{
		Library: library.Library{
			ID:          id,
			Kind:        library.KindYTM,
			Name:        name,
			Description: "YouTube Music account",
			Status:      library.StatusReady,
		},
		AccountID:    creds.ChannelID,
		CredentialID: credID,
		Config:       encodeYTMConfig(creds),
	})
	if err != nil {
		return "", err
	}
	_, _, _ = s.ytmManager().installSessionCredentials(row, creds)
	s.registerYTM(row.Library)
	return row.ID, nil
}

func (s *PlayerService) isScanningLibrary(id string) bool {
	s.libMu.Lock()
	defer s.libMu.Unlock()
	return s.scanning[id]
}

func (y *ytmSource) syncCtx(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	if y.svc != nil && y.svc.ctx != nil {
		return y.svc.ctx
	}
	return context.Background()
}

// CanRefresh reports that a YTM account library can always manually sync.
func (y *ytmSource) CanRefresh() bool { return true }

func (y *ytmSource) session() *ytmSession {
	if y == nil || y.svc == nil {
		return nil
	}
	return y.svc.ytmManager().session(y.id)
}

func (y *ytmSource) isGuest() bool {
	if y == nil || y.svc == nil {
		return false
	}
	return y.svc.ytmManager().isGuestLibrary(y.id)
}

func (y *ytmSource) isExpired() bool {
	sess := y.session()
	return sess != nil && sess.authExpired.Load()
}

func (y *ytmSource) markExpired() {
	if sess := y.session(); sess != nil {
		sess.authExpired.Store(true)
	}
}

func (y *ytmSource) Describe(context.Context) (library.Library, error) {
	lib, err := y.store.Library(y.id)
	if err != nil {
		return library.Library{ID: y.id, Kind: library.KindYTM}, err
	}
	lib.Kind = library.KindYTM
	lib.Capabilities = library.CapabilitiesOf(y)

	sess := y.session()
	var (
		signedIn   bool
		sessionErr string
	)
	if sess != nil {
		sess.mu.RLock()
		signedIn = sess.signedIn
		sessionErr = sess.sessionErr
		sess.mu.RUnlock()
	}

	switch {
	case y.svc.isScanningLibrary(y.id):
		lib.Status = library.StatusScanning
	case y.isGuest():
		lib.Status = library.StatusReady
	case sess != nil && sess.authExpired.Load():
		lib.Status = library.StatusExpired
		lib.Message = "YouTube Music session expired. Sign in again to sync or edit."
	case sessionErr != "":
		lib.Status = library.StatusError
		lib.Message = sessionErr
	case !signedIn:
		lib.Status = library.StatusSignedOut
		lib.Message = "Signed out. Browsing cached library."
	default:
		if until, lastErr := y.syncer.backoffStatus(); lastErr != nil && until.After(time.Now()) {
			mins := int(math.Ceil(until.Sub(time.Now()).Minutes()))
			if mins < 1 {
				mins = 1
			}
			lib.Status = library.StatusError
			lib.Message = fmt.Sprintf("Couldn't sync with YouTube Music · retrying in %d min", mins)
		} else {
			lib.Status = library.StatusReady
		}
	}
	return lib, nil
}

func (y *ytmSource) Feed(ctx context.Context, tab, cursor string, limit int) (library.Page, error) {
	offset, _ := strconv.Atoi(cursor)
	if limit <= 0 {
		limit = 60
	}

	switch {
	case tab == "all":
		y.maybeRefreshIfStale()
		playlists, err := y.store.Playlists(y.id)
		if err != nil {
			return library.Page{}, err
		}
		albums, total, err := y.store.Albums(y.id, limit, offset)
		if err != nil {
			return library.Page{}, err
		}
		shelves := make([]library.Shelf, 0, 2)
		if len(playlists) > 0 {
			shelves = append(shelves, library.Shelf{
				ID: "playlists", Title: "Playlists", Layout: "grid", Kind: "playlists",
				Playlists: playlists, Total: len(playlists),
			})
		}
		shelves = append(shelves, library.Shelf{
			ID: "albums", Title: "Albums", Layout: "grid", Kind: "albums",
			Albums: albums, Total: total, Cursor: ytmNextCursor(offset+len(albums), total),
		})
		return library.Page{Shelves: shelves}, nil

	case tab == "" || tab == "home":
		return y.homePage(ctx, limit)

	case tab == "tracks":
		items, total, err := y.store.Tracks(y.id, limit, offset)
		if err != nil {
			return library.Page{}, err
		}
		return library.Page{Shelves: []library.Shelf{{
			ID: "tracks", Title: "Songs", Layout: "list", Kind: "tracks",
			Items: items, Total: total, Cursor: ytmNextCursor(offset+len(items), total),
		}}}, nil

	case tab == "albums":
		albums, total, err := y.store.Albums(y.id, limit, offset)
		if err != nil {
			return library.Page{}, err
		}
		return library.Page{Shelves: []library.Shelf{{
			ID: "albums", Title: "Albums", Layout: "grid", Kind: "albums",
			Albums: albums, Total: total, Cursor: ytmNextCursor(offset+len(albums), total),
		}}}, nil

	case tab == "artists":
		artists, total, err := y.store.Artists(y.id, limit, offset)
		if err != nil {
			return library.Page{}, err
		}
		// Enrich from already-cached avatars only. The feed stays off the
		// network; a card that needs its picture resolves it lazily instead.
		for i := range artists {
			if artists[i].BrowseID == "" || y.svc == nil || y.svc.ytmProv == nil {
				continue
			}
			if url, ok := y.svc.ytmProv.cachedArtistArt(artists[i].BrowseID); ok && url != "" {
				artists[i].ImageURL = url
			}
		}
		return library.Page{Shelves: []library.Shelf{{
			ID: "artists", Title: "Artists", Layout: "grid", Kind: "artists",
			Artists: artists, Total: total, Cursor: ytmNextCursor(offset+len(artists), total),
		}}}, nil

	case tab == "playlists":
		list, err := y.store.Playlists(y.id)
		if err != nil {
			return library.Page{}, err
		}
		return library.Page{Shelves: []library.Shelf{{
			ID: "playlists", Title: "Playlists", Layout: "grid", Kind: "playlists",
			Playlists: list, Total: len(list),
		}}}, nil

	case strings.HasPrefix(tab, "playlist:"):
		id := strings.TrimPrefix(tab, "playlist:")
		_ = y.ensurePlaylistHydrated(ctx, id)
		total, err := y.store.PlaylistTrackCount(id)
		if err != nil {
			return library.Page{}, err
		}
		items, err := y.store.PlaylistTracks(id, limit, offset)
		if err != nil {
			return library.Page{}, err
		}
		return library.Page{Shelves: []library.Shelf{{
			ID: id, Title: "Playlist", Layout: "list", Kind: "tracks",
			Items: items, Total: total, Cursor: ytmNextCursor(offset+len(items), total),
		}}}, nil
	}

	return library.Page{}, fmt.Errorf("library: unknown tab %q", tab)
}

func (y *ytmSource) maybeRefreshIfStale() {
	if y.isExpired() || y.svc.isScanningLibrary(y.id) {
		return
	}
	if _, err := y.svc.ytmAccountClient(y.id); err != nil && y.svc.ytmOpsOverride == nil {
		return
	}
	at, err := y.store.SyncTime(y.id, "playlists")
	if err != nil {
		return
	}
	if at == 0 || time.Since(time.Unix(at, 0)) > ytmOpenStaleAge {
		y.syncer.trigger(syncTriggerOpen)
	}
}

func (y *ytmSource) homeDBFallback(limit int) (library.Page, error) {
	if y.store == nil {
		return library.Page{}, nil
	}
	page, _, err := libhome.BuildCatalogueHome(y.store, y.id, time.Now(), libhome.NewClockRNG(11))
	return page, err
}

func (y *ytmSource) Tracks(_ context.Context, refs []string) ([]library.Track, error) {
	out := make([]library.Track, 0, len(refs))
	for _, ref := range refs {
		t, ok, err := y.store.TrackByRef(ref)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (y *ytmSource) AlbumTracks(_ context.Context, album, artist string) ([]library.Track, error) {
	return y.store.AlbumTracks(y.id, album, artist)
}

func (y *ytmSource) ArtistTracks(_ context.Context, artist string) ([]library.Track, error) {
	return y.store.ArtistTracks(y.id, artist)
}

func (y *ytmSource) Search(_ context.Context, query string, limit int) (library.Page, error) {
	return y.store.SearchPage(y.id, query, limit)
}

func (y *ytmSource) Playlists(context.Context) ([]library.Playlist, error) {
	return y.store.Playlists(y.id)
}

func (y *ytmSource) PlaylistTracks(ctx context.Context, id, cursor string, limit int) (library.Page, error) {
	return y.Feed(ctx, "playlist:"+id, cursor, limit)
}

func (y *ytmSource) findPlaylist(playlistID string) (library.Playlist, error) {
	lists, err := y.store.Playlists(y.id)
	if err != nil {
		return library.Playlist{}, err
	}
	for _, pl := range lists {
		if pl.ID == playlistID {
			return pl, nil
		}
	}
	return library.Playlist{}, fmt.Errorf("playlist: unknown id %q", playlistID)
}

func (y *ytmSource) signedInOps() (ytmAccountOps, error) {
	if y.isExpired() {
		return ytmAccountOps{}, ytm.ErrSessionExpired
	}
	client, err := y.svc.ytmAccountClient(y.id)
	if err != nil && y.svc.ytmOpsOverride == nil {
		return ytmAccountOps{}, err
	}
	return y.svc.accountOps(client), nil
}

func (y *ytmSource) SetLiked(ctx context.Context, ref string, liked bool) error {
	videoID := ytmID(ref)
	if videoID == "" {
		return fmt.Errorf("ytm: %q has no video id", ref)
	}
	if !y.isGuest() || y.svc.ytmOpsOverride != nil {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		status := ytm.SongLikedStatusNeutral
		if liked {
			status = ytm.SongLikedStatusLiked
		}
		if err := ops.setSongLiked(y.syncCtx(ctx), videoID, status); err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
	}
	scopedRef := library.ScopedRemoteRef(library.KindYTM, y.id, videoID)
	if liked && y.store != nil {
		if _, exists, err := y.store.TrackByRef(scopedRef); err == nil && !exists {
			var meta ytmTrack
			if y.svc != nil && y.svc.ytm != nil {
				meta, _ = y.svc.ytm.lookup(scopedRef)
				if meta.ID == "" {
					meta, _ = y.svc.ytm.lookup(ref)
				}
			}
			coverID := meta.CoverID
			if coverID == "" && y.svc != nil {
				if len(meta.Thumb) > 0 && y.svc.art != nil {
					coverID, _ = y.svc.art.Put(meta.Thumb)
				} else if meta.ThumbnailURL != "" {
					coverID = y.svc.storeYTMCover(meta.ThumbnailURL)
				}
			}
			_, _ = y.upsertYTMTrack(YTMResult{
				VideoID:    videoID,
				Title:      firstNonEmpty(meta.Title, videoID),
				Artist:     meta.Artist,
				Album:      meta.Album,
				DurationMs: meta.DurationMs,
				Thumbnail:  meta.ThumbnailURL,
				ArtistID:   meta.ArtistID,
			}, coverID)
		}
	}
	if err := y.store.SetLiked(scopedRef, liked); err != nil {
		return err
	}
	lm, ok, err := y.store.PlaylistByRemoteID(y.id, ytmLikedPlaylistRemoteID)
	if !ok && err == nil && liked && y.isGuest() {
		if created, cerr := y.store.UpsertRemotePlaylist(y.id, "Liked Music", ytmLikedPlaylistRemoteID, false); cerr == nil {
			lm, ok = created, true
		}
	}
	if ok {
		if liked {
			_ = y.store.PrependToPlaylist(lm.ID, []string{scopedRef})
		} else {
			_ = y.store.RemoveFromPlaylist(lm.ID, []string{scopedRef})
		}
		y.svc.refreshPlaylistCover(lm.ID)
	}
	return nil
}

func parseYTMPlaylistPrivacy(privacy string) ytm.PlaylistPrivacy {
	switch strings.ToLower(strings.TrimSpace(privacy)) {
	case "unlisted":
		return ytm.PlaylistUnlisted
	case "public":
		return ytm.PlaylistPublic
	default:
		return ytm.PlaylistPrivate
	}
}

func (y *ytmSource) CreatePlaylist(ctx context.Context, name string) (library.Playlist, error) {
	return y.CreatePlaylistWithPrivacy(ctx, name, "")
}

func (y *ytmSource) CreatePlaylistWithPrivacy(ctx context.Context, name, privacy string) (library.Playlist, error) {
	if y.isGuest() && y.svc.ytmOpsOverride == nil {
		return y.store.CreatePlaylist(y.id, name)
	}
	ops, err := y.signedInOps()
	if err != nil {
		return library.Playlist{}, err
	}
	remoteID, err := ops.createPlaylist(y.syncCtx(ctx), ytm.CreatePlaylistOptions{
		Title:   name,
		Privacy: parseYTMPlaylistPrivacy(privacy),
	})
	if err != nil {
		if errors.Is(err, ytm.ErrSessionExpired) {
			y.markExpired()
		}
		return library.Playlist{}, err
	}
	return y.store.UpsertRemotePlaylist(y.id, name, remoteID, true)
}

func (y *ytmSource) AddToPlaylist(ctx context.Context, playlistID string, refs []string) error {
	pl, err := y.findPlaylist(playlistID)
	if err != nil {
		return err
	}
	if isYTMBuiltInLikedID(pl.RemoteID) {
		return fmt.Errorf("ytm: Liked Music is managed through likes")
	}
	if !pl.Owned {
		return fmt.Errorf("ytm: this playlist belongs to another account")
	}

	videoIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		vid := ytmID(ref)
		if vid == "" {
			return fmt.Errorf("ytm: local tracks cannot be added to a YouTube Music playlist")
		}
		videoIDs = append(videoIDs, vid)
	}
	if len(videoIDs) == 0 {
		return nil
	}

	// Local-only playlists (remote_id == "") and guest mode stay strictly in SQLite.
	if pl.RemoteID != "" && (!y.isGuest() || y.svc.ytmOpsOverride != nil) {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		mode := ytm.DedupeAsk
		if len(videoIDs) > 1 {
			mode = ytm.DedupeDrop
		}
		if err := ops.addSongsToPlaylist(y.syncCtx(ctx), pl.RemoteID, videoIDs, mode); err != nil {
			if errors.Is(err, ytm.ErrDuplicates) {
				return fmt.Errorf("ytm: already in %q", pl.Name)
			}
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
	}

	scopedRefs := make([]string, 0, len(refs))
	var enrich []YTMResult
	for _, ref := range refs {
		vid := ytmID(ref)
		if vid == "" {
			continue
		}
		scopedRef := library.ScopedRemoteRef(library.KindYTM, y.id, vid)
		scopedRefs = append(scopedRefs, scopedRef)

		var row sqlite.TrackRow
		var thumbURL string
		if tr, ok, err := y.store.TrackByRef(scopedRef); err == nil && ok {
			row = sqlite.TrackRow{
				NativeID:   vid,
				Title:      tr.Title,
				Artist:     tr.Artist,
				Album:      tr.Album,
				DurationMs: tr.DurationMs,
				CoverID:    tr.CoverID,
			}
		} else if tr, ok, err := y.store.TrackByRef(ref); err == nil && ok {
			row = sqlite.TrackRow{
				NativeID:   vid,
				Title:      tr.Title,
				Artist:     tr.Artist,
				Album:      tr.Album,
				DurationMs: tr.DurationMs,
				CoverID:    tr.CoverID,
			}
		} else if y.svc != nil {
			if cached, ok := y.svc.ytm.lookup(ref); ok {
				thumbURL = cached.ThumbnailURL
				row = sqlite.TrackRow{
					NativeID:     vid,
					Title:        firstNonEmpty(cached.Title, vid),
					Artist:       cached.Artist,
					Album:        cached.Album,
					DurationMs:   cached.DurationMs,
					CoverID:      cached.CoverID,
					ThumbnailURL: cached.ThumbnailURL,
					ArtistID:     cached.ArtistID,
					MediaKind:    cached.MediaKind,
				}
			}
		}
		if row.NativeID == "" {
			row = sqlite.TrackRow{NativeID: vid, Title: vid}
		}
		_, _ = y.store.UpsertRemoteTrack(y.id, library.KindYTM, row)
		if row.Title == vid || row.CoverID == "" || row.Artist == "" || row.Album == "" {
			enrich = append(enrich, YTMResult{
				VideoID:   vid,
				Title:     row.Title,
				Artist:    row.Artist,
				Album:     row.Album,
				Thumbnail: firstNonEmpty(thumbURL, row.ThumbnailURL),
				ArtistID:  row.ArtistID,
				mediaKind: row.MediaKind,
			})
		}
	}
	if err := y.store.AddToPlaylist(playlistID, scopedRefs); err != nil {
		return err
	}
	if len(enrich) > 0 && y.svc != nil {
		y.svc.enrichYTMSongsAsync(y.id, playlistID, enrich)
	}
	return nil
}

func (y *ytmSource) RemoveFromPlaylist(ctx context.Context, playlistID string, refs []string) error {
	pl, err := y.findPlaylist(playlistID)
	if err != nil {
		return err
	}
	if isYTMBuiltInLikedID(pl.RemoteID) {
		return fmt.Errorf("ytm: Liked Music is managed through likes")
	}
	if !pl.Owned {
		return fmt.Errorf("ytm: this playlist belongs to another account")
	}

	wanted := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if vid := ytmID(ref); vid != "" {
			wanted[vid] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}

	if pl.RemoteID != "" && (!y.isGuest() || y.svc.ytmOpsOverride != nil) {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		remotePl, err := ops.loadPlaylistForEdit(y.syncCtx(ctx), pl.RemoteID)
		if err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
		var actions []ytm.PlaylistEditAction
		for i, song := range remotePl.Items {
			if !wanted[song.ID] || i >= len(remotePl.ItemSetIDs) {
				continue
			}
			actions = append(actions, ytm.PlaylistEditAction{
				Action:         ytm.PlaylistEditActionRemoveVideo,
				RemovedVideoID: song.ID,
				SetVideoID:     remotePl.ItemSetIDs[i],
			})
		}
		if len(actions) > 0 {
			if err := ops.editPlaylist(y.syncCtx(ctx), pl.RemoteID, actions); err != nil {
				if errors.Is(err, ytm.ErrSessionExpired) {
					y.markExpired()
				}
				return err
			}
		}
	}
	if err := y.store.RemoveFromPlaylist(playlistID, refs); err != nil {
		return err
	}
	_ = y.store.PruneOrphanedRemoteTracks(y.id)
	return nil
}

func (y *ytmSource) RenamePlaylist(ctx context.Context, playlistID, name string) error {
	pl, err := y.findPlaylist(playlistID)
	if err != nil {
		return err
	}
	if isYTMBuiltInLikedID(pl.RemoteID) {
		return fmt.Errorf("ytm: Liked Music cannot be renamed")
	}
	if !pl.Owned {
		return fmt.Errorf("ytm: this playlist belongs to another account")
	}
	if pl.RemoteID != "" && (!y.isGuest() || y.svc.ytmOpsOverride != nil) {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		err = ops.editPlaylist(y.syncCtx(ctx), pl.RemoteID, []ytm.PlaylistEditAction{{
			Action:       ytm.PlaylistEditActionSetName,
			PlaylistName: name,
		}})
		if err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
	}
	return y.store.RenamePlaylist(y.id, playlistID, name)
}

func (y *ytmSource) DeletePlaylist(ctx context.Context, playlistID string) error {
	pl, err := y.findPlaylist(playlistID)
	if err != nil {
		return err
	}
	if isYTMBuiltInLikedID(pl.RemoteID) {
		return fmt.Errorf("ytm: Liked Music cannot be deleted")
	}
	if pl.RemoteID != "" && (!y.isGuest() || y.svc.ytmOpsOverride != nil) {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		if pl.Owned {
			err = ops.deletePlaylist(y.syncCtx(ctx), pl.RemoteID)
		} else {
			if ops.setPlaylistSaved == nil {
				return fmt.Errorf("ytm: unsaving playlists is not available")
			}
			err = ops.setPlaylistSaved(y.syncCtx(ctx), pl.RemoteID, false)
		}
		if err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
		_ = y.store.AddTombstone(y.id, "playlist:"+pl.RemoteID, time.Now().Unix())
	}
	if err := y.store.DeletePlaylist(y.id, playlistID); err != nil {
		return err
	}
	_ = y.store.PruneOrphanedRemoteTracks(y.id)
	return nil
}

func ytmNextCursor(shown, total int) string {
	if shown >= total {
		return ""
	}
	return strconv.Itoa(shown)
}

func (s *PlayerService) syncYTMLibrary(libraryID string) {
	s.triggerYTMSync(libraryID, syncTriggerManual)
}

func (s *PlayerService) runYTMLibrarySync(ctx context.Context, libraryID string) error {
	if s.libStore == nil {
		return nil
	}
	srcAny, ok := s.librarySource(libraryID)
	if !ok {
		return nil
	}
	src, ok := srcAny.(*ytmSource)
	if !ok {
		return nil
	}

	s.libMu.Lock()
	if s.scanning[libraryID] {
		s.libMu.Unlock()
		return nil
	}
	s.scanning[libraryID] = true
	s.libMu.Unlock()

	s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: 0, Total: 2, State: "scanning"})

	syncCtx := src.syncCtx(ctx)
	playlists, err := src.syncStage1(syncCtx)

	s.libMu.Lock()
	delete(s.scanning, libraryID)
	s.libMu.Unlock()

	if err != nil {
		s.logger().Warn("ytm: library sync failed", "library", libraryID, "error", err)
		return err
	}

	s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: 2, Total: 2, State: "ready"})
	if len(playlists) > 0 {
		go src.hydrateRemainingPlaylists(syncCtx, playlists)
	} else if src.store != nil {
		if at, _ := src.store.SyncTime(libraryID, ytmTrackArtistsBackfillScope); at == 0 {
			_ = src.store.SetSyncTime(libraryID, ytmTrackArtistsBackfillScope, time.Now().Unix())
		}
	}
	go func() { _ = s.syncLibraryHistory(libraryID, false) }()
	return nil
}

func (y *ytmSource) syncStage1(ctx context.Context) ([]library.Playlist, error) {
	ops, err := y.signedInOps()
	if err != nil {
		return nil, err
	}

	y.syncAccountCover(ctx, ops)
	y.svc.emitActivity(ActivityEvent{
		ID:        "ytm-sync-likes:" + y.id,
		LibraryID: y.id,
		Kind:      "sync",
		Title:     "Liked Music",
		Detail:    "Syncing liked songs",
		State:     "running",
	})
	if err := y.syncLikedSongs(ctx, ops); err != nil {
		y.svc.emitActivity(ActivityEvent{
			ID:        "ytm-sync-likes:" + y.id,
			LibraryID: y.id,
			Kind:      "sync",
			Title:     "Liked Music",
			Detail:    err.Error(),
			State:     "error",
		})
		return nil, err
	}
	y.svc.emitActivity(ActivityEvent{
		ID:        "ytm-sync-likes:" + y.id,
		LibraryID: y.id,
		Kind:      "sync",
		Title:     "Liked Music",
		Detail:    "Up to date",
		State:     "done",
	})

	y.svc.emitActivity(ActivityEvent{
		ID:        "ytm-sync-playlists:" + y.id,
		LibraryID: y.id,
		Kind:      "sync",
		Title:     "Playlists",
		Detail:    "Syncing playlists",
		State:     "running",
	})
	playlists, err := y.syncAccountPlaylists(ctx, ops)
	if err != nil {
		y.svc.emitActivity(ActivityEvent{
			ID:        "ytm-sync-playlists:" + y.id,
			LibraryID: y.id,
			Kind:      "sync",
			Title:     "Playlists",
			Detail:    err.Error(),
			State:     "error",
		})
		return nil, err
	}
	y.svc.emitActivity(ActivityEvent{
		ID:        "ytm-sync-playlists:" + y.id,
		LibraryID: y.id,
		Kind:      "sync",
		Title:     "Playlists",
		Detail:    fmt.Sprintf("%d playlists", len(playlists)),
		Done:      len(playlists),
		Total:     len(playlists),
		State:     "done",
	})
	y.svc.refreshLibraryCover(y.id)
	return playlists, nil
}

func (y *ytmSource) syncAccountCover(ctx context.Context, ops ytmAccountOps) {
	if ops.getAccounts == nil || y.svc.art == nil {
		return
	}
	accounts, err := ops.getAccounts(ctx)
	if err != nil {
		return
	}
	var targetChannel string
	if sess := y.session(); sess != nil {
		sess.mu.RLock()
		targetChannel = sess.config.ChannelID
		sess.mu.RUnlock()
	}
	var avatarURL string
	for _, a := range accounts {
		if (targetChannel != "" && a.PageID == targetChannel) || (targetChannel == "" && a.IsSelected) {
			avatarURL = a.ThumbnailURL
			break
		}
	}
	if avatarURL == "" && len(accounts) > 0 {
		avatarURL = accounts[0].ThumbnailURL
	}
	if avatarURL == "" {
		return
	}
	if cid := y.svc.storeYTMCover(avatarURL); cid != "" {
		_ = y.store.SetLibraryCover(y.id, cid, true)
	}
}

func ytmSongToResult(s ytm.Song) YTMResult {
	thumb := ytmThumb(s.Thumbnail)
	kind := "Song"
	mediaKind := ytmMediaUnknown
	if s.Type == ytm.SongTypeVideo || (s.Type == "" && isYTMVideoThumb(thumb)) {
		kind = "Video"
		mediaKind = ytmMediaVideo
	}
	return YTMResult{
		VideoID:    ytm.CleanSongID(s.ID),
		Title:      s.Name,
		Artist:     ytmArtists(s.Artists),
		ArtistID:   ytmFirstArtistID(s.Artists),
		Artists:    ytmArtistRefs(s.Artists),
		Album:      ytmAlbum(s.Album),
		DurationMs: s.DurationMs,
		Thumbnail:  thumb,
		Kind:       kind,
		Playable:   s.ID != "",
		mediaKind:  mediaKind,
	}
}

// ytmTrackRow converts a browse result to its catalogue row and mirrors it
// into the in-memory track cache.
func (y *ytmSource) ytmTrackRow(row YTMResult, coverID string) sqlite.TrackRow {
	mediaKind := row.mediaKind
	if mediaKind == ytmMediaUnknown && strings.EqualFold(row.Kind, "Video") {
		mediaKind = ytmMediaVideo
	}
	if y.svc.ytm != nil {
		y.svc.ytm.put(ytmTrack{
			ID:           row.VideoID,
			Title:        row.Title,
			Artist:       row.Artist,
			Artists:      row.Artists,
			Album:        row.Album,
			DurationMs:   row.DurationMs,
			ThumbnailURL: row.Thumbnail,
			ArtistID:     row.ArtistID,
			CoverID:      coverID,
			MediaKind:    mediaKind,
		})
	}
	return sqlite.TrackRow{
		NativeID:     row.VideoID,
		Title:        row.Title,
		Artist:       row.Artist,
		Artists:      row.Artists,
		Album:        row.Album,
		DurationMs:   row.DurationMs,
		CoverID:      coverID,
		ThumbnailURL: row.Thumbnail,
		ArtistID:     row.ArtistID,
		MediaKind:    mediaKind,
	}
}

func (y *ytmSource) upsertYTMTrack(row YTMResult, coverID string) (string, error) {
	if _, err := y.store.UpsertRemoteTrack(y.id, library.KindYTM, y.ytmTrackRow(row, coverID)); err != nil {
		return "", err
	}
	return library.ScopedRemoteRef(library.KindYTM, y.id, row.VideoID), nil
}

// distinctThumbs lists the non-empty thumbnail URLs in rows, in first-seen order.
func distinctThumbs(rows []YTMResult) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Thumbnail == "" || seen[r.Thumbnail] {
			continue
		}
		seen[r.Thumbnail] = true
		out = append(out, r.Thumbnail)
	}
	return out
}

func (y *ytmSource) syncLikedSongs(ctx context.Context, ops ytmAccountOps) error {
	var rows []YTMResult
	seen := make(map[string]bool)
	complete := true

	appendResults := func(items []YTMResult) {
		for _, r := range items {
			id := ytm.CleanSongID(r.VideoID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			r.VideoID = id
			rows = append(rows, r)
			if len(rows) >= ytmMaxLikedSongs {
				complete = false
				return
			}
		}
	}

	loadBrowseLiked := func() error {
		if ops.getLikedSongs == nil {
			return nil
		}
		songsPage, cont, err := ops.getLikedSongs(ctx)
		if err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
		appendSongPage := func(page []ytm.Song) {
			batch := make([]YTMResult, 0, len(page))
			for _, s := range page {
				if r := ytmSongToResult(s); r.VideoID != "" {
					batch = append(batch, r)
				}
			}
			appendResults(batch)
		}
		appendSongPage(songsPage)

		for page := 1; cont != nil && cont.Token != "" && len(rows) < ytmMaxLikedSongs && page < ytmMaxPlaylistPages; page++ {
			next, nextCont, err := ops.getLikedSongsCont(ctx, cont.Token)
			if err != nil {
				complete = false
				break
			}
			appendSongPage(next)
			cont = nextCont
		}
		if cont != nil && cont.Token != "" {
			complete = false
		}
		return nil
	}

	// Prefer the LM ("VLLM") playlist over FEmusic_liked_videos so liked music
	// videos stay at the head of Liked Music in exact YouTube Music order.
	if ops.loadLikedPlaylist != nil {
		lmRows, lmComplete, err := ops.loadLikedPlaylist(ctx)
		if err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			return err
		}
		appendResults(lmRows)
		// ytm-go pages LM continuations with account auth since v1.9.1, so a
		// complete LM response is trusted as-is; browse only fills gaps.
		if !lmComplete {
			complete = false
			if len(rows) < ytmMaxLikedSongs {
				_ = loadBrowseLiked()
			}
		} else if len(rows) == 0 {
			if err := loadBrowseLiked(); err != nil {
				return err
			}
		}
	} else {
		if err := loadBrowseLiked(); err != nil {
			return err
		}
	}

	known := y.svc.knownCoversByURL(y.id, distinctThumbs(rows))
	refs := make([]string, 0, len(rows))
	for _, r := range rows {
		ref, err := y.upsertYTMTrack(r, known[r.Thumbnail])
		if err != nil {
			return err
		}
		refs = append(refs, ref)
	}
	if err := y.store.ReconcileLibraryLikes(y.id, refs, complete); err != nil {
		return err
	}

	lm, err := y.store.UpsertRemotePlaylist(y.id, "Liked Music", ytmLikedPlaylistRemoteID, false)
	if err != nil {
		return err
	}
	if err := y.store.ReplacePlaylistEntries(lm.ID, refs); err != nil {
		return err
	}
	y.svc.refreshPlaylistCover(lm.ID)

	now := time.Now().Unix()
	_ = y.store.SetSyncTime(y.id, "likes", now)
	_ = y.store.SetSyncTime(y.id, "playlist:"+ytmLikedPlaylistRemoteID, now)
	return nil
}

func (y *ytmSource) syncAccountPlaylists(ctx context.Context, ops ytmAccountOps) ([]library.Playlist, error) {
	var all []ytm.Playlist
	seen := make(map[string]bool)

	first, cont, err := ops.getLibraryPlaylists(ctx)
	if err != nil {
		if errors.Is(err, ytm.ErrSessionExpired) {
			y.markExpired()
		}
		return nil, err
	}
	appendPls := func(page []ytm.Playlist) {
		for _, pl := range page {
			id := strings.TrimSpace(pl.ID)
			if id == "" || isYTMBuiltInLikedID(id) || seen[id] {
				continue
			}
			seen[id] = true
			all = append(all, pl)
		}
	}
	appendPls(first)

	for page := 1; cont != nil && cont.Token != "" && page < ytmMaxPlaylistPages; page++ {
		next, nextCont, err := ops.getLibraryPlaylistsCont(ctx, cont.Token)
		if err != nil {
			break
		}
		appendPls(next)
		cont = nextCont
	}

	var channelID string
	if sess := y.session(); sess != nil {
		sess.mu.RLock()
		channelID = sess.config.ChannelID
		sess.mu.RUnlock()
	}
	if channelID == "" && y.store != nil {
		if row, err := y.store.LibraryRow(y.id); err == nil {
			channelID = recordedYTMChannelID(row)
		}
	}

	now := time.Now().Unix()
	cutoff := now - int64(ytmTombstoneTTL.Seconds())
	tombstones, _ := y.store.ActiveTombstones(y.id, cutoff)

	remoteKeys := make(map[string]bool, len(all))
	keep := map[string]bool{ytmLikedPlaylistRemoteID: true}
	saved := make([]library.Playlist, 0, len(all))
	for _, pl := range all {
		rid := strings.TrimSpace(pl.ID)
		key := "playlist:" + rid
		remoteKeys[key] = true
		if tombstones[key] {
			continue
		}
		keep[rid] = true
		owned := pl.Owned(channelID) && ytm.IsEditablePlaylistID(rid)
		row, err := y.store.UpsertRemotePlaylist(y.id, firstNonEmpty(strings.TrimSpace(pl.Name), "Untitled playlist"), rid, owned)
		if err != nil {
			return nil, err
		}
		if thumbURL := ytmThumb(pl.Thumbnail); thumbURL != "" {
			if cid := y.svc.storeYTMCover(thumbURL); cid != "" {
				_ = y.store.SetPlaylistCover(row.ID, cid, false)
				row.CoverID = cid
			}
		}
		saved = append(saved, row)
	}
	if err := y.store.PruneRemotePlaylists(y.id, keep); err != nil {
		return nil, err
	}
	_ = y.store.PruneOrphanedRemoteTracks(y.id)
	_ = y.store.ReconcileTombstones(y.id, remoteKeys, cutoff)
	_ = y.store.SetSyncTime(y.id, "playlists", now)
	return saved, nil
}

const ytmTrackArtistsBackfillScope = "track_artists_v1"

func (y *ytmSource) hydrateRemainingPlaylists(ctx context.Context, playlists []library.Playlist) {
	backfillAt, _ := y.store.SyncTime(y.id, ytmTrackArtistsBackfillScope)
	needsBackfill := backfillAt == 0
	var stale []library.Playlist
	for _, pl := range playlists {
		if pl.RemoteID == "" || isYTMBuiltInLikedID(pl.RemoteID) {
			continue
		}
		at, err := y.store.SyncTime(y.id, "playlist:"+pl.RemoteID)
		if needsBackfill || err != nil || at == 0 || time.Since(time.Unix(at, 0)) > ytmTracksStaleAge {
			stale = append(stale, pl)
		}
	}
	if len(stale) == 0 {
		if needsBackfill && ctx.Err() == nil {
			_ = y.store.SetSyncTime(y.id, ytmTrackArtistsBackfillScope, time.Now().Unix())
		}
		return
	}

	limit := min(len(stale), 50)
	for _, pl := range stale[:limit] {
		y.svc.emitActivity(ActivityEvent{
			ID:        "ytm-hydrate:" + pl.RemoteID,
			LibraryID: y.id,
			Kind:      "hydrate",
			Title:     firstNonEmpty(pl.Name, "Playlist"),
			Detail:    "Queued",
			State:     "running",
		})
	}

	// completed counts successful playlists so the pass emits one ready event
	// at the end, not one per playlist (each ready reloads the whole feed).
	var completed atomic.Int32
	var failed atomic.Int32

	work := make(chan library.Playlist)
	var wg sync.WaitGroup
	workers := ytmHydrateWorkers
	if len(stale) < workers {
		workers = len(stale)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pl := range work {
				actID := "ytm-hydrate:" + pl.RemoteID
				actTitle := firstNonEmpty(pl.Name, "Playlist")
				y.svc.emitActivity(ActivityEvent{
					ID:        actID,
					LibraryID: y.id,
					Kind:      "hydrate",
					Title:     actTitle,
					Detail:    "Hydrating tracks",
					State:     "running",
				})
				err := y.hydratePlaylist(ctx, pl)
				switch {
				case err == nil:
					y.svc.emitActivity(ActivityEvent{
						ID:        actID,
						LibraryID: y.id,
						Kind:      "hydrate",
						Title:     actTitle,
						Detail:    "Synced",
						State:     "done",
					})
					completed.Add(1)
				case ctx.Err() != nil:
					y.svc.emitActivity(ActivityEvent{
						ID:        actID,
						LibraryID: y.id,
						Kind:      "hydrate",
						Title:     actTitle,
						Detail:    "Stopped",
						State:     "done",
					})
				default:
					failed.Add(1)
					y.svc.emitActivity(ActivityEvent{
						ID:        actID,
						LibraryID: y.id,
						Kind:      "hydrate",
						Title:     actTitle,
						Detail:    err.Error(),
						State:     "error",
					})
				}
			}
		}()
	}
	for _, pl := range stale {
		select {
		case work <- pl:
		case <-ctx.Done():
			close(work)
			wg.Wait()
			_ = y.store.PruneOrphanedRemoteTracks(y.id)
			if completed.Load() > 0 {
				y.svc.emit(eventLibrary, LibraryProgress{LibraryID: y.id, State: "ready"})
			}
			return
		}
	}
	close(work)
	wg.Wait()
	// One prune per pass: per-playlist pruning repeated a full-library scan
	// for every playlist hydrated.
	_ = y.store.PruneOrphanedRemoteTracks(y.id)
	if needsBackfill && ctx.Err() == nil && failed.Load() == 0 && len(stale) == limit {
		_ = y.store.SetSyncTime(y.id, ytmTrackArtistsBackfillScope, time.Now().Unix())
	}
	if completed.Load() > 0 {
		y.svc.emit(eventLibrary, LibraryProgress{LibraryID: y.id, State: "ready"})
	}
}

func (y *ytmSource) ensurePlaylistHydrated(ctx context.Context, playlistID string) error {
	if y.isExpired() {
		return nil
	}
	pl, err := y.findPlaylist(playlistID)
	if err != nil || pl.RemoteID == "" {
		return nil
	}
	if pl.RemoteID == ytmLikedPlaylistRemoteID {
		y.resolveLikedCoversAsync(pl)
	}
	at, err := y.store.SyncTime(y.id, "playlist:"+pl.RemoteID)
	if err == nil && at != 0 && time.Since(time.Unix(at, 0)) <= ytmOpenStaleAge {
		return nil
	}
	if y.isGuest() && y.svc.ytmOpsOverride == nil {
		if isYTMBuiltInLikedID(pl.RemoteID) {
			return nil
		}
	} else if _, err := y.signedInOps(); err != nil {
		return nil
	}
	cachedCount, countErr := y.store.PlaylistTrackCount(playlistID)
	hasCached := (countErr == nil && cachedCount > 0) || (err == nil && at != 0)
	if hasCached {
		y.refreshPlaylistAsync(pl)
		return nil
	}
	return y.hydratePlaylistNow(y.syncCtx(ctx), pl)
}

// resolveLikedCoversAsync downloads missing Liked Music covers on open, off the
// Feed path, single-flight per playlist. Stage 1 stores thumbnail URLs only, so
// the first open pays for the distinct artwork; later opens reuse the rows.
// The library-ready event reloads the open playlist so covers appear.
func (y *ytmSource) resolveLikedCoversAsync(pl library.Playlist) {
	if y.syncCtx(nil).Err() != nil || y.svc == nil || y.svc.art == nil || y.store == nil {
		return
	}
	y.hydrateMu.Lock()
	if y.refreshing[pl.ID] || y.inFlight[pl.ID] != nil {
		y.hydrateMu.Unlock()
		return
	}
	y.refreshing[pl.ID] = true
	y.hydrateMu.Unlock()

	y.svc.wg.Add(1)
	go func() {
		defer y.svc.wg.Done()
		defer func() {
			y.hydrateMu.Lock()
			delete(y.refreshing, pl.ID)
			y.hydrateMu.Unlock()
		}()
		if y.resolveMissingLikedCovers() && y.svc != nil {
			y.svc.emit(eventLibrary, LibraryProgress{LibraryID: y.id, State: "ready"})
		}
	}()
}

// resolveMissingLikedCovers downloads artwork for Liked Music tracks whose
// stored cover is empty or gone from disk, and writes the resolved cover ids
// back to SQLite and the in-memory index. Returns false when nothing was
// missing or nothing resolved.
func (y *ytmSource) resolveMissingLikedCovers() bool {
	if y.svc == nil || y.svc.art == nil || y.store == nil {
		return false
	}
	states, err := y.store.RemoteTrackCovers(y.id)
	if err != nil || len(states) == 0 {
		return false
	}
	lm, ok, err := y.store.PlaylistByRemoteID(y.id, ytmLikedPlaylistRemoteID)
	if err != nil || !ok {
		return false
	}
	refs, err := likedMusicRefs(y.store, lm.ID)
	if err != nil || len(refs) == 0 {
		return false
	}
	distinct := make([]string, 0, len(refs))
	seenURL := make(map[string]bool)
	byNative := make(map[string]string, len(refs))
	for _, ref := range refs {
		native := ytmID(ref)
		st, has := states[native]
		if !has || st.ThumbnailURL == "" {
			continue
		}
		if st.CoverID != "" && y.svc.art.Has(st.CoverID) {
			continue
		}
		byNative[native] = st.ThumbnailURL
		if !seenURL[st.ThumbnailURL] {
			seenURL[st.ThumbnailURL] = true
			distinct = append(distinct, st.ThumbnailURL)
		}
	}
	if len(byNative) == 0 {
		return false
	}
	known := y.svc.knownCoversByURL(y.id, distinct)
	covers := y.svc.fetchMissingCovers(distinct, known)
	byURL := make(map[string]string, len(distinct))
	for i, url := range distinct {
		if covers[i] != "" {
			byURL[url] = covers[i]
		}
	}
	changed := false
	for _, ref := range refs {
		url := byNative[ytmID(ref)]
		cid := byURL[url]
		if cid == "" {
			continue
		}
		if err := y.store.SetTrackCover(ref, cid); err == nil {
			changed = true
		}
		if y.svc.ytm != nil {
			y.svc.ytm.put(ytmTrack{ID: ytmID(ref), CoverID: cid, ThumbnailURL: url})
		}
	}
	return changed
}

func likedMusicRefs(store *sqlite.Store, playlistID string) ([]string, error) {
	total, err := store.PlaylistTrackCount(playlistID)
	if err != nil || total == 0 {
		return nil, err
	}
	tracks, err := store.PlaylistTracks(playlistID, total, 0)
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(tracks))
	for _, t := range tracks {
		if t.Ref != "" {
			refs = append(refs, t.Ref)
		}
	}
	return refs, nil
}

func (y *ytmSource) hydratePlaylistNow(ctx context.Context, pl library.Playlist) error {
	if pl.RemoteID == ytmLikedPlaylistRemoteID {
		ops, err := y.signedInOps()
		if err != nil {
			return err
		}
		return y.syncLikedSongs(ctx, ops)
	}
	if err := y.hydratePlaylist(ctx, pl); err != nil {
		return err
	}
	_ = y.store.PruneOrphanedRemoteTracks(y.id)
	return nil
}

// refreshPlaylistAsync revalidates a cached playlist off the caller path so
// opening or playing it serves SQLite immediately without waiting on YTM.
func (y *ytmSource) refreshPlaylistAsync(pl library.Playlist) {
	if y.syncCtx(nil).Err() != nil {
		return
	}
	y.hydrateMu.Lock()
	if y.inFlight[pl.ID] != nil || y.refreshing[pl.ID] {
		y.hydrateMu.Unlock()
		return
	}
	y.refreshing[pl.ID] = true
	y.hydrateMu.Unlock()

	if y.svc != nil {
		y.svc.wg.Add(1)
	}
	go func() {
		if y.svc != nil {
			defer y.svc.wg.Done()
		}
		defer func() {
			y.hydrateMu.Lock()
			delete(y.refreshing, pl.ID)
			y.hydrateMu.Unlock()
		}()

		ctx := y.syncCtx(nil)
		if ctx.Err() != nil {
			return
		}
		if err := y.hydratePlaylistNow(ctx, pl); err == nil && y.svc != nil {
			y.svc.emit(eventLibrary, LibraryProgress{LibraryID: y.id, State: "ready"})
		}
	}()
}

func (y *ytmSource) hydratePlaylist(ctx context.Context, pl library.Playlist) error {
	if pl.RemoteID == "" {
		return nil
	}

	y.hydrateMu.Lock()
	if ch, active := y.inFlight[pl.ID]; active {
		y.hydrateMu.Unlock()
		<-ch
		return nil
	}
	done := make(chan struct{})
	y.inFlight[pl.ID] = done
	y.hydrateMu.Unlock()

	defer func() {
		close(done)
		y.hydrateMu.Lock()
		delete(y.inFlight, pl.ID)
		y.hydrateMu.Unlock()
	}()

	var (
		rows       []YTMResult
		remoteName string
		err        error
	)
	if y.isGuest() && y.svc.ytmOpsOverride == nil {
		if isYTMBuiltInLikedID(pl.RemoteID) {
			return nil
		}
		rows, remoteName, err = y.svc.accountOps(nil).loadPlaylist(ctx, pl.RemoteID)
	} else {
		var ops ytmAccountOps
		ops, err = y.signedInOps()
		if err != nil {
			return err
		}
		rows, remoteName, err = ops.loadPlaylist(ctx, pl.RemoteID)
		if err != nil && errors.Is(err, ytm.ErrSessionExpired) {
			y.markExpired()
		}
	}
	if err != nil {
		return err
	}
	if remoteName = strings.TrimSpace(remoteName); remoteName != "" && remoteName != pl.Name && !isYTMBuiltInLikedID(pl.RemoteID) {
		_ = y.store.RenamePlaylist(y.id, pl.ID, remoteName)
	}

	y.svc.enrichYTMResults(ctx, rows)
	covers := y.svc.storeYTMCovers(rows)
	items := make([]sqlite.TrackRow, 0, len(rows))
	for i, row := range rows {
		if row.VideoID == "" {
			continue
		}
		items = append(items, y.ytmTrackRow(row, covers[i]))
	}
	if err := y.store.UpsertRemoteTracks(y.id, library.KindYTM, items); err != nil {
		return err
	}
	refs := make([]string, 0, len(items))
	for _, item := range items {
		refs = append(refs, library.ScopedRemoteRef(library.KindYTM, y.id, item.NativeID))
	}
	if err := y.store.ReplacePlaylistEntries(pl.ID, refs); err != nil {
		return err
	}
	if pl.CoverID == "" {
		y.svc.refreshPlaylistCover(pl.ID)
	}
	_ = y.store.SetSyncTime(y.id, "playlist:"+pl.RemoteID, time.Now().Unix())
	return nil
}

// YTMAddTarget describes a destination playlist for importing a single song
// into a YouTube Music account library.
type YTMAddTarget struct {
	PlaylistID string `json:"playlistId"`
	RemoteID   string `json:"remoteId"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle,omitempty"`
	Thumbnail  string `json:"thumbnail,omitempty"`
	HasVideo   bool   `json:"hasVideo,omitempty"`
}

// YTMSongTarget selects where a single YouTube Music song import lands.
type YTMSongTarget struct {
	Liked          bool   `json:"liked,omitempty"`
	PlaylistID     string `json:"playlistId,omitempty"`
	NewPlaylist    string `json:"newPlaylist,omitempty"`
	Privacy        string `json:"privacy,omitempty"`
	AllowDuplicate bool   `json:"allowDuplicate,omitempty"`
}

func (y *ytmSource) importPlaylist(ctx context.Context, hit YTMResult) (YTMImport, error) {
	rid := strings.TrimPrefix(ytmPlaylistID(hit.VideoID), "VL")
	if rid == "" {
		return YTMImport{}, fmt.Errorf("ytm: %q has no playlist id", hit.Title)
	}
	actID := "ytm-import:" + rid
	actTitle := activityPlaylistTitle(hit.Title, "Playlist")
	emitErr := func(err error) {
		y.svc.emitActivity(ActivityEvent{
			ID:        actID,
			LibraryID: y.id,
			Kind:      "import",
			Title:     actTitle,
			Detail:    err.Error(),
			State:     "error",
		})
	}
	guest := y.isGuest() && y.svc.ytmOpsOverride == nil
	if !guest {
		y.svc.emitActivity(ActivityEvent{
			ID:        actID,
			LibraryID: y.id,
			Kind:      "import",
			Title:     actTitle,
			Detail:    "Saving to YouTube Music",
			State:     "running",
		})

		ops, err := y.signedInOps()
		if err != nil {
			emitErr(err)
			return YTMImport{}, err
		}
		if ops.setPlaylistSaved == nil {
			err := fmt.Errorf("ytm: saving playlists is not available")
			emitErr(err)
			return YTMImport{}, err
		}
		if err := ops.setPlaylistSaved(y.syncCtx(ctx), rid, true); err != nil {
			if errors.Is(err, ytm.ErrSessionExpired) {
				y.markExpired()
			}
			emitErr(err)
			return YTMImport{}, err
		}
	}

	y.svc.emitActivity(ActivityEvent{
		ID:        actID,
		LibraryID: y.id,
		Kind:      "import",
		Title:     actTitle,
		Detail:    "Loading tracks",
		State:     "running",
	})

	name := firstNonEmpty(strings.TrimSpace(hit.Title), "Untitled playlist")
	row, err := y.store.UpsertRemotePlaylist(y.id, name, rid, false)
	if err != nil {
		emitErr(err)
		return YTMImport{}, err
	}
	if cid := y.svc.storeYTMCover(hit.Thumbnail); cid != "" {
		_ = y.store.SetPlaylistCover(row.ID, cid, false)
	}
	if err := y.hydratePlaylist(y.syncCtx(ctx), row); err != nil {
		emitErr(err)
		return YTMImport{}, err
	}

	count := 0
	if updated, ok, err := y.store.PlaylistByRemoteID(y.id, rid); err == nil && ok {
		count = updated.TrackCount
		if updated.Name != "" {
			name = updated.Name
		}
	}
	y.svc.refreshLibraryCover(y.id)
	y.svc.emit(eventLibrary, LibraryProgress{LibraryID: y.id, Done: count, Total: count, State: "ready"})
	y.svc.emitActivity(ActivityEvent{
		ID:        actID,
		LibraryID: y.id,
		Kind:      "import",
		Title:     name,
		Detail:    fmt.Sprintf("%d tracks", count),
		Done:      count,
		Total:     count,
		State:     "done",
	})
	return YTMImport{PlaylistID: row.ID, Name: name, Tracks: count}, nil
}

// YTMAddTargets lists the owned playlists that can receive videoID in libraryID.
func (s *PlayerService) YTMAddTargets(libraryID, videoID string) ([]YTMAddTarget, error) {
	srcAny, ok := s.librarySource(libraryID)
	if !ok {
		return nil, fmt.Errorf("library: unknown id %q", libraryID)
	}
	ytmSrc, ok := srcAny.(*ytmSource)
	if !ok {
		return nil, fmt.Errorf("library: %q is not a YouTube Music library", libraryID)
	}
	vid := ytm.CleanSongID(strings.TrimSpace(videoID))
	if vid == "" {
		return nil, fmt.Errorf("ytm: video id is required")
	}

	localPls, err := s.libStore.Playlists(libraryID)
	if err != nil {
		return nil, err
	}
	byRemote := make(map[string]library.Playlist, len(localPls))
	for _, pl := range localPls {
		if pl.RemoteID != "" {
			byRemote[pl.RemoteID] = pl
		}
	}
	ref := library.ScopedRemoteRef(library.KindYTM, libraryID, vid)

	guest := ytmSrc.isGuest() && s.ytmOpsOverride == nil
	if !guest {
		ops, err := ytmSrc.signedInOps()
		if err != nil {
			return nil, err
		}

		var remoteTargets []ytm.AddToPlaylistTarget
		var remoteErr error
		if ops.getAddToPlaylistTargets != nil {
			remoteTargets, remoteErr = ops.getAddToPlaylistTargets(ytmSrc.syncCtx(s.ctx), vid)
			if errors.Is(remoteErr, ytm.ErrSessionExpired) {
				ytmSrc.markExpired()
				return nil, remoteErr
			}
		}

		if remoteErr == nil && len(remoteTargets) > 0 {
			out := make([]YTMAddTarget, 0, len(remoteTargets))
			for _, t := range remoteTargets {
				rid := strings.TrimPrefix(strings.TrimSpace(t.PlaylistID), "VL")
				if rid == "" || isYTMBuiltInLikedID(rid) || !ytm.IsEditablePlaylistID(rid) {
					continue
				}
				pl, ok := byRemote[rid]
				if !ok {
					up, err := s.libStore.UpsertRemotePlaylist(libraryID, firstNonEmpty(t.Title, "Untitled playlist"), rid, true)
					if err == nil {
						pl = up
					}
				}
				hasVideo := false
				if pl.ID != "" {
					hasVideo, _ = s.libStore.PlaylistHasTrack(pl.ID, ref)
				}
				out = append(out, YTMAddTarget{
					PlaylistID: firstNonEmpty(pl.ID, rid),
					RemoteID:   rid,
					Title:      t.Title,
					Subtitle:   t.Subtitle,
					Thumbnail:  t.Thumbnail,
					HasVideo:   hasVideo,
				})
			}
			return out, nil
		}
	}

	out := make([]YTMAddTarget, 0, len(localPls))
	for _, pl := range localPls {
		if !pl.Owned || isYTMBuiltInLikedID(pl.RemoteID) {
			continue
		}
		if !guest && (pl.RemoteID == "" || !ytm.IsEditablePlaylistID(pl.RemoteID)) {
			continue
		}
		hasVideo, _ := s.libStore.PlaylistHasTrack(pl.ID, ref)
		subtitle := ""
		if pl.TrackCount == 1 {
			subtitle = "1 track"
		} else if pl.TrackCount > 1 {
			subtitle = fmt.Sprintf("%d tracks", pl.TrackCount)
		}
		out = append(out, YTMAddTarget{
			PlaylistID: pl.ID,
			RemoteID:   pl.RemoteID,
			Title:      pl.Name,
			Subtitle:   subtitle,
			HasVideo:   hasVideo,
		})
	}
	return out, nil
}

// ImportYTMSong pushes a single song import into a KindYTM account library:
// either liking it (Liked Music), adding it to an existing owned playlist with
// duplicate checking, or creating a new private playlist holding it.
func (s *PlayerService) ImportYTMSong(libraryID string, hit YTMResult, to YTMSongTarget) (YTMImport, error) {
	srcAny, ok := s.librarySource(libraryID)
	if !ok {
		return YTMImport{}, fmt.Errorf("library: unknown id %q", libraryID)
	}
	ytmSrc, ok := srcAny.(*ytmSource)
	if !ok {
		return YTMImport{}, fmt.Errorf("library: %q is not a YouTube Music library", libraryID)
	}
	vid := ytm.CleanSongID(strings.TrimSpace(hit.VideoID))
	if vid == "" {
		return YTMImport{}, fmt.Errorf("ytm: %q has no id", hit.Title)
	}
	hit.VideoID = vid
	ref := library.ScopedRemoteRef(library.KindYTM, libraryID, vid)
	actID := "ytm-import-song:" + vid
	actTitle := firstNonEmpty(strings.TrimSpace(hit.Title), "Song")
	emitSongErr := func(err error) {
		s.emitActivity(ActivityEvent{
			ID:        actID,
			LibraryID: libraryID,
			Kind:      "import",
			Title:     actTitle,
			Detail:    err.Error(),
			State:     "error",
		})
	}
	emitSongDone := func(detail string, done, total int) {
		s.emitActivity(ActivityEvent{
			ID:        actID,
			LibraryID: libraryID,
			Kind:      "import",
			Title:     actTitle,
			Detail:    detail,
			Done:      done,
			Total:     total,
			State:     "done",
		})
	}
	s.emitActivity(ActivityEvent{
		ID:        actID,
		LibraryID: libraryID,
		Kind:      "import",
		Title:     actTitle,
		Detail:    "Adding to YouTube Music",
		State:     "running",
	})

	cacheTrack := func(playlistID string) {
		_, _ = ytmSrc.upsertYTMTrack(hit, "")
		if hit.Album == "" || hit.Artist == "" || hit.ArtistID == "" || hit.Thumbnail == "" || hit.Thumbnail != "" {
			s.enrichYTMSongsAsync(libraryID, playlistID, []YTMResult{hit})
		}
	}

	guest := ytmSrc.isGuest() && s.ytmOpsOverride == nil

	switch {
	case to.Liked:
		if !guest {
			ops, err := ytmSrc.signedInOps()
			if err != nil {
				emitSongErr(err)
				return YTMImport{}, err
			}
			if err := ops.setSongLiked(ytmSrc.syncCtx(s.ctx), vid, ytm.SongLikedStatusLiked); err != nil {
				if errors.Is(err, ytm.ErrSessionExpired) {
					ytmSrc.markExpired()
				}
				emitSongErr(err)
				return YTMImport{}, err
			}
		}
		var lmID string
		lm, ok, err := s.libStore.PlaylistByRemoteID(libraryID, ytmLikedPlaylistRemoteID)
		if !ok && err == nil && guest {
			if created, cerr := s.libStore.UpsertRemotePlaylist(libraryID, "Liked Music", ytmLikedPlaylistRemoteID, false); cerr == nil {
				lm, ok = created, true
			}
		}
		if ok {
			lmID = lm.ID
		}
		cacheTrack(lmID)
		if err := s.libStore.SetLiked(ref, true); err != nil {
			emitSongErr(err)
			return YTMImport{}, err
		}
		if lmID != "" {
			_ = s.libStore.PrependToPlaylist(lmID, []string{ref})
			s.refreshPlaylistCover(lmID)
		}
		s.refreshLibraryCover(libraryID)
		s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: 1, Total: 1, State: "ready"})
		emitSongDone("Added", 1, 1)
		return YTMImport{Name: firstNonEmpty(strings.TrimSpace(hit.Title), "Liked Music"), Tracks: 1}, nil

	case strings.TrimSpace(to.NewPlaylist) != "":
		title := strings.TrimSpace(to.NewPlaylist)
		var (
			pl  library.Playlist
			err error
		)
		if guest {
			pl, err = s.libStore.CreatePlaylist(libraryID, title)
		} else {
			ops, oerr := ytmSrc.signedInOps()
			if oerr != nil {
				emitSongErr(oerr)
				return YTMImport{}, oerr
			}
			var remoteID string
			remoteID, err = ops.createPlaylist(ytmSrc.syncCtx(s.ctx), ytm.CreatePlaylistOptions{
				Title:    title,
				Privacy:  parseYTMPlaylistPrivacy(to.Privacy),
				VideoIDs: []string{vid},
			})
			if err != nil {
				if errors.Is(err, ytm.ErrSessionExpired) {
					ytmSrc.markExpired()
				}
				emitSongErr(err)
				return YTMImport{}, err
			}
			pl, err = s.libStore.UpsertRemotePlaylist(libraryID, title, remoteID, true)
		}
		if err != nil {
			emitSongErr(err)
			return YTMImport{}, err
		}
		cacheTrack(pl.ID)
		_ = s.libStore.AddToPlaylist(pl.ID, []string{ref})
		s.refreshPlaylistCover(pl.ID)
		s.refreshLibraryCover(libraryID)
		s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: 1, Total: 1, State: "ready"})
		emitSongDone("Added", 1, 1)
		return YTMImport{PlaylistID: pl.ID, Name: pl.Name, Tracks: 1}, nil

	case strings.TrimSpace(to.PlaylistID) != "":
		pl, err := ytmSrc.findPlaylist(to.PlaylistID)
		if err != nil {
			emitSongErr(err)
			return YTMImport{}, err
		}
		if isYTMBuiltInLikedID(pl.RemoteID) {
			err := fmt.Errorf("ytm: Liked Music is managed through likes")
			emitSongErr(err)
			return YTMImport{}, err
		}
		if !pl.Owned {
			err := fmt.Errorf("ytm: this playlist belongs to another account")
			emitSongErr(err)
			return YTMImport{}, err
		}
		if guest || pl.RemoteID == "" {
			if !to.AllowDuplicate {
				if has, herr := s.libStore.PlaylistHasTrack(pl.ID, ref); herr == nil && has {
					emitSongDone("Already in playlist", 0, 0)
					return YTMImport{PlaylistID: pl.ID, Name: pl.Name, Duplicate: true}, nil
				}
			}
		} else {
			ops, err := ytmSrc.signedInOps()
			if err != nil {
				emitSongErr(err)
				return YTMImport{}, err
			}
			mode := ytm.DedupeAsk
			if to.AllowDuplicate {
				mode = ytm.DedupeAdd
			}
			err = ops.addSongsToPlaylist(ytmSrc.syncCtx(s.ctx), pl.RemoteID, []string{vid}, mode)
			if errors.Is(err, ytm.ErrDuplicates) {
				emitSongDone("Already in playlist", 0, 0)
				return YTMImport{PlaylistID: pl.ID, Name: pl.Name, Duplicate: true}, nil
			}
			if err != nil {
				if errors.Is(err, ytm.ErrSessionExpired) {
					ytmSrc.markExpired()
				}
				emitSongErr(err)
				return YTMImport{}, err
			}
		}
		cacheTrack(pl.ID)
		_ = s.libStore.AddToPlaylist(pl.ID, []string{ref})
		s.refreshPlaylistCover(pl.ID)
		s.refreshLibraryCover(libraryID)
		s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: 1, Total: 1, State: "ready"})
		emitSongDone("Added", 1, 1)
		return YTMImport{PlaylistID: pl.ID, Name: pl.Name, Tracks: 1}, nil

	default:
		err := fmt.Errorf("ytm: choose a destination for %q", hit.Title)
		emitSongErr(err)
		return YTMImport{}, err
	}
}

// enrichYTMSongsAsync fills missing metadata and artwork after an add/import
// returns so the UI reflects the playlist entry immediately.
func (s *PlayerService) enrichYTMSongsAsync(libraryID, playlistID string, rows []YTMResult) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || len(rows) == 0 {
		return
	}
	srcAny, ok := s.librarySource(libraryID)
	if !ok {
		return
	}
	ytmSrc, ok := srcAny.(*ytmSource)
	if !ok {
		return
	}
	copied := append([]YTMResult(nil), rows...)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := ytmSrc.syncCtx(s.ctx)
		if ctx.Err() != nil {
			return
		}
		s.enrichYTMResults(ctx, copied)
		covers := s.storeYTMCovers(copied)
		if ctx.Err() != nil {
			return
		}
		for i, r := range copied {
			if r.VideoID == "" {
				continue
			}
			_, _ = ytmSrc.upsertYTMTrack(r, covers[i])
		}
		if playlistID != "" {
			s.refreshPlaylistCover(playlistID)
		}
		s.refreshLibraryCover(libraryID)
		s.emit(eventLibrary, LibraryProgress{LibraryID: libraryID, Done: len(copied), Total: len(copied), State: "ready"})
	}()
}

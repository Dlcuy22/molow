package backend

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/artwork"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/local"
	"github.com/dlcuy22/molow/internal/library/sqlite"
	ytm "github.com/dlcuy22/ytm-go"
)

func newYTMTestService(t *testing.T) (*PlayerService, *sqlite.Store) {
	t.Helper()
	dir := isolateConfig(t)
	store, err := sqlite.OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	art, err := artwork.Open(dir)
	if err != nil {
		t.Fatalf("artwork.Open: %v", err)
	}
	cs, err := defaultCredentialStore()
	if err != nil {
		t.Fatalf("defaultCredentialStore: %v", err)
	}
	ytmIdx := newYTMIndex()
	ytmProv := newYTMProvider(ytmIdx, art, false, nil)
	svc := &PlayerService{
		ctx:       context.Background(),
		art:       art,
		credStore: cs,
		ytm:       ytmIdx,
		ytmProv:   ytmProv,
		libStore:  store,
		libs:      map[string]library.Source{},
		scanning:  map[string]bool{},
		sources:   newAudioRouter(),
	}
	svc.ytmMgr = newYTMManager(svc, ytmProv)
	svc.sources.Register(newLocalAdapter(svc))
	svc.sources.Register(svc.ytmMgr)
	svc.libMu.Lock()
	for _, srcAny := range svc.libs {
		if ytmSrc, ok := srcAny.(*ytmSource); ok {
			defer ytmSrc.syncer.stop()
		}
	}
	svc.libMu.Unlock()
	t.Cleanup(svc.stopYTMSyncers)
	t.Cleanup(svc.wg.Wait)
	return svc, store
}

func TestYTMLibraryAutoCreationAndHybridSync(t *testing.T) {
	svc, store := newYTMTestService(t)

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 200, G: 80, B: 80, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()
	thumbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer thumbSrv.Close()

	creds := &Credentials{
		CookieHeader: "SAPISID=s; SID=id",
		ChannelID:    "UCtest",
		Name:         "Kasaki Nomaraba",
	}

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getAccounts = func(context.Context) ([]ytm.Account, error) {
			return []ytm.Account{{PageID: "UCtest", Name: "Kasaki Nomaraba", ThumbnailURL: thumbSrv.URL + "/avatar.png", IsSelected: true}}, nil
		}
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return []ytm.Song{
				{
					ID: "vid1", Name: "Liked Track",
					Artists:   []ytm.Artist{{ID: "UCart1", Name: "Artist One"}},
					Album:     &ytm.Playlist{ID: "MPRE1", Name: "Album One"},
					Thumbnail: ytm.NewThumbnailProviderFromURL(thumbSrv.URL + "/t1.png"),
				},
			}, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			return []ytm.Playlist{
				{ID: "LM", Name: "Liked Music"},
				{
					ID:        "PLabc",
					Name:      "Night Drive",
					OwnerID:   "UCtest",
					Thumbnail: ytm.NewThumbnailProviderFromURL(thumbSrv.URL + "/pl.png"),
				},
			}, nil, nil
		}
		ops.loadPlaylist = func(_ context.Context, id string) ([]YTMResult, string, error) {
			return []YTMResult{{
				VideoID: "vid2", Title: "Drive Track", Artist: "Driver", Album: "Midnight",
				Thumbnail: thumbSrv.URL + "/t2.png", Kind: "Song", Playable: true,
			}}, "Night Drive", nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatalf("ensureYTMLibrary: %v", err)
	}
	if libID != "ytm_UCtest" {
		t.Fatalf("libID = %q, want ytm_UCtest", libID)
	}

	src := svc.libs[libID].(*ytmSource)
	playlists, err := src.syncStage1(context.Background())
	if err != nil {
		t.Fatalf("syncStage1: %v", err)
	}
	if len(playlists) != 1 || playlists[0].RemoteID != "PLabc" || playlists[0].CoverID == "" {
		t.Fatalf("stage 1 playlists = %+v, want 1 playlist with cover", playlists)
	}

	lib, err := src.Describe(context.Background())
	if err != nil || lib.Name != "Kasaki Nomaraba" || lib.CoverID == "" || lib.Status != library.StatusReady {
		t.Fatalf("Describe = (%+v, %v)", lib, err)
	}

	// Opening PLabc triggers on-demand hydration before or instead of background worker.
	page, err := src.Feed(context.Background(), "playlist:"+playlists[0].ID, "", 50)
	if err != nil {
		t.Fatalf("Feed playlist: %v", err)
	}
	if len(page.Shelves) != 1 || len(page.Shelves[0].Items) != 1 || page.Shelves[0].Items[0].Ref != library.ScopedRemoteRef(library.KindYTM, libID, "vid2") {
		t.Fatalf("hydrated playlist page = %+v", page)
	}

	// Liked Music ("LM") was populated immediately in Stage 1.
	lm, ok, err := store.PlaylistByRemoteID(libID, "LM")
	if err != nil || !ok || lm.TrackCount != 1 {
		t.Fatalf("Liked Music row = (%+v, %v, %v)", lm, ok, err)
	}
}

func TestYTMSignOutKeepOrDeleteLibrary(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCkeep", Name: "Keep Me"}
	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}

	// Sign out with deleteLibrary=false -> keeps library with StatusSignedOut.
	if err := svc.SignOutLibrary(libID, false); err != nil {
		t.Fatalf("SignOutLibrary(false): %v", err)
	}
	libs, err := svc.Libraries()
	if err != nil || len(libs) != 1 || libs[0].ID != libID || libs[0].Status != library.StatusSignedOut {
		t.Fatalf("after soft sign-out libs = (%+v, %v)", libs, err)
	}

	// Sign out with deleteLibrary=true -> deletes YTM library from SQLite and registry.
	if err := svc.SignOutLibrary(libID, true); err != nil {
		t.Fatalf("SignOutLibrary(true): %v", err)
	}
	libs, err = store.Libraries()
	if err != nil || len(libs) != 0 {
		t.Fatalf("after delete sign-out libs = (%+v, %v), want empty", libs, err)
	}
	if slices.ContainsFunc(libs, func(l library.Library) bool { return strings.HasPrefix(l.ID, "ytm_") }) {
		t.Fatal("ytm library survived deleteLibrary=true")
	}
}

func TestYTMRemoteWrites(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCw", Name: "Writer"}
	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)
	if _, err := store.UpsertRemoteTrack(libID, library.KindYTM, sqlite.TrackRow{NativeID: "v1", Title: "Song 1"}); err != nil {
		t.Fatal(err)
	}

	var likedCalls []ytm.SongLikedStatus
	var createdTitle string
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.setSongLiked = func(_ context.Context, id string, st ytm.SongLikedStatus) error {
			likedCalls = append(likedCalls, st)
			return nil
		}
		ops.createPlaylist = func(_ context.Context, opts ytm.CreatePlaylistOptions) (string, error) {
			createdTitle = opts.Title
			return "PLnew", nil
		}
		ops.addSongsToPlaylist = func(context.Context, string, []string, ytm.DedupeMode) error { return nil }
	}

	ref1 := library.ScopedRemoteRef(library.KindYTM, libID, "v1")
	if err := src.SetLiked(context.Background(), ref1, true); err != nil {
		t.Fatalf("SetLiked: %v", err)
	}
	if len(likedCalls) != 1 || likedCalls[0] != ytm.SongLikedStatusLiked {
		t.Fatalf("likedCalls = %+v", likedCalls)
	}
	if ok, _ := store.Liked(ref1); !ok {
		t.Fatalf("Liked(%s) = false, want true", ref1)
	}

	pl, err := src.CreatePlaylist(context.Background(), "Roadtrip")
	if err != nil || createdTitle != "Roadtrip" || pl.RemoteID != "PLnew" {
		t.Fatalf("CreatePlaylist = (%+v, %v)", pl, err)
	}
	if err := src.AddToPlaylist(context.Background(), pl.ID, []string{ref1}); err != nil {
		t.Fatalf("AddToPlaylist: %v", err)
	}
	if n, _ := store.PlaylistTrackCount(pl.ID); n != 1 {
		t.Fatalf("PlaylistTrackCount = %d, want 1", n)
	}
}

func TestYTMOwnershipTombstonesAndLoudErrors(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCme", Name: "Me"}

	remoteForeignPresent := true
	var unsavedIDs, deletedIDs []string
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return nil, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			pls := []ytm.Playlist{
				{ID: "PLown", Name: "Mine", OwnerID: "UCme"},
			}
			if remoteForeignPresent {
				pls = append(pls, ytm.Playlist{ID: "PLother", Name: "Foreign"})
			}
			return pls, nil, nil
		}
		ops.setPlaylistSaved = func(_ context.Context, id string, saved bool) error {
			if !saved {
				unsavedIDs = append(unsavedIDs, id)
			}
			return nil
		}
		ops.deletePlaylist = func(_ context.Context, id string) error {
			deletedIDs = append(deletedIDs, id)
			return nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("syncStage1: %v", err)
	}

	own, ok, _ := store.PlaylistByRemoteID(libID, "PLown")
	foreign, ok2, _ := store.PlaylistByRemoteID(libID, "PLother")
	if !ok || !own.Owned || !ok2 || foreign.Owned {
		t.Fatalf("ownership mismatch: own=(%+v,%v) foreign=(%+v,%v)", own, ok, foreign, ok2)
	}

	// Foreign playlists reject write mutations.
	if err := src.RenamePlaylist(context.Background(), foreign.ID, "Nope"); err == nil {
		t.Fatal("expected RenamePlaylist on foreign playlist to fail")
	}
	if err := src.AddToPlaylist(context.Background(), foreign.ID, []string{"ytm:v1"}); err == nil {
		t.Fatal("expected AddToPlaylist on foreign playlist to fail")
	}
	if err := src.RemoveFromPlaylist(context.Background(), foreign.ID, []string{"ytm:v1"}); err == nil {
		t.Fatal("expected RemoveFromPlaylist on foreign playlist to fail")
	}

	// Local track ref into an owned YTM playlist must fail loudly.
	if err := src.AddToPlaylist(context.Background(), own.ID, []string{`C:\music\track.mp3`}); err == nil {
		t.Fatal("expected error adding local ref to YTM playlist")
	}

	// Deleting a foreign playlist calls SetPlaylistSaved(false) and records a tombstone.
	if err := src.DeletePlaylist(context.Background(), foreign.ID); err != nil {
		t.Fatalf("DeletePlaylist foreign: %v", err)
	}
	if len(unsavedIDs) != 1 || unsavedIDs[0] != "PLother" || len(deletedIDs) != 0 {
		t.Fatalf("unsavedIDs=%v deletedIDs=%v", unsavedIDs, deletedIDs)
	}

	// A stale pull that still sees PLother must not resurrect it.
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("stale syncStage1: %v", err)
	}
	if _, ok, _ := store.PlaylistByRemoteID(libID, "PLother"); ok {
		t.Fatal("foreign playlist was resurrected despite active tombstone")
	}

	// Once remote drops PLother, tombstone is reconciled away.
	remoteForeignPresent = false
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("reconcile syncStage1: %v", err)
	}
	if active, _ := store.ActiveTombstones(libID, 0); len(active) != 0 {
		t.Fatalf("expected tombstone reconciled, got %+v", active)
	}

	// Deleting owned calls deletePlaylist.
	if err := src.DeletePlaylist(context.Background(), own.ID); err != nil {
		t.Fatalf("DeletePlaylist own: %v", err)
	}
	if len(deletedIDs) != 1 || deletedIDs[0] != "PLown" {
		t.Fatalf("deletedIDs=%v, want [PLown]", deletedIDs)
	}
}

func TestYTMImportAndAddTargets(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCimp", Name: "Importer"}
	localLib, err := store.AddLibrary(library.Library{ID: "local:main", Kind: library.KindLocal, Name: "Local"})
	if err != nil {
		t.Fatal(err)
	}
	svc.libs[localLib.ID] = local.New(store, localLib, svc.art, nil)

	ytmLibID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}

	var savedCalls []string
	var likedCalls []string
	var createdOpts []ytm.CreatePlaylistOptions
	var addCalls []ytm.DedupeMode
	var returnDupOnAsk bool

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.setPlaylistSaved = func(_ context.Context, id string, saved bool) error {
			if saved {
				savedCalls = append(savedCalls, id)
			}
			return nil
		}
		ops.loadPlaylist = func(_ context.Context, id string) ([]YTMResult, string, error) {
			return []YTMResult{{VideoID: "tr1", Title: "Track One", Artist: "Art", Kind: "Song", Playable: true}}, "Remote Mix", nil
		}
		ops.getAddToPlaylistTargets = func(context.Context, string) ([]ytm.AddToPlaylistTarget, error) {
			return []ytm.AddToPlaylistTarget{
				{PlaylistID: "LM", Title: "Liked music"},
				{PlaylistID: "PLmine", Title: "My Mix", Subtitle: "3 tracks"},
				{PlaylistID: "OLAK5uy_alb", Title: "Album"},
			}, nil
		}
		ops.setSongLiked = func(_ context.Context, id string, _ ytm.SongLikedStatus) error {
			likedCalls = append(likedCalls, id)
			return nil
		}
		ops.createPlaylist = func(_ context.Context, opts ytm.CreatePlaylistOptions) (string, error) {
			createdOpts = append(createdOpts, opts)
			return "PLcreated", nil
		}
		ops.addSongsToPlaylist = func(_ context.Context, id string, vids []string, mode ytm.DedupeMode) error {
			addCalls = append(addCalls, mode)
			if returnDupOnAsk && mode == ytm.DedupeAsk {
				return ytm.ErrDuplicates
			}
			return nil
		}
	}

	// Importing a song into local stays local-only and never returns NeedsTarget.
	locRes, err := svc.ImportYTM(localLib.ID, YTMResult{VideoID: "locS1", Title: "Local Copy", Kind: "Song", Playable: true})
	if err != nil || locRes.NeedsTarget || len(savedCalls) != 0 || len(likedCalls) != 0 {
		t.Fatalf("local import = (%+v, %v), touched remote?", locRes, err)
	}

	// Importing a playlist into KindYTM saves it on YTM (owned=false) and hydrates tracks.
	plRes, err := svc.ImportYTM(ytmLibID, YTMResult{VideoID: "VLPLimp", Title: "Add YouTube Music playlist", Kind: "Playlist"})
	if err != nil || plRes.Tracks != 1 || plRes.Name != "Remote Mix" || len(savedCalls) != 1 || savedCalls[0] != "PLimp" {
		t.Fatalf("YTM playlist import = (%+v, %v), saved=%v", plRes, err, savedCalls)
	}
	if row, ok, _ := store.PlaylistByRemoteID(ytmLibID, "PLimp"); !ok || row.Owned || row.Name != "Remote Mix" {
		t.Fatalf("expected imported foreign playlist owned=false and remote name, got (%+v, %v)", row, ok)
	}

	// Importing a song into KindYTM asks the UI for a target.
	songHit := YTMResult{VideoID: "vidX", Title: "Choice Song", Artist: "Singer", Kind: "Song", Playable: true}
	songRes, err := svc.ImportYTM(ytmLibID, songHit)
	if err != nil || !songRes.NeedsTarget {
		t.Fatalf("YTM song import = (%+v, %v), want NeedsTarget=true", songRes, err)
	}

	targets, err := svc.YTMAddTargets(ytmLibID, "vidX")
	if err != nil || len(targets) != 1 || targets[0].RemoteID != "PLmine" || targets[0].HasVideo {
		t.Fatalf("YTMAddTargets = (%+v, %v)", targets, err)
	}

	// Duplicate handling: DedupeAsk -> Duplicate: true; AllowDuplicate -> DedupeAdd succeeds.
	returnDupOnAsk = true
	dupRes, err := svc.ImportYTMSong(ytmLibID, songHit, YTMSongTarget{PlaylistID: targets[0].PlaylistID})
	if err != nil || !dupRes.Duplicate {
		t.Fatalf("expected Duplicate=true, got (%+v, %v)", dupRes, err)
	}
	addRes, err := svc.ImportYTMSong(ytmLibID, songHit, YTMSongTarget{PlaylistID: targets[0].PlaylistID, AllowDuplicate: true})
	if err != nil || addRes.Duplicate || addRes.Tracks != 1 {
		t.Fatalf("AllowDuplicate import = (%+v, %v)", addRes, err)
	}
	if len(addCalls) != 2 || addCalls[0] != ytm.DedupeAsk || addCalls[1] != ytm.DedupeAdd {
		t.Fatalf("addCalls = %v", addCalls)
	}

	// HasVideo now reports true from local SQLite mirror.
	targets2, err := svc.YTMAddTargets(ytmLibID, "vidX")
	if err != nil || len(targets2) != 1 || !targets2[0].HasVideo {
		t.Fatalf("expected HasVideo=true after add, got (%+v, %v)", targets2, err)
	}

	// NewPlaylist creates PRIVATE playlist with vidX.
	newRes, err := svc.ImportYTMSong(ytmLibID, songHit, YTMSongTarget{NewPlaylist: "Fresh List"})
	if err != nil || newRes.PlaylistID == "" || len(createdOpts) != 1 || createdOpts[0].Privacy != ytm.PlaylistPrivate {
		t.Fatalf("NewPlaylist import = (%+v, %v), created=%+v", newRes, err, createdOpts)
	}

	// Liked puts song in Liked Music.
	if _, err := store.UpsertRemotePlaylist(ytmLibID, "Liked Music", "LM", false); err != nil {
		t.Fatal(err)
	}
	likeRes, err := svc.ImportYTMSong(ytmLibID, songHit, YTMSongTarget{Liked: true})
	if err != nil || likeRes.Tracks != 1 || len(likedCalls) != 1 || likedCalls[0] != "vidX" {
		t.Fatalf("Liked import = (%+v, %v), likedCalls=%v", likeRes, err, likedCalls)
	}
}

func TestMultiAccountYTMLibraries(t *testing.T) {
	svc, store := newYTMTestService(t)
	svc.ytmMgr.probeCredsFn = func(context.Context, *ytm.Client) error { return nil }
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getAccounts = func(context.Context) ([]ytm.Account, error) { return nil, nil }
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) { return nil, nil, nil }
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) { return nil, nil, nil }
	}
	svc.ytmMgr.validateCredsFn = func(_ context.Context, creds *Credentials) error {
		switch creds.CookieHeader {
		case "SAPISID=acc1; SID=s1":
			creds.ChannelID = "UCacc1"
			creds.Name = "Account One"
			creds.Email = "one@example.invalid"
		case "SAPISID=acc2; SID=s2":
			creds.ChannelID = "UCacc2"
			creds.Name = "Account Two"
			creds.Email = "two@example.invalid"
		default:
			return errors.New("unexpected cookie")
		}
		return nil
	}

	lib1, err := svc.CreateYTMLibraryWithCookie("Personal YTM", "First", "SAPISID=acc1; SID=s1")
	if err != nil {
		t.Fatalf("CreateYTMLibraryWithCookie 1: %v", err)
	}
	lib2, err := svc.CreateYTMLibraryWithCookie("Work YTM", "Second", "SAPISID=acc2; SID=s2")
	if err != nil {
		t.Fatalf("CreateYTMLibraryWithCookie 2: %v", err)
	}
	if lib1.ID == lib2.ID || strings.Contains(lib1.ID, ":") || strings.Contains(lib2.ID, ":") {
		t.Fatalf("unexpected library IDs: %q, %q", lib1.ID, lib2.ID)
	}

	// Duplicate account creation must be rejected.
	if _, err := svc.CreateYTMLibraryWithCookie("Dup YTM", "", "SAPISID=acc1; SID=s1"); err == nil {
		t.Fatal("expected duplicate YTM account creation to fail")
	}

	// Per-library authExpiry isolation and scoped ref client resolution.
	sess1 := svc.ytmMgr.session(lib1.ID)
	sess2 := svc.ytmMgr.session(lib2.ID)
	if sess1 == nil || sess2 == nil || sess1.client == nil || sess2.client == nil {
		t.Fatal("missing ytm sessions or clients")
	}
	c1, err1 := svc.ytmMgr.clientForRef(library.ScopedRemoteRef(library.KindYTM, lib1.ID, "vid1"))
	c2, err2 := svc.ytmMgr.clientForRef(library.ScopedRemoteRef(library.KindYTM, lib2.ID, "vid1"))
	if err1 != nil || err2 != nil || c1 != sess1.client || c2 != sess2.client {
		t.Fatalf("scoped refs did not resolve cleanly: (%v, %v)", err1, err2)
	}

	sess1.authExpired.Store(true)
	if sess2.authExpired.Load() {
		t.Fatal("expiring account 1 must not expire account 2")
	}
	if _, err := svc.ytmMgr.clientForRef(library.ScopedRemoteRef(library.KindYTM, lib1.ID, "vid1")); !errors.Is(err, ytm.ErrSessionExpired) {
		t.Fatalf("expired lib1 clientForRef err = %v, want ErrSessionExpired", err)
	}
	if c2After, err := svc.ytmMgr.clientForRef(library.ScopedRemoteRef(library.KindYTM, lib2.ID, "vid1")); err != nil || c2After != sess2.client {
		t.Fatalf("lib2 clientForRef after lib1 expiry = (%v, %v)", c2After, err)
	}

	// Unscoped fallback honors active -> primary -> anonymous.
	svc.SetActiveLibrary(lib2.ID)
	if got := svc.ytmMgr.resolveDefaultClient(); got != sess2.client {
		t.Fatal("active library client should win for unscoped fallback")
	}
	if got, err := svc.ytmMgr.clientForRef("ytm:vidOnly"); err != nil || got != sess2.client {
		t.Fatalf("unscoped ref should use resolveDefaultClient, got (%v, %v)", got, err)
	}

	// Independent libraries and ConnectedLibraries status.
	connected := svc.ConnectedLibraries()
	if len(connected) != 2 {
		t.Fatalf("ConnectedLibraries len = %d, want 2", len(connected))
	}
	for _, st := range connected {
		if st.LibraryID == lib1.ID && !st.Expired {
			t.Errorf("expected lib1 expired=true, got %+v", st)
		}
		if st.LibraryID == lib2.ID && st.Expired {
			t.Errorf("expected lib2 expired=false, got %+v", st)
		}
	}

	// Keyring-locked RemoveLibrary refuses to delete SQLite metadata so encrypted secrets aren't orphaned.
	origKS := svc.credStore.ks
	svc.credStore.ks = &memKeyStore{probeErr: errors.New("keyring unavailable")}
	if err := svc.RemoveLibrary(lib1.ID); err == nil {
		t.Fatal("RemoveLibrary succeeded when credential delete failed")
	}
	if _, err := store.LibraryRow(lib1.ID); err != nil {
		t.Fatalf("lib1 row was deleted despite credential delete failure: %v", err)
	}
	svc.credStore.ks = origKS

	// SignOutLibrary on lib1 leaves lib2 signed in and healthy.
	if err := svc.SignOutLibrary(lib1.ID, true); err != nil {
		t.Fatalf("SignOutLibrary(lib1, true): %v", err)
	}
	connected = svc.ConnectedLibraries()
	if len(connected) != 1 || connected[0].LibraryID != lib2.ID || !connected[0].SignedIn {
		t.Fatalf("after SignOutLibrary(lib1) connected = %+v, want only signed-in lib2", connected)
	}
}

func TestReSignInNormalizesBogusYTMAccountIDAndAllowsEmptyRecordedChannel(t *testing.T) {
	svc, store := newYTMTestService(t)
	svc.ytmMgr.probeCredsFn = func(context.Context, *ytm.Client) error { return nil }
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getAccounts = func(context.Context) ([]ytm.Account, error) { return nil, nil }
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) { return nil, nil, nil }
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) { return nil, nil, nil }
	}
	svc.ytmMgr.validateCredsFn = func(_ context.Context, creds *Credentials) error {
		switch creds.CookieHeader {
		case "SAPISID=acc1; SID=s1":
			creds.ChannelID = "UCacc1"
			creds.Name = "Account One"
			creds.Email = "one@example.invalid"
		case "SAPISID=other; SID=s2":
			creds.ChannelID = "UCother"
			creds.Name = "Other Account"
			creds.Email = "other@example.invalid"
		default:
			return errors.New("unexpected cookie")
		}
		return nil
	}

	// Legacy intermediate row where account_id literally contains "ytm_UC..."
	// and config is empty must still allow re-sign-in with channel "UCacc1",
	// while still rejecting a different channel ("UCother").
	if _, err := store.AddLibraryRow(sqlite.LibraryRow{
		Library:   library.Library{ID: "ytm_UCacc1", Kind: library.KindYTM, Name: "Recovered YTM"},
		AccountID: "ytm_UCacc1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReSignInLibraryWithCookie("ytm_UCacc1", "SAPISID=other; SID=s2"); err == nil {
		t.Fatal("expected different channel to be rejected on bogus ytm_UC account_id row")
	}
	if err := svc.ReSignInLibraryWithCookie("ytm_UCacc1", "SAPISID=acc1; SID=s1"); err != nil {
		t.Fatalf("ReSignInLibraryWithCookie(ytm_UCacc1): %v", err)
	}

	// Synthetic ytm_<hex> copied into account_id (not starting with UC) must not block re-sign-in.
	if _, err := store.AddLibraryRow(sqlite.LibraryRow{
		Library:   library.Library{ID: "ytm_deadbeef", Kind: library.KindYTM, Name: "Hex YTM"},
		AccountID: "ytm_deadbeef",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReSignInLibraryWithCookie("ytm_deadbeef", "SAPISID=other; SID=s2"); err != nil {
		t.Fatalf("ReSignInLibraryWithCookie(ytm_deadbeef): %v", err)
	}
}

func TestLikedBatch(t *testing.T) {
	for _, stop := range []error{ytm.ErrRateLimited, ytm.ErrSessionExpired, &ytm.InnerTubeError{ResponseCode: 429}} {
		svc, store := newYTMTestService(t)
		var calls []string
		var events []ActivityEvent
		svc.emitHook = func(name string, data any) {
			if name == eventActivity {
				events = append(events, data.(ActivityEvent))
			}
		}
		svc.ytmOpsOverride = func(ops *ytmAccountOps) {
			ops.setSongLiked = func(_ context.Context, id string, _ ytm.SongLikedStatus) error {
				calls = append(calls, id)
				switch id {
				case "bad":
					return errors.New("unavailable")
				case "stop":
					return stop
				}
				return nil
			}
		}
		id, err := svc.ensureYTMLibrary(&Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCbatch", Name: "Batch"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.UpsertRemoteTrack(id, library.KindYTM, sqlite.TrackRow{NativeID: "saved", Title: "Saved"}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetLiked(library.ScopedRemoteRef(library.KindYTM, id, "saved"), true); err != nil {
			t.Fatal(err)
		}
		var queue []LikeTarget
		for _, name := range []string{"saved", "bad", "ok", "stop", "last"} {
			queue = append(queue, LikeTarget{LibraryID: id, Ref: "ytm:" + name})
		}
		if _, err := svc.SetLikedBatch(make([]LikeTarget, 51), true); err == nil {
			t.Fatal("accepted oversized batch")
		}
		failed, err := svc.SetLikedBatch(queue, true)
		if err != nil || !slices.Equal(failed, []string{"ytm:bad", "ytm:stop", "ytm:last"}) {
			t.Fatalf("failed refs: %v, %v", failed, err)
		}
		if !slices.Equal(calls, []string{"bad", "ok", "stop"}) {
			t.Fatalf("remote calls: %v", calls)
		}
		if len(events) < 3 || events[0].State != "running" || events[len(events)-1].State != "error" {
			t.Fatalf("progress: %v", events)
		}
	}
}

func TestToggleLikeRoutesToActiveYTMLibraryAndUpsertsTrack(t *testing.T) {
	svc, store := newYTMTestService(t)
	svc.ytmMgr.probeCredsFn = func(context.Context, *ytm.Client) error { return nil }
	svc.ytmMgr.validateCredsFn = func(_ context.Context, creds *Credentials) error {
		creds.ChannelID = "UClike"
		creds.Name = "Liker"
		creds.Email = "liker@example.invalid"
		return nil
	}

	var (
		initSyncOnce sync.Once
		initSyncDone = make(chan struct{})
	)
	var remoteCalls []struct {
		id     string
		status ytm.SongLikedStatus
	}
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getAccounts = func(context.Context) ([]ytm.Account, error) { return nil, nil }
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) { return nil, nil, nil }
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			initSyncOnce.Do(func() { close(initSyncDone) })
			return nil, nil, nil
		}
		ops.setSongLiked = func(_ context.Context, id string, st ytm.SongLikedStatus) error {
			remoteCalls = append(remoteCalls, struct {
				id     string
				status ytm.SongLikedStatus
			}{id: id, status: st})
			return nil
		}
	}

	ytmLib, err := svc.CreateYTMLibraryWithCookie("Liker YTM", "", "SAPISID=lk; SID=s1")
	if err != nil {
		t.Fatalf("CreateYTMLibraryWithCookie: %v", err)
	}
	<-initSyncDone
	deadline := time.Now().Add(2 * time.Second)
	for svc.isScanningLibrary(ytmLib.ID) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	lm, err := store.UpsertRemotePlaylist(ytmLib.ID, "Liked Music", "LM", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertRemoteTrack(ytmLib.ID, library.KindYTM, sqlite.TrackRow{NativeID: "vidOld", Title: "Older Song"}); err != nil {
		t.Fatal(err)
	}
	oldRef := library.ScopedRemoteRef(library.KindYTM, ytmLib.ID, "vidOld")
	if err := store.AddToPlaylist(lm.ID, []string{oldRef}); err != nil {
		t.Fatal(err)
	}

	localLib, err := store.AddLibrary(library.Library{ID: "local:main", Kind: library.KindLocal, Name: "Local"})
	if err != nil {
		t.Fatal(err)
	}
	svc.libs[localLib.ID] = local.New(store, localLib, svc.art, nil)

	// Populate ytmIndex as a Ctrl+F search result would, without touching SQLite yet.
	svc.ytm.put(ytmTrack{
		ID:         "vidCtrlF",
		Title:      "Ctrl+F Song",
		Artist:     "Search Artist",
		Album:      "Search Album",
		DurationMs: 185000,
	})

	// With the YTM library active, toggling an unscoped Ctrl+F ref sends the remote
	// write, upserts the track, prepends it to the head of Liked Music, and reports
	// Liked("ytm:vidCtrlF") == true.
	svc.SetActiveLibrary(ytmLib.ID)
	liked, err := svc.ToggleLike("ytm:vidCtrlF")
	if err != nil || !liked {
		t.Fatalf("ToggleLike(+) = (%v, %v), want (true, nil)", liked, err)
	}
	if len(remoteCalls) != 1 || remoteCalls[0].id != "vidCtrlF" || remoteCalls[0].status != ytm.SongLikedStatusLiked {
		t.Fatalf("remoteCalls = %+v, want [{vidCtrlF Liked}]", remoteCalls)
	}
	if got, err := svc.Liked("ytm:vidCtrlF"); err != nil || !got {
		t.Fatalf("Liked(unscoped) = (%v, %v), want (true, nil)", got, err)
	}
	scopedRef := library.ScopedRemoteRef(library.KindYTM, ytmLib.ID, "vidCtrlF")
	if tr, ok, err := store.TrackByRef(scopedRef); err != nil || !ok || tr.Title != "Ctrl+F Song" {
		t.Fatalf("upserted TrackByRef = (%+v, %v, %v)", tr, ok, err)
	}
	lmTracks, err := store.PlaylistTracks(lm.ID, 10, 0)
	if err != nil || len(lmTracks) != 2 || lmTracks[0].Ref != scopedRef || lmTracks[1].Ref != oldRef {
		t.Fatalf("Liked Music order = (%+v, %v), want [%s, %s]", lmTracks, err, scopedRef, oldRef)
	}

	// Toggling again unlikes remotely and removes it.
	liked, err = svc.ToggleLike("ytm:vidCtrlF")
	if err != nil || liked {
		t.Fatalf("ToggleLike(-) = (%v, %v), want (false, nil)", liked, err)
	}
	if len(remoteCalls) != 2 || remoteCalls[1].status != ytm.SongLikedStatusNeutral {
		t.Fatalf("remoteCalls after unlike = %+v", remoteCalls)
	}

	// Switching active library to Local keeps unscoped Ctrl+F likes local-only.
	svc.SetActiveLibrary(localLib.ID)
	liked, err = svc.ToggleLike("ytm:vidCtrlF")
	if err != nil || !liked {
		t.Fatalf("local ToggleLike = (%v, %v)", liked, err)
	}
	if len(remoteCalls) != 2 {
		t.Fatalf("local active library triggered unexpected remote like call: %+v", remoteCalls)
	}

	// Scoped YTM ref still routes to its owning YTM library even while Local is active.
	liked, err = svc.ToggleLike(scopedRef)
	if err != nil || !liked {
		t.Fatalf("scoped ToggleLike = (%v, %v)", liked, err)
	}
	if len(remoteCalls) != 3 || remoteCalls[2].status != ytm.SongLikedStatusLiked {
		t.Fatalf("remoteCalls after scoped like = %+v", remoteCalls)
	}
}

func TestYTMSyncLikedMusicOrderLikesReconcileAndOrphanAlbumPrune(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCkasaki", Name: "Kasaki Nomaraba"}

	deletedPlaylistPresent := true
	lmItems := []YTMResult{
		{VideoID: "vidPhoenix", Title: "Phoenix EP", Artist: "Zenless Zone Zero", Kind: "Video", Playable: true},
		{VideoID: "vidAPT", Title: "APT.", Artist: "ROSÉ, Bruno Mars", Album: "rosie", Kind: "Song", Playable: true},
	}

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = func(context.Context) ([]YTMResult, bool, error) {
			return lmItems, true, nil
		}
		// FEmusic_liked_videos omits liked MVs and only returns APT.
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return []ytm.Song{{ID: "vidAPT", Name: "APT."}}, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			pls := []ytm.Playlist{{ID: "LM", Name: "Liked Music"}}
			if deletedPlaylistPresent {
				pls = append(pls, ytm.Playlist{ID: "PLcapek", Name: "capek :(", OwnerID: "UCkasaki"})
			}
			return pls, nil, nil
		}
		ops.loadPlaylist = func(_ context.Context, id string) ([]YTMResult, string, error) {
			if id == "PLcapek" {
				return []YTMResult{
					{VideoID: "vidCapek1", Title: "Stale Song", Artist: "Art", Album: "Capek Album", Kind: "Song", Playable: true},
				}, "capek :(", nil
			}
			return nil, "", nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)
	svc.SetActiveLibrary(libID)

	pls, err := src.syncStage1(context.Background())
	if err != nil {
		t.Fatalf("syncStage1 #1: %v", err)
	}
	if len(pls) != 1 {
		t.Fatalf("playlists = %+v, want 1", pls)
	}
	if err := src.hydratePlaylist(context.Background(), pls[0]); err != nil {
		t.Fatalf("hydratePlaylist: %v", err)
	}

	// Verify LM uses loadLikedPlaylist order (Phoenix EP ahead of APT.) and reconciles likes.
	lm, ok, err := store.PlaylistByRemoteID(libID, "LM")
	if err != nil || !ok {
		t.Fatalf("PlaylistByRemoteID(LM) = (%+v, %v, %v)", lm, ok, err)
	}
	tracks, err := store.PlaylistTracks(lm.ID, 10, 0)
	if err != nil || len(tracks) != 2 || tracks[0].NativeID != "vidPhoenix" || tracks[1].NativeID != "vidAPT" {
		t.Fatalf("Liked Music order = (%+v, %v), want [vidPhoenix, vidAPT]", tracks, err)
	}
	if ok, _ := svc.Liked("ytm:vidPhoenix"); !ok {
		t.Fatal("expected Phoenix EP liked in molow")
	}

	// Capek Album is present before deletion.
	albumsBefore, _, err := store.Albums(libID, 20, 0)
	if err != nil || len(albumsBefore) != 2 {
		t.Fatalf("albums before delete = (%+v, %v), want 2", albumsBefore, err)
	}

	// Delete capek :( remotely and unlike APT. on YTM, then sync again.
	deletedPlaylistPresent = false
	lmItems = lmItems[:1]
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("syncStage1 #2: %v", err)
	}

	if ok, _ := svc.Liked("ytm:vidAPT"); ok {
		t.Fatal("APT. unliked on YTM should be unliked in molow after sync")
	}
	albumsAfter, _, err := store.Albums(libID, 20, 0)
	if err != nil || len(albumsAfter) != 0 {
		t.Fatalf("albums after capek :( deleted + APT. unliked = (%+v, %v), want 0", albumsAfter, err)
	}
}

// TestHydratePlaylistsEmitsReadyOncePerPass pins the batch pass: one ready
// event for the whole pass, not one per playlist.
func TestHydratePlaylistsEmitsReadyOncePerPass(t *testing.T) {
	svc, _ := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCreadyonce", Name: "Ready Once"}

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = func(context.Context) ([]YTMResult, bool, error) {
			return nil, true, nil
		}
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return nil, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			return []ytm.Playlist{
				{ID: "PLone", Name: "One", OwnerID: "UCreadyonce"},
				{ID: "PLtwo", Name: "Two", OwnerID: "UCreadyonce"},
			}, nil, nil
		}
		ops.loadPlaylist = func(_ context.Context, id string) ([]YTMResult, string, error) {
			return []YTMResult{
				{VideoID: "vid" + id, Title: "Song", Artist: "Art", Album: "Album", Kind: "Song", Playable: true},
			}, id, nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)
	pls, err := src.syncStage1(context.Background())
	if err != nil || len(pls) != 2 {
		t.Fatalf("syncStage1 = (%+v, %v), want 2 playlists", pls, err)
	}

	var readyCount atomic.Int32
	svc.emitHook = func(name string, data any) {
		if name != eventLibrary {
			return
		}
		if p, ok := data.(LibraryProgress); ok && p.LibraryID == libID && p.State == "ready" {
			readyCount.Add(1)
		}
	}
	src.hydrateRemainingPlaylists(context.Background(), pls)
	if got := readyCount.Load(); got != 1 {
		t.Fatalf("ready events for one batch pass = %d, want 1", got)
	}
}

// TestYTMSyncLikedMusicTrustsCompleteLM pins the v1.9.1 wiring: a complete
// LM response is the full list on its own, and the liked-videos browse
// endpoint only fills in when LM reports incomplete.
func TestYTMSyncLikedMusicTrustsCompleteLM(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCtrust", Name: "Trust"}

	lmComplete := true
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = func(context.Context) ([]YTMResult, bool, error) {
			return []YTMResult{
				{VideoID: "vidA", Title: "A", Artist: "Art", Kind: "Song", Playable: true},
				{VideoID: "vidB", Title: "B", Artist: "Art", Kind: "Song", Playable: true},
			}, lmComplete, nil
		}
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return []ytm.Song{{ID: "vidB", Name: "B"}, {ID: "vidC", Name: "C"}}, nil, nil
		}
		ops.getLikedSongsCont = func(context.Context, string) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return nil, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			return []ytm.Playlist{{ID: "LM", Name: "Liked Music"}}, nil, nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)

	ids := func() []string {
		lm, ok, err := store.PlaylistByRemoteID(libID, "LM")
		if err != nil || !ok {
			t.Fatalf("PlaylistByRemoteID(LM) = (%+v, %v, %v)", lm, ok, err)
		}
		rows, err := store.PlaylistTracks(lm.ID, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.NativeID
		}
		return out
	}

	// Complete LM wins alone: vidC exists only in the browse endpoint and
	// must not be merged in.
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("syncStage1 complete: %v", err)
	}
	if got := ids(); len(got) != 2 || got[0] != "vidA" || got[1] != "vidB" {
		t.Fatalf("complete LM tracks = %v, want [vidA vidB]", got)
	}

	// Incomplete LM falls back to the browse endpoint, deduped in LM order.
	lmComplete = false
	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("syncStage1 incomplete: %v", err)
	}
	if got := ids(); len(got) != 3 || got[0] != "vidA" || got[1] != "vidB" || got[2] != "vidC" {
		t.Fatalf("incomplete LM tracks = %v, want [vidA vidB vidC]", got)
	}
}

func TestYTMPlaylistFeedServesCachedWhileRevalidating(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCswr", Name: "Cache First"}

	started := make(chan struct{}, 4)
	release := make(chan struct{})
	remoteVersion := 1

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = func(context.Context) ([]YTMResult, bool, error) {
			return nil, true, nil
		}
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return nil, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			return []ytm.Playlist{{ID: "PLtuyu", Name: "tuyu lofi", OwnerID: "UCswr"}}, nil, nil
		}
		ops.loadPlaylist = func(ctx context.Context, id string) ([]YTMResult, string, error) {
			if id != "PLtuyu" {
				return nil, "", nil
			}
			if remoteVersion == 1 {
				return []YTMResult{
					{VideoID: "vidOld", Title: "Old Track", Artist: "TUYU", Album: "Album", Kind: "Song", Playable: true},
				}, "tuyu lofi", nil
			}
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, "", ctx.Err()
			}
			return []YTMResult{
				{VideoID: "vidOld", Title: "Old Track", Artist: "TUYU", Album: "Album", Kind: "Song", Playable: true},
				{VideoID: "vidNew", Title: "New Track", Artist: "TUYU", Album: "Album", Kind: "Song", Playable: true},
			}, "tuyu lofi", nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatalf("ensureYTMLibrary: %v", err)
	}
	src := svc.libs[libID].(*ytmSource)
	pls, err := src.syncStage1(context.Background())
	if err != nil || len(pls) != 1 {
		t.Fatalf("syncStage1 = (%+v, %v), want 1 playlist", pls, err)
	}
	pl := pls[0]

	// Initial open hydrates synchronously because the playlist is uncached.
	page, err := src.Feed(context.Background(), "playlist:"+pl.ID, "", 50)
	if err != nil || len(page.Shelves) != 1 || len(page.Shelves[0].Items) != 1 || page.Shelves[0].Items[0].NativeID != "vidOld" {
		t.Fatalf("initial Feed = (%+v, %v), want [vidOld]", page, err)
	}

	// Age SyncTime past ytmOpenStaleAge and block remote fetches; Feed must
	// still return the cached row immediately and refresh in the background.
	staleAt := time.Now().Add(-ytmOpenStaleAge - time.Minute).Unix()
	if err := store.SetSyncTime(libID, "playlist:"+pl.RemoteID, staleAt); err != nil {
		t.Fatalf("SetSyncTime: %v", err)
	}
	remoteVersion = 2

	done := make(chan library.Page, 1)
	go func() {
		p, feedErr := src.Feed(context.Background(), "playlist:"+pl.ID, "", 50)
		if feedErr != nil {
			t.Errorf("stale cached Feed: %v", feedErr)
		}
		done <- p
	}()

	select {
	case page = <-done:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("cached Feed blocked on remote hydration")
	}
	if len(page.Shelves) != 1 || len(page.Shelves[0].Items) != 1 || page.Shelves[0].Items[0].NativeID != "vidOld" {
		close(release)
		t.Fatalf("cached Feed items = %+v, want [vidOld]", page)
	}

	// Second Feed call while refresh is in flight also returns immediately
	// without spawning a duplicate remote fetch.
	page2, err := src.Feed(context.Background(), "playlist:"+pl.ID, "", 50)
	if err != nil || len(page2.Shelves) != 1 || len(page2.Shelves[0].Items) != 1 {
		close(release)
		t.Fatalf("second cached Feed = (%+v, %v)", page2, err)
	}

	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("expected background revalidation to start")
	}
	close(release)
	svc.wg.Wait()

	select {
	case <-started:
		t.Fatal("duplicate background revalidation started while already refreshing")
	default:
	}

	page3, err := src.Feed(context.Background(), "playlist:"+pl.ID, "", 50)
	if err != nil || len(page3.Shelves) != 1 || len(page3.Shelves[0].Items) != 2 || page3.Shelves[0].Items[1].NativeID != "vidNew" {
		t.Fatalf("revalidated Feed = (%+v, %v), want [vidOld, vidNew]", page3, err)
	}
}

func TestYTMAddToPlaylistSyncsUnscopedRefAndReportsDuplicates(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCadd", Name: "Adder"}

	var gotPrivacies []ytm.PlaylistPrivacy
	var dupMode ytm.DedupeMode
	var batches [][]string
	returnDup := false

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.createPlaylist = func(_ context.Context, opts ytm.CreatePlaylistOptions) (string, error) {
			gotPrivacies = append(gotPrivacies, opts.Privacy)
			return "PLpub", nil
		}
		ops.addSongsToPlaylist = func(_ context.Context, _ string, ids []string, mode ytm.DedupeMode) error {
			batches = append(batches, ids)
			dupMode = mode
			if returnDup {
				return ytm.ErrDuplicates
			}
			return nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}

	pl, err := svc.CreatePlaylist(libID, "Shared Mix", "public")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if len(gotPrivacies) != 1 || gotPrivacies[0] != ytm.PlaylistPublic {
		t.Fatalf("privacy = %v, want [PUBLIC]", gotPrivacies)
	}

	// Put track metadata only in the runtime ytmIndex (e.g. Up Next / artist view)
	// and pass an unscoped ref into AddToPlaylist.
	svc.ytm.put(ytmTrack{ID: "vidE2b", Title: "Unscoped Song", Artist: "Singer", Album: "Single"})
	if err := svc.AddToPlaylist(libID, pl.ID, []string{"ytm:vidE2b"}); err != nil {
		t.Fatalf("AddToPlaylist unscoped: %v", err)
	}
	if dupMode != ytm.DedupeAsk {
		t.Fatalf("dedupe mode = %v, want DedupeAsk", dupMode)
	}
	tracks, err := store.PlaylistTracks(pl.ID, 10, 0)
	if err != nil || len(tracks) != 1 || tracks[0].Title != "Unscoped Song" {
		t.Fatalf("PlaylistTracks = (%+v, %v), want [Unscoped Song]", tracks, err)
	}

	refs := []string{tracks[0].Ref, "ytm:vidE2b", "ytm:new", "ytm:new"}
	if err := svc.AddToPlaylist(libID, pl.ID, refs); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 || strings.Join(batches[1], ",") != "new" {
		t.Fatalf("unexpected remote additions: %v", batches)
	}
	if err := svc.AddToPlaylist(libID, pl.ID, refs); err == nil || !strings.Contains(err.Error(), "already in") || len(batches) != 2 {
		t.Fatalf("duplicate batch: %v, calls: %v", err, batches)
	}
	returnDup = true
	if err := svc.AddToPlaylist(libID, pl.ID, []string{"ytm:remoteOnly"}); err == nil || !strings.Contains(err.Error(), "already in") {
		t.Fatalf("duplicate AddToPlaylist = %v, want already in error", err)
	}
}

// Stage 1 must not download Liked Music artwork. The rows keep their thumbnail
// URLs, and the first open of Liked Music resolves the missing covers.
func TestYTMLikedMusicCoversResolveOnOpen(t *testing.T) {
	svc, store := newYTMTestService(t)
	creds := &Credentials{CookieHeader: "SAPISID=s; SID=id", ChannelID: "UCcover", Name: "Covers"}

	coverBytes := testCoverBytes(t)
	wantCover, err := svc.art.Put(coverBytes)
	if err != nil || wantCover == "" {
		t.Fatalf("art.Put = (%q, %v)", wantCover, err)
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write(coverBytes)
	}))
	t.Cleanup(srv.Close)
	thumbA := srv.URL + "/a.jpg"
	thumbB := srv.URL + "/b.jpg"

	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = func(context.Context) ([]YTMResult, bool, error) {
			return []YTMResult{
				{VideoID: "vidA", Title: "A", Artist: "Art", Thumbnail: thumbA, Kind: "Song", Playable: true},
				{VideoID: "vidB", Title: "B", Artist: "Art", Thumbnail: thumbB, Kind: "Song", Playable: true},
				{VideoID: "vidC", Title: "C", Artist: "Art", Thumbnail: thumbA, Kind: "Song", Playable: true},
			}, true, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			return []ytm.Playlist{{ID: "LM", Name: "Liked Music"}}, nil, nil
		}
	}

	libID, err := svc.ensureYTMLibrary(creds)
	if err != nil {
		t.Fatal(err)
	}
	src := svc.libs[libID].(*ytmSource)

	if _, err := src.syncStage1(context.Background()); err != nil {
		t.Fatalf("syncStage1: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("stage 1 fetched %d covers, want 0", hits.Load())
	}
	lm, ok, err := store.PlaylistByRemoteID(libID, "LM")
	if err != nil || !ok {
		t.Fatalf("PlaylistByRemoteID(LM) = (%+v, %v, %v)", lm, ok, err)
	}
	tracks, err := store.PlaylistTracks(lm.ID, 10, 0)
	if err != nil || len(tracks) != 3 {
		t.Fatalf("PlaylistTracks = (%+v, %v), want 3 tracks", tracks, err)
	}
	for _, tr := range tracks {
		if tr.CoverID != "" {
			t.Fatalf("track %s CoverID = %q after stage 1, want empty", tr.NativeID, tr.CoverID)
		}
	}
	states, _ := store.RemoteTrackCovers(libID)
	if states["vidA"].ThumbnailURL != thumbA || states["vidB"].ThumbnailURL != thumbB {
		t.Fatalf("thumbnail URLs after stage 1 = %+v, want stored URLs", states)
	}

	page, err := src.Feed(context.Background(), "playlist:"+lm.ID, "", 50)
	if err != nil {
		t.Fatalf("Feed(LM): %v", err)
	}
	if len(page.Shelves) != 1 || len(page.Shelves[0].Items) != 3 {
		t.Fatalf("Feed(LM) page = %+v, want 3 items", page)
	}
	// Feed stays off the network for covers. The single-flight resolver runs
	// in the background and the assertions below wait for it.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := store.PlaylistTracks(lm.ID, 10, 0)
		if err == nil && len(rows) == 3 && rows[0].CoverID == wantCover && rows[1].CoverID == wantCover {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	rows, err := store.PlaylistTracks(lm.ID, 10, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("PlaylistTracks after open = (%+v, %v)", rows, err)
	}
	for _, tr := range rows {
		if tr.CoverID != wantCover {
			t.Fatalf("track %s CoverID after open = %q, want %q", tr.NativeID, tr.CoverID, wantCover)
		}
	}
	// Two distinct URLs over HTTP, each fetched once. The resolver dedups by
	// URL, so a second open must not fetch again.
	if hits.Load() != 2 {
		t.Fatalf("cover fetches after open = %d, want 2 distinct URLs", hits.Load())
	}
	if _, err := src.Feed(context.Background(), "playlist:"+lm.ID, "", 50); err != nil {
		t.Fatalf("Feed(LM) second open: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != 2 {
		t.Fatalf("cover fetches after second open = %d, want still 2", hits.Load())
	}
}

func TestGuestYTMLibraryLifecycleAndLocalOperations(t *testing.T) {
	svc, store := newYTMTestService(t)
	ks := &memKeyStore{}
	setKeyStoreForTest(t, ks)
	cs, err := defaultCredentialStore()
	if err != nil {
		t.Fatalf("defaultCredentialStore: %v", err)
	}
	svc.credStore = cs

	// Create a signed-in library first to confirm an active guest library stays isolated
	// on the anonymous client rather than borrowing another account's session.
	signedInID, err := svc.ensureYTMLibrary(&Credentials{
		CookieHeader: "SAPISID=acc1; SID=s1",
		ChannelID:    "UCother",
		Name:         "Signed In YTM",
		Email:        "other@example.com",
	})
	if err != nil {
		t.Fatalf("ensureYTMLibrary: %v", err)
	}

	// Guest library creation must succeed even when the system keyring is unavailable.
	ks.probeErr = errors.New("org.freedesktop.secrets unavailable")
	guestLib, err := svc.CreateYTMLibraryGuest("", "Guest browse")
	if err != nil {
		t.Fatalf("CreateYTMLibraryGuest: %v", err)
	}
	if guestLib.Name != "YouTube Music" || guestLib.Status != library.StatusReady {
		t.Fatalf("guestLib = %+v, want ready YouTube Music", guestLib)
	}

	var guestStatus *LibraryAuthStatus
	for _, st := range svc.ConnectedLibraries() {
		if st.LibraryID == guestLib.ID {
			copySt := st
			guestStatus = &copySt
			break
		}
	}
	if guestStatus == nil || !guestStatus.Guest || guestStatus.SignedIn || guestStatus.Expired {
		t.Fatalf("guest status = %+v, want Guest=true, SignedIn=false, Expired=false", guestStatus)
	}

	// Active guest library must resolve scoped and default clients anonymously.
	svc.SetActiveLibrary(guestLib.ID)
	scopedRef := library.ScopedRemoteRef(library.KindYTM, guestLib.ID, "vidGuest1")
	cScoped, err := svc.ytmMgr.clientForRef(scopedRef)
	if err != nil || cScoped == nil || cScoped.Auth() != nil {
		t.Fatalf("guest clientForRef = (%v, %v), want non-nil anonymous client (Auth()==nil)", cScoped, err)
	}
	cDefault := svc.ytmMgr.resolveDefaultClient()
	if cDefault == nil || cDefault.Auth() != nil {
		t.Fatalf("guest resolveDefaultClient = %v, want anonymous client (Auth()==nil)", cDefault)
	}
	svc.SetActiveLibrary(signedInID)
	if cSigned := svc.ytmMgr.resolveDefaultClient(); cSigned == nil || cSigned.Auth() == nil {
		t.Fatalf("signed-in resolveDefaultClient = %v, want signed-in client (Auth()!=nil)", cSigned)
	}
	svc.SetActiveLibrary(guestLib.ID)

	// Likes stay local in SQLite and populate Liked Music.
	svc.ytm.put(ytmTrack{
		ID:         "vidGuest1",
		Title:      "Guest Song",
		Artist:     "Guest Artist",
		Album:      "Guest Album",
		DurationMs: 180000,
		ArtistID:   "UCguestartist",
	})
	liked, err := svc.ToggleLike(scopedRef)
	if err != nil || !liked {
		t.Fatalf("ToggleLike(+) = (%v, %v), want (true, nil)", liked, err)
	}
	if got, err := svc.Liked(scopedRef); err != nil || !got {
		t.Fatalf("Liked = (%v, %v), want (true, nil)", got, err)
	}
	lm, ok, err := store.PlaylistByRemoteID(guestLib.ID, ytmLikedPlaylistRemoteID)
	if err != nil || !ok {
		t.Fatalf("Liked Music playlist missing after guest like: (%+v, %v, %v)", lm, ok, err)
	}

	// Local playlists, YTMAddTargets, ImportYTMSong, and RescanLibrary work offline from Google.
	pl, err := svc.CreatePlaylist(guestLib.ID, "Roadtrip", "public")
	if err != nil || pl.RemoteID != "" || !pl.Owned {
		t.Fatalf("CreatePlaylist = (%+v, %v), want local owned playlist", pl, err)
	}
	targets, err := svc.YTMAddTargets(guestLib.ID, "vidGuest1")
	if err != nil || len(targets) != 1 || targets[0].PlaylistID != pl.ID || targets[0].HasVideo {
		t.Fatalf("YTMAddTargets = (%+v, %v)", targets, err)
	}
	imp, err := svc.ImportYTMSong(guestLib.ID, YTMResult{VideoID: "vidGuest1", Title: "Guest Song"}, YTMSongTarget{PlaylistID: pl.ID})
	if err != nil || imp.Tracks != 1 {
		t.Fatalf("ImportYTMSong = (%+v, %v)", imp, err)
	}
	dup, err := svc.ImportYTMSong(guestLib.ID, YTMResult{VideoID: "vidGuest1", Title: "Guest Song"}, YTMSongTarget{PlaylistID: pl.ID})
	if err != nil || !dup.Duplicate {
		t.Fatalf("duplicate ImportYTMSong = (%+v, %v), want Duplicate=true", dup, err)
	}
	if err := svc.RenamePlaylist(guestLib.ID, pl.ID, "Night Drive"); err != nil {
		t.Fatalf("RenamePlaylist: %v", err)
	}
	if err := svc.RemoveFromPlaylist(guestLib.ID, pl.ID, []string{scopedRef}); err != nil {
		t.Fatalf("RemoveFromPlaylist: %v", err)
	}
	if err := svc.RescanLibrary(guestLib.ID); err != nil {
		t.Fatalf("RescanLibrary(guest): %v", err)
	}

	// Local play history feeds the local recommendation algorithm in guest mode.
	now := time.Now()
	for i := 0; i < 3; i++ {
		if _, err := store.RecordPlay(sqlite.PlayEvent{
			LibraryID:  guestLib.ID,
			Ref:        scopedRef,
			Title:      "Guest Song",
			Artist:     "Guest Artist",
			Album:      "Guest Album",
			DurationMs: 180000,
			StartedAt:  now.Add(-time.Duration(i+1) * time.Minute).Unix(),
			PlayedMs:   180000,
			Completed:  true,
		}); err != nil {
			t.Fatalf("RecordPlay: %v", err)
		}
	}
	guestSrc := svc.libs[guestLib.ID].(*ytmSource)
	var sawAuthed bool
	guestSrc.homeDeps = &ytmHomeDeps{
		getBrowsePage: func(_ context.Context, _ string, _ *string, _ *string, authed bool) (*ytm.FeedLoadResult, error) {
			sawAuthed = authed
			return &ytm.FeedLoadResult{
				Layouts: []ytm.MediaItemLayout{{
					Type:  ytm.LayoutTypeGridAlt,
					Items: []ytm.MediaItem{&ytm.Song{ID: "vidRec1", Name: "Anon Pick", Artists: []ytm.Artist{{Name: "Rec Artist"}}}},
				}},
			}, nil
		},
		getSongRelated: func(_ context.Context, songID string) ([]ytm.RelatedGroup, error) {
			if songID != "vidGuest1" {
				return nil, nil
			}
			return []ytm.RelatedGroup{{
				Items: []ytm.MediaItem{
					&ytm.Song{ID: "vidRel1", Name: "Related 1", Artists: []ytm.Artist{{Name: "Art 1"}}},
					&ytm.Song{ID: "vidRel2", Name: "Related 2", Artists: []ytm.Artist{{Name: "Art 2"}}},
					&ytm.Song{ID: "vidRel3", Name: "Related 3", Artists: []ytm.Artist{{Name: "Art 3"}}},
					&ytm.Song{ID: "vidRel4", Name: "Related 4", Artists: []ytm.Artist{{Name: "Art 4"}}},
				},
			}}, nil
		},
	}
	page, err := guestSrc.homePage(context.Background(), 20)
	if err != nil {
		t.Fatalf("guest homePage: %v", err)
	}
	if sawAuthed {
		t.Fatal("guest homePage used authed=true, want authed=false")
	}
	hasBecause := false
	for _, sh := range page.Shelves {
		if strings.HasPrefix(sh.Title, "Because you like ") {
			hasBecause = true
		}
	}
	if !hasBecause {
		t.Fatalf("guest homePage shelves = %+v, want 'Because you like ...' from local taste", page.Shelves)
	}

	// Upgrading the guest library clears guest mode, preserves local guest playlists,
	// and syncs Liked Music from the newly linked Google account (option A).
	ks.probeErr = nil
	svc.ytmMgr.validateCredsFn = func(_ context.Context, c *Credentials) error {
		c.ChannelID = "UCupgraded"
		c.Name = "Upgraded Account"
		c.Email = "upgraded@example.com"
		return nil
	}
	var syncDone = make(chan struct{})
	var syncOnce sync.Once
	svc.ytmOpsOverride = func(ops *ytmAccountOps) {
		ops.loadLikedPlaylist = nil
		ops.getAccounts = func(context.Context) ([]ytm.Account, error) { return nil, nil }
		ops.getLikedSongs = func(context.Context) ([]ytm.Song, *ytm.BuiltInContinuation, error) {
			return []ytm.Song{{ID: "vidAcct1", Name: "Account Liked"}}, nil, nil
		}
		ops.getLibraryPlaylists = func(context.Context) ([]ytm.Playlist, *ytm.BuiltInContinuation, error) {
			syncOnce.Do(func() { close(syncDone) })
			return nil, nil, nil
		}
	}
	row, err := store.LibraryRow(guestLib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.applyReSignIn(row, &Credentials{CookieHeader: "SAPISID=up; SID=up"}); err != nil {
		t.Fatalf("applyReSignIn(guest): %v", err)
	}
	<-syncDone
	deadline := time.Now().Add(2 * time.Second)
	for svc.isScanningLibrary(guestLib.ID) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	var upgradedStatus *LibraryAuthStatus
	for _, st := range svc.ConnectedLibraries() {
		if st.LibraryID == guestLib.ID {
			copySt := st
			upgradedStatus = &copySt
			break
		}
	}
	if upgradedStatus == nil || upgradedStatus.Guest || !upgradedStatus.SignedIn {
		t.Fatalf("upgraded status = %+v, want Guest=false, SignedIn=true", upgradedStatus)
	}
	// Pre-upgrade local guest playlist remains intact and editable locally.
	if err := svc.AddToPlaylist(guestLib.ID, pl.ID, []string{"ytm:vidAcct1"}); err != nil {
		t.Fatalf("AddToPlaylist on pre-upgrade local playlist after sign-in: %v", err)
	}
	if err := svc.DeletePlaylist(guestLib.ID, pl.ID); err != nil {
		t.Fatalf("DeletePlaylist on pre-upgrade local playlist after sign-in: %v", err)
	}
}

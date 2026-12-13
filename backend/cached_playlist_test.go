package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/trackcache"
)

func newCacheTestStore(t *testing.T) (*trackcache.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := trackcache.Open(dir, 1<<20)
	if err != nil {
		t.Fatalf("trackcache.Open: %v", err)
	}

	return store, dir
}

func commitCachedTrack(t *testing.T, store *trackcache.Store, dir, key string, meta trackcache.Meta) {
	t.Helper()
	tmp := filepath.Join(dir, key+".tmp")
	if err := os.WriteFile(tmp, []byte("audio-"+key), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := store.CommitFileExtMeta(key, ".webm", tmp, &meta)
	if err != nil || !ok {
		t.Fatalf("commit %s = (%v, %v)", key, ok, err)
	}
}

func TestCachedPlaylistGroupsByLibraryNewestFirst(t *testing.T) {
	svc, _ := newYTMTestService(t)
	store, dir := newCacheTestStore(t)
	svc.tracks = store

	commitCachedTrack(t, store, dir, "va", trackcache.Meta{
		Ref: "ytm:libA:va", LibraryID: "libA", Kind: "ytm", NativeID: "va",
		Title: "First", CoverID: "coverA",
	})
	commitCachedTrack(t, store, dir, "vb", trackcache.Meta{
		Ref: "ytm:libA:vb", LibraryID: "libA", Kind: "ytm", NativeID: "vb",
		Title: "Second", CoverID: "coverB",
	})
	commitCachedTrack(t, store, dir, "vc", trackcache.Meta{
		Ref: "ytm:libB:vc", LibraryID: "libB", Kind: "ytm", NativeID: "vc",
		Title: "Other library",
	})

	pl, ok := svc.cachedPlaylist("libA")
	if !ok {
		t.Fatal("cachedPlaylist(libA) reports nothing cached")
	}
	if pl.ID != cachedPlaylistID || pl.Name != cachedPlaylistName || pl.Virtual != true || pl.Owned {
		t.Fatalf("cachedPlaylist(libA) = %+v", pl)
	}
	if pl.TrackCount != 2 {
		t.Fatalf("TrackCount = %d, want 2", pl.TrackCount)
	}
	if len(pl.CoverIDs) != 2 || pl.CoverIDs[1] != "coverA" {
		t.Fatalf("CoverIDs = %v, want newest first", pl.CoverIDs)
	}

	page := svc.cachedPlaylistPage("libA")
	items := page.Shelves[0].Items
	if len(items) != 2 || items[0].Ref != "ytm:libA:vb" || items[1].Ref != "ytm:libA:va" {
		t.Fatalf("cached page items = %+v", items)
	}
	if items[0].Title != "Second" || items[0].Flags&library.FlagPlayable == 0 {
		t.Fatalf("cached row = %+v", items[0])
	}

	if _, ok := svc.cachedPlaylist("libC"); ok {
		t.Fatal("a library with nothing cached should not get a playlist")
	}
}

func TestCachedPlaylistAppearsInThePlaylistsTab(t *testing.T) {
	svc, _ := newYTMTestService(t)
	libID, err := svc.ensureYTMLibrary(&Credentials{ChannelID: "UClist", Name: "List"})
	if err != nil {
		t.Fatal(err)
	}
	store, dir := newCacheTestStore(t)
	svc.tracks = store
	commitCachedTrack(t, store, dir, "va", trackcache.Meta{
		Ref: "ytm:" + libID + ":va", LibraryID: libID, Kind: "ytm", NativeID: "va", Title: "Song",
	})

	page, err := svc.LibraryFeed(libID, "playlists", "", 10)
	if err != nil {
		t.Fatalf("LibraryFeed(playlists): %v", err)
	}
	if len(page.Shelves) != 1 || page.Shelves[0].Kind != "playlists" {
		t.Fatalf("playlists page = %+v", page)
	}
	lists := page.Shelves[0].Playlists
	if len(lists) != 1 || lists[0].ID != cachedPlaylistID || !lists[0].Virtual {
		t.Fatalf("playlists shelf = %+v", lists)
	}

	// The cached list opens from the same feed path.
	tracks, err := svc.LibraryFeed(libID, "playlist:"+cachedPlaylistID, "", 100)
	if err != nil {
		t.Fatalf("LibraryFeed(cached): %v", err)
	}
	if len(tracks.Shelves) != 1 || len(tracks.Shelves[0].Items) != 1 {
		t.Fatalf("cached playlist page = %+v", tracks)
	}
}

func TestCachedPlaylistIsInjectedAndReadOnly(t *testing.T) {
	svc, _ := newYTMTestService(t)
	store, dir := newCacheTestStore(t)
	svc.tracks = store
	commitCachedTrack(t, store, dir, "va", trackcache.Meta{
		Ref: "ytm:libA:va", LibraryID: "libA", Kind: "ytm", NativeID: "va", Title: "Song",
	})

	page := svc.injectCachedPlaylist("libA", library.Page{Shelves: []library.Shelf{
		{ID: "playlists", Title: "Playlists", Layout: "grid", Kind: "playlists",
			Playlists: []library.Playlist{{ID: "pl1", Name: "Real"}}},
	}})
	shelf := page.Shelves[0]
	if len(shelf.Playlists) != 2 || shelf.Playlists[0].ID != cachedPlaylistID {
		t.Fatalf("injected shelf = %+v", shelf.Playlists)
	}
	if shelf.Total != 2 {
		t.Fatalf("shelf total = %d, want 2", shelf.Total)
	}

	if err := svc.AddToPlaylist("libA", cachedPlaylistID, []string{"ytm:libA:va"}); err == nil {
		t.Fatal("AddToPlaylist accepted the cached list")
	}
	if err := svc.RemoveFromPlaylist("libA", cachedPlaylistID, nil); err == nil {
		t.Fatal("RemoveFromPlaylist accepted the cached list")
	}
	if err := svc.RenamePlaylist("libA", cachedPlaylistID, "Nope"); err == nil {
		t.Fatal("RenamePlaylist accepted the cached list")
	}
	if err := svc.DeletePlaylist("libA", cachedPlaylistID); err == nil {
		t.Fatal("DeletePlaylist accepted the cached list")
	}
}

func TestQueueRowFallsBackToTheCachePair(t *testing.T) {
	svc, _ := newYTMTestService(t)
	store, dir := newCacheTestStore(t)
	svc.tracks = store
	commitCachedTrack(t, store, dir, "vid1", trackcache.Meta{
		Ref:        "ytm:libA:vid1",
		LibraryID:  "libA",
		Kind:       "ytm",
		NativeID:   "vid1",
		Title:      "Cached Song",
		Artist:     "Cached Artist",
		Album:      "Cached Album",
		DurationMs: 180000,
	})

	rows := svc.queueRows([]string{"ytm:libA:vid1"}, 0)
	if len(rows) != 1 || rows[0].Title != "Cached Song" || rows[0].Artist != "Cached Artist" {
		t.Fatalf("queue row = %+v, want the pair metadata", rows[0])
	}
}

func TestYTMQueueRefIsScopedToTheOwningLibrary(t *testing.T) {
	svc, _ := newYTMTestService(t)
	first, err := svc.ensureYTMLibrary(&Credentials{ChannelID: "UCone", Name: "One"})
	if err != nil {
		t.Fatal(err)
	}

	ref, err := svc.ytmScopedRef("vid1")
	if err != nil {
		t.Fatal(err)
	}
	if want := library.ScopedRemoteRef(library.KindYTM, first, "vid1"); ref != want {
		t.Fatalf("single library ref = %q, want %q", ref, want)
	}

	second, err := svc.ensureYTMLibrary(&Credentials{ChannelID: "UCtwo", Name: "Two"})
	if err != nil {
		t.Fatal(err)
	}

	// Two candidates with no library open: there is no safe guess.
	ref, err = svc.ytmScopedRef("vid1")
	if err != nil {
		t.Fatal(err)
	}
	if want := ytmRef("vid1"); ref != want {
		t.Fatalf("ambiguous ref = %q, want the unscoped %q", ref, want)
	}

	// The open library wins over the ambiguous case.
	svc.SetActiveLibrary(second)
	ref, err = svc.ytmScopedRef("vid1")
	if err != nil {
		t.Fatal(err)
	}
	if want := library.ScopedRemoteRef(library.KindYTM, second, "vid1"); ref != want {
		t.Fatalf("active library ref = %q, want %q", ref, want)
	}

	// A local library being open is not a YTM scope, so the ambiguous case
	// still applies.
	if _, err := svc.libStore.AddLibrary(library.Library{ID: "local:only", Kind: library.KindLocal, Name: "Local"}); err != nil {
		t.Fatalf("AddLibrary: %v", err)
	}
	svc.SetActiveLibrary("local:only")
	ref, err = svc.ytmScopedRef("vid1")
	if err != nil {
		t.Fatal(err)
	}
	if ref != ytmRef("vid1") {
		t.Fatalf("non-YTM active library ref = %q, want unscoped with two YTM libraries", ref)
	}

	_ = first
}

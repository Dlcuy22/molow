package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dlcuy22/molow/internal/downloadtrack"
	"github.com/dlcuy22/molow/internal/library"
	"github.com/dlcuy22/molow/internal/library/local"
	"github.com/dlcuy22/molow/internal/trackcache"
	ytm "github.com/dlcuy22/ytm-go"
)

func testDownloadStore(t *testing.T) (*downloadtrack.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	idx := filepath.Join(t.TempDir(), "downloads.json")
	dl, err := downloadtrack.Open(dir, idx)
	if err != nil {
		t.Fatal(err)
	}
	return dl, dir, idx
}

func testDownloadCover(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.Set(x, y, color.RGBA{R: 200, G: 60, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOfflineDownloadAndReplay(t *testing.T) {
	webmData := fixtureBytes(t)
	flacPath := filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.flac")
	flacData, err := os.ReadFile(flacPath)
	if err != nil {
		t.Fatal(err)
	}
	coverData := testDownloadCover(t)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ytm-audio":
			w.Header().Set("Content-Type", "audio/webm")
			_, _ = w.Write(webmData)
		case r.URL.Path == "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(coverData)
		case strings.Contains(r.URL.Path, "/stream"):
			w.Header().Set("Content-Type", "audio/flac")
			_, _ = w.Write(flacData)
		case strings.Contains(r.URL.Path, "/getCoverArt"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(coverData)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","song":{"id":"song","title":"Navi Song","artist":"Navi Artist","album":"Navi Album","track":2,"year":2026,"suffix":"flac","coverArt":"cov-1"}}}`))
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	s, _, _ := newNavidromeTestService(t)
	dl, dlDir, _ := testDownloadStore(t)
	s.downloads = dl
	s.ytmProv = &ytmProvider{
		index:     newYTMIndex(),
		art:       s.art,
		tracks:    s.tracks,
		downloads: dl,
		http:      srv.Client(),
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return ytmStreams(srvURL+"/ytm-audio", time.Now().Add(time.Hour)), nil
		},
		loadSong: func(context.Context, string) (*ytm.Song, error) {
			return &ytm.Song{
				ID:        "offline1",
				Name:      "YTM Song",
				Artists:   []ytm.Artist{{Name: "YTM Artist"}},
				Album:     &ytm.Playlist{Name: "YTM Album"},
				Thumbnail: ytm.NewThumbnailProviderFromURL(srvURL + "/cover.png"),
			}, nil
		},
	}
	s.ytmProv.index.put(ytmTrack{
		ID:           "offline1",
		Title:        "YTM Song",
		Artist:       "YTM Artist",
		Album:        "YTM Album",
		ThumbnailURL: srvURL + "/cover.png",
	})
	s.ensureSourceRouter()
	lib, err := s.AddNavidromeLibrary("Test", "", srv.URL, "user", "test")
	if err != nil {
		t.Fatal(err)
	}

	refs := []string{"ytm:offline1", "navidrome:" + lib.ID + ":song"}
	if got := s.DownloadedTrackRefs(refs); len(got) != 0 {
		t.Fatalf("before download: %v", got)
	}
	_ = s.tracks.SetMaxBytes(0)

	// Single track goes straight to root; playlist track goes inside <Folder>.
	if err := s.DownloadTracks([]string{refs[0]}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DownloadTracks([]string{refs[1]}, "Roadtrip Mix"); err != nil {
		t.Fatal(err)
	}
	srv.Close()

	// Both must live inside downloads (Music/MoLow layout) and zero automatic cache.
	if s.tracks.Stats().Count != 0 {
		t.Fatalf("manual download touched trackcache: %+v", s.tracks.Stats())
	}
	usage := s.TrackCacheUsage()
	if usage["automatic"] != 0 || usage["downloaded"] <= 0 {
		t.Fatalf("TrackCacheUsage = %+v", usage)
	}

	ytmPath, ok := dl.Path(downloadKeyFor(refs[0]))
	if !ok || filepath.Dir(ytmPath) != dlDir || filepath.Ext(ytmPath) != ".opus" {
		t.Fatalf("ytm downloaded path = (%q, %v), want .opus in %s", ytmPath, ok, dlDir)
	}
	ytmTags := downloadtrack.ReadFileTags(ytmPath)
	if ytmTags.Title != "YTM Song" || ytmTags.Artist != "YTM Artist" || ytmTags.Album != "YTM Album" || !bytes.Equal(ytmTags.Cover, coverData) {
		t.Fatalf("ytm embedded tags = %+v", ytmTags)
	}

	ndPath, ok := dl.Path(downloadKeyFor(refs[1]))
	if !ok || filepath.Dir(ndPath) != filepath.Join(dlDir, "Roadtrip Mix") || filepath.Ext(ndPath) != ".flac" {
		t.Fatalf("navidrome downloaded path = (%q, %v)", ndPath, ok)
	}
	ndTags := downloadtrack.ReadFileTags(ndPath)
	if ndTags.Title != "Navi Song" || ndTags.Artist != "Navi Artist" || ndTags.Album != "Navi Album" || !bytes.Equal(ndTags.Cover, coverData) {
		t.Fatalf("navidrome embedded tags = %+v", ndTags)
	}

	// Clearing automatic cache keeps all downloaded tracks intact.
	if _, err := s.ClearTrackCache(); err != nil {
		t.Fatal(err)
	}
	if got := s.DownloadedTrackRefs(append(refs, "ytm:missing", "/song.mp3")); len(got) != 2 || got[0] != refs[0] || got[1] != refs[1] {
		t.Fatalf("downloaded refs: %v", got)
	}

	// Both replay offline from downloadtrack; open handle blocks deletion.
	for _, ref := range refs {
		src, err := s.sources.Open(s.ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		dec, err := src.Opener(s.ctx.Done())
		if err != nil {
			t.Fatal(err)
		}
		remErr := s.RemoveDownloadedTracks([]string{ref})
		_ = dec.Close()
		if remErr == nil || remErr.Error() != "Cannot remove while track is playing" {
			t.Fatalf("playing track removal = %v", remErr)
		}
		if err := s.RemoveDownloadedTracks([]string{ref}); err != nil {
			t.Fatal(err)
		}
	}
	if dl.Stats().Count != 0 {
		t.Fatalf("downloads left after removal: %+v", dl.Stats())
	}
	if _, err := os.Stat(filepath.Join(dlDir, "Roadtrip Mix")); !os.IsNotExist(err) {
		t.Fatalf("empty folder left after remove: %v", err)
	}
}

func TestOfflineBatchProgressAndDownloadtrackLogs(t *testing.T) {
	dl, dlDir, _ := testDownloadStore(t)
	tmpSaved := filepath.Join(t.TempDir(), "saved.tmp")
	if err := os.WriteFile(tmpSaved, []byte("audio-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := dl.Commit("ytm:saved", "ytm:lib:saved", "lib", "", ".opus", tmpSaved, downloadtrack.TrackMeta{Title: "Saved"}); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var activities []ActivityEvent
	var downloads []DownloadEvent
	s := &PlayerService{
		downloads: dl,
		log:       log,
		emitHook: func(name string, data any) {
			switch name {
			case eventActivity:
				activities = append(activities, data.(ActivityEvent))
			case eventDownload:
				downloads = append(downloads, data.(DownloadEvent))
			}
		},
	}

	err := s.DownloadTracks([]string{"ytm:lib:missing", "/local", "ytm:lib:saved", "ytm:lib:saved"}, "")
	if err == nil || len(activities) != 3 || activities[0].State != "running" || activities[1].Done != 1 {
		t.Fatal(err, activities)
	}
	lastAct := activities[2]
	if lastAct.LibraryID != "lib" || lastAct.Total != 2 || lastAct.Done != 2 || lastAct.State != "error" || !strings.Contains(lastAct.Detail, "source unavailable") {
		t.Fatal(lastAct)
	}

	if len(downloads) < 3 || downloads[0].Action != "download" || downloads[0].Total != 2 {
		t.Fatalf("download events = %+v", downloads)
	}
	lastDl := downloads[len(downloads)-1]
	if lastDl.State != "error" || lastDl.Done != 2 || lastDl.Total != 2 {
		t.Fatalf("final download event = %+v", lastDl)
	}

	// Logs must use downloadtrack prefix and never trackcache.
	logged := logBuf.String()
	if !strings.Contains(logged, "downloadtrack:") || strings.Contains(logged, "trackcache:") {
		t.Fatalf("logs = %s", logged)
	}

	raw, _ := json.Marshal(lastDl)
	if !strings.Contains(string(raw), `"trackTitle"`) && !strings.Contains(string(raw), `"totalBytes"`) {
		t.Fatalf("unexpected DownloadEvent json = %s", raw)
	}
	_ = dlDir
	if _, err := s.ClearTrackCache(); err != nil || !dl.Has("ytm:saved") {
		t.Fatal("clear cache touched downloadtrack", err)
	}
	if _, _, _, ok := library.ParseRemoteRef("ytm:lib:saved"); !ok {
		t.Fatal("unexpected ref parse failure")
	}
}

func TestOfflineReusesTrackcacheBeforeNetwork(t *testing.T) {
	webmData := fixtureBytes(t)
	m4aData, err := os.ReadFile(filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.m4a"))
	if err != nil {
		t.Fatal(err)
	}
	flacData, err := os.ReadFile(filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.flac"))
	if err != nil {
		t.Fatal(err)
	}
	coverData := testDownloadCover(t)

	var logBuf bytes.Buffer
	s, store, _ := newNavidromeTestService(t)
	s.log = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.navidromeManager().prov.log = s.log
	dl, dlDir, _ := testDownloadStore(t)
	s.downloads = dl

	coverID, err := s.art.Put(coverData)
	if err != nil {
		t.Fatal(err)
	}
	wantCover, _, ok := s.art.Bytes(coverID)
	if !ok || len(wantCover) == 0 {
		t.Fatal("missing artwork bytes")
	}

	// Register disconnected Navidrome library and offline-failing YTM resolve.
	ndLib, err := store.AddLibrary(library.Library{ID: "nd1", Name: "ND", Kind: library.KindNavidrome})
	if err != nil {
		t.Fatal(err)
	}
	ytmLib, err := s.ensureYTMLibrary(&Credentials{ChannelID: "UCcache", Name: "YTM"})
	if err != nil {
		t.Fatal(err)
	}

	ytmOpusRef := library.ScopedRemoteRef(library.KindYTM, ytmLib, "opus1")
	ytmAACRef := library.ScopedRemoteRef(library.KindYTM, ytmLib, "aac1")
	ndRef := library.ScopedRemoteRef(library.KindNavidrome, ndLib.ID, "ndsong1")

	s.ytmProv = &ytmProvider{
		index:     newYTMIndex(),
		art:       s.art,
		tracks:    s.tracks,
		downloads: dl,
		log:       s.log,
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return nil, errors.New("network must not be hit when cached")
		},
		loadSong: func(context.Context, string) (*ytm.Song, error) {
			return nil, errors.New("loadSong must not hit network when trackcache meta exists")
		},
	}
	s.ensureSourceRouter()

	if err := s.tracks.Put("opus1", webmData); err != nil {
		t.Fatal(err)
	}
	if err := s.tracks.PutMeta("opus1", trackcache.Meta{
		Ref: ytmOpusRef, LibraryID: ytmLib, Kind: "ytm", NativeID: "opus1",
		Title: "Cached WebM Song", Artist: "Artist W", Album: "Album W", CoverID: coverID,
	}); err != nil {
		t.Fatal(err)
	}

	// AAC bytes stored under default .webm filename in trackcache must sniff as .m4a.
	if err := s.tracks.Put("aac1", m4aData); err != nil {
		t.Fatal(err)
	}
	if err := s.tracks.PutMeta("aac1", trackcache.Meta{
		Ref: ytmAACRef, LibraryID: ytmLib, Kind: "ytm", NativeID: "aac1",
		Title: "Cached AAC Song", Artist: "Artist A", Album: "Album A", CoverID: coverID,
	}); err != nil {
		t.Fatal(err)
	}

	ndTmp := filepath.Join(t.TempDir(), "nd.tmp")
	if err := os.WriteFile(ndTmp, flacData, 0o644); err != nil {
		t.Fatal(err)
	}
	ndMeta := trackcache.Meta{
		Ref: ndRef, LibraryID: ndLib.ID, Kind: "navidrome", NativeID: "ndsong1",
		Title: "Cached FLAC Song", Artist: "Artist F", Album: "Album F", CoverID: coverID,
	}
	if ok, err := s.tracks.CommitFileExtMeta(navidromeStableHash(ndRef), ".flac", ndTmp, &ndMeta); err != nil || !ok {
		t.Fatalf("commit cached flac = (%v, %v)", ok, err)
	}

	if err := s.DownloadTracks([]string{ytmOpusRef, ytmAACRef, ndRef}, "Cached Mix"); err != nil {
		t.Fatalf("DownloadTracks from cache failed: %v", err)
	}

	opusPath, ok := dl.Path(downloadKeyFor(ytmOpusRef))
	if !ok || filepath.Ext(opusPath) != ".opus" || filepath.Dir(opusPath) != filepath.Join(dlDir, "Cached Mix") {
		t.Fatalf("opus path = (%q, %v)", opusPath, ok)
	}
	if tags := downloadtrack.ReadFileTags(opusPath); tags.Title != "Cached WebM Song" || !bytes.Equal(tags.Cover, wantCover) {
		t.Fatalf("remuxed opus tags = %+v", tags)
	}

	aacPath, ok := dl.Path(downloadKeyFor(ytmAACRef))
	if !ok || filepath.Ext(aacPath) != ".m4a" {
		t.Fatalf("aac path = (%q, %v)", aacPath, ok)
	}
	if tags := downloadtrack.ReadFileTags(aacPath); tags.Title != "Cached AAC Song" || !bytes.Equal(tags.Cover, wantCover) {
		t.Fatalf("tagged m4a tags = %+v", tags)
	}

	flacOut, ok := dl.Path(downloadKeyFor(ndRef))
	if !ok || filepath.Ext(flacOut) != ".flac" {
		t.Fatalf("nd flac path = (%q, %v)", flacOut, ok)
	}
	if tags := downloadtrack.ReadFileTags(flacOut); tags.Title != "Cached FLAC Song" || !bytes.Equal(tags.Cover, wantCover) {
		t.Fatalf("tagged flac tags = %+v", tags)
	}

	logged := logBuf.String()
	if strings.Count(logged, "downloadtrack: copied from cache") != 3 || strings.Contains(logged, "trackcache:") {
		t.Fatalf("unexpected logs: %s", logged)
	}
}

func TestOfflineCopiesExistingDownloadsIntoPlaylistFolder(t *testing.T) {
	webmData := fixtureBytes(t)
	flacData, err := os.ReadFile(filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.flac"))
	if err != nil {
		t.Fatal(err)
	}
	coverData := testDownloadCover(t)

	var logBuf bytes.Buffer
	s, store, _ := newNavidromeTestService(t)
	s.log = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	dl, dlDir, _ := testDownloadStore(t)
	s.downloads = dl

	ytmLib, err := s.ensureYTMLibrary(&Credentials{ChannelID: "UCcopy", Name: "YTM"})
	if err != nil {
		t.Fatal(err)
	}
	ndLib, err := store.AddLibrary(library.Library{ID: "ndcopy", Name: "ND", Kind: library.KindNavidrome})
	if err != nil {
		t.Fatal(err)
	}

	s.ytmProv = &ytmProvider{
		index:     newYTMIndex(),
		art:       s.art,
		tracks:    s.tracks,
		downloads: dl,
		log:       s.log,
		resolve: func(context.Context, string) (*ytm.Streams, error) {
			return nil, errors.New("network must not be hit when copying existing downloads")
		},
	}
	s.ensureSourceRouter()

	ytmRef := library.ScopedRemoteRef(library.KindYTM, ytmLib, "song1")
	ndRef := library.ScopedRemoteRef(library.KindNavidrome, ndLib.ID, "song2")

	// Seed existing single download in root and an album/other-playlist download.
	ytmTmp := filepath.Join(t.TempDir(), "ytm.webm")
	if err := os.WriteFile(ytmTmp, webmData, 0o644); err != nil {
		t.Fatal(err)
	}
	ytmMeta := downloadtrack.TrackMeta{
		Title: "Root Song", Artist: "Artist One", Album: "Album One",
		Cover: coverData, CoverMIME: "image/png",
	}
	taggedYTM, extYTM, err := downloadtrack.PrepareTaggedFile(ytmTmp, ".webm", dlDir, ytmMeta)
	if err != nil {
		t.Fatal(err)
	}
	rootEntry, err := dl.Commit(downloadKeyFor(ytmRef), ytmRef, ytmLib, "", extYTM, taggedYTM, ytmMeta)
	if err != nil {
		t.Fatal(err)
	}

	ndTmp := filepath.Join(t.TempDir(), "nd.flac")
	if err := os.WriteFile(ndTmp, flacData, 0o644); err != nil {
		t.Fatal(err)
	}
	ndMeta := downloadtrack.TrackMeta{
		Title: "Other Playlist Song", Artist: "Artist Two", Album: "Album Two",
		Cover: coverData, CoverMIME: "image/png",
	}
	taggedND, extND, err := downloadtrack.PrepareTaggedFile(ndTmp, ".flac", dlDir, ndMeta)
	if err != nil {
		t.Fatal(err)
	}
	otherEntry, err := dl.Commit(downloadKeyFor(ndRef), ndRef, ndLib.ID, "Other Mix", extND, taggedND, ndMeta)
	if err != nil {
		t.Fatal(err)
	}

	// Copying into a new playlist folder must work even while the single is playing.
	src, err := s.sources.Open(s.ctx, ytmRef)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := src.Opener(s.ctx.Done())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()

	if err := s.DownloadTracks([]string{ytmRef, ndRef}, "Playlist Mix"); err != nil {
		t.Fatalf("DownloadTracks copy failed: %v", err)
	}

	gotPl := s.DownloadedTrackRefsInFolder([]string{ytmRef, ndRef}, "Playlist Mix")
	if len(gotPl) != 2 {
		t.Fatalf("DownloadedTrackRefsInFolder(Playlist Mix) = %v, want 2", gotPl)
	}
	if gotOther := s.DownloadedTrackRefsInFolder([]string{ytmRef, ndRef}, "Other Mix"); len(gotOther) != 1 || gotOther[0] != ndRef {
		t.Fatalf("DownloadedTrackRefsInFolder(Other Mix) = %v", gotOther)
	}

	plYTMPath, ok := dl.PathInFolder(downloadKeyFor(ytmRef), "Playlist Mix")
	if !ok || filepath.Dir(plYTMPath) != filepath.Join(dlDir, "Playlist Mix") {
		t.Fatalf("copied ytm path = (%q, %v)", plYTMPath, ok)
	}
	if _, err := os.Stat(rootEntry.Path); err != nil {
		t.Fatalf("single copy removed unexpectedly: %v", err)
	}
	if tags := downloadtrack.ReadFileTags(plYTMPath); tags.Title != "Root Song" || len(tags.Cover) == 0 {
		t.Fatalf("copied ytm tags = %+v", tags)
	}

	plNDPath, ok := dl.PathInFolder(downloadKeyFor(ndRef), "Playlist Mix")
	if !ok || filepath.Dir(plNDPath) != filepath.Join(dlDir, "Playlist Mix") {
		t.Fatalf("copied nd path = (%q, %v)", plNDPath, ok)
	}
	if _, err := os.Stat(otherEntry.Path); err != nil {
		t.Fatalf("other playlist copy removed unexpectedly: %v", err)
	}

	// Downloaded auto-playlist deduplicates by track key across folders.
	if dedup := s.downloadedEntries(ytmLib); len(dedup) != 1 {
		t.Fatalf("downloadedEntries deduplication = %d rows, want 1", len(dedup))
	}

	// Folder-scoped removal removes only Playlist Mix copies while preserving single and Other Mix.
	if err := s.RemoveDownloadedTracksFromFolder([]string{ytmRef, ndRef}, "Playlist Mix"); err != nil {
		t.Fatalf("RemoveDownloadedTracksFromFolder failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "Playlist Mix")); !os.IsNotExist(err) {
		t.Fatalf("Playlist Mix dir still exists: %v", err)
	}
	if !dl.HasInFolder(downloadKeyFor(ytmRef), "") || !dl.HasInFolder(downloadKeyFor(ndRef), "Other Mix") {
		t.Fatal("folder removal deleted original copies outside Playlist Mix")
	}

	logged := logBuf.String()
	if strings.Count(logged, "downloadtrack: copied from existing") != 2 || strings.Contains(logged, "trackcache:") {
		t.Fatalf("unexpected logs: %s", logged)
	}
}

func TestOfflineMintsSessionLibraryForUnscopedTracksAcrossAllLibraries(t *testing.T) {
	webmData := fixtureBytes(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/webm")
		_, _ = w.Write(webmData)
	}))
	defer srv.Close()

	s, store, _ := newNavidromeTestService(t)
	dl, _, _ := testDownloadStore(t)
	s.downloads = dl

	localLib, err := store.AddLibrary(library.Library{ID: "local_1", Name: "Local", Kind: library.KindLocal})
	if err != nil {
		t.Fatal(err)
	}
	ndLib, err := store.AddLibrary(library.Library{ID: "nd_1", Name: "ND", Kind: library.KindNavidrome})
	if err != nil {
		t.Fatal(err)
	}
	ytmLib, err := s.ensureYTMLibrary(&Credentials{ChannelID: "UCsession", Name: "YTM"})
	if err != nil {
		t.Fatal(err)
	}

	s.ytmProv = &ytmProvider{
		index:     newYTMIndex(),
		art:       s.art,
		tracks:    s.tracks,
		downloads: dl,
		http:      srv.Client(),
		resolve: func(_ context.Context, id string) (*ytm.Streams, error) {
			if id == "m1" {
				// Simulate user switching libraries mid-album download.
				s.SetActiveLibrary(ndLib.ID)
			}
			return ytmStreams(srv.URL+"/"+id, time.Now().Add(time.Hour)), nil
		},
	}
	for _, id := range []string{"m1", "m2", "m3", "m4"} {
		s.ytmProv.index.put(ytmTrack{ID: id, Title: "Track " + id, Artist: "Artist"})
	}
	s.ensureSourceRouter()

	// Unscoped album started while Local is open must mint local_1 to every track
	// even after switching active library mid-session.
	s.SetActiveLibrary(localLib.ID)
	if err := s.DownloadTracks([]string{"ytm:m1", "ytm:m2"}, "Local Album"); err != nil {
		t.Fatalf("DownloadTracks local album failed: %v", err)
	}
	for _, key := range []string{"ytm:m1", "ytm:m2"} {
		ent, ok := dl.Entry(key)
		if !ok || ent.LibraryID != localLib.ID {
			t.Fatalf("%s entry = (%+v, %v), want LibraryID=%s", key, ent, ok, localLib.ID)
		}
	}
	if len(s.downloadedEntries(localLib.ID)) != 2 || len(s.downloadedEntries(ndLib.ID)) != 0 || len(s.downloadedEntries(ytmLib)) != 0 {
		t.Fatalf("unexpected library isolation after switch: local=%d nd=%d ytm=%d",
			len(s.downloadedEntries(localLib.ID)), len(s.downloadedEntries(ndLib.ID)), len(s.downloadedEntries(ytmLib)))
	}

	page := s.downloadedPlaylistPage(localLib.ID)
	if len(page.Shelves) != 1 || len(page.Shelves[0].Items) != 2 || page.Shelves[0].Items[0].Kind != library.KindYTM {
		t.Fatalf("unexpected local downloaded page = %+v", page)
	}

	// Downloading unscoped track while Navidrome or YTM is open stays scoped to each.
	s.SetActiveLibrary(ndLib.ID)
	if err := s.DownloadTracks([]string{"ytm:m3"}, ""); err != nil {
		t.Fatalf("DownloadTracks navidrome unscoped failed: %v", err)
	}
	s.SetActiveLibrary(ytmLib)
	if err := s.DownloadTracks([]string{"ytm:m4"}, ""); err != nil {
		t.Fatalf("DownloadTracks ytm unscoped failed: %v", err)
	}
	if got, ok := dl.Entry("ytm:m3"); !ok || got.LibraryID != ndLib.ID {
		t.Fatalf("m3 = (%+v, %v), want LibraryID=%s", got, ok, ndLib.ID)
	}
	if got, ok := dl.Entry("ytm:m4"); !ok || got.LibraryID != ytmLib {
		t.Fatalf("m4 = (%+v, %v), want LibraryID=%s", got, ok, ytmLib)
	}

	// Copying existing unscoped track into a playlist in another open library uses
	// the new session's libraryId rather than leaking from the source copy.
	s.SetActiveLibrary(ndLib.ID)
	if err := s.DownloadTracks([]string{"ytm:m1"}, "ND Mix"); err != nil {
		t.Fatalf("copy unscoped into nd mix failed: %v", err)
	}
	if ent, ok := dl.EntryInFolder("ytm:m1", "ND Mix"); !ok || ent.LibraryID != ndLib.ID {
		t.Fatalf("ND Mix entry = (%+v, %v), want LibraryID=%s", ent, ok, ndLib.ID)
	}
	if ent, ok := dl.EntryInFolder("ytm:m1", "Local Album"); !ok || ent.LibraryID != localLib.ID {
		t.Fatalf("Local Album entry = (%+v, %v), want LibraryID=%s", ent, ok, localLib.ID)
	}
	if len(s.downloadedEntries(ndLib.ID)) != 2 || len(s.downloadedEntries(localLib.ID)) != 2 {
		t.Fatalf("unexpected downloaded counts after cross-library copy: local=%d nd=%d",
			len(s.downloadedEntries(localLib.ID)), len(s.downloadedEntries(ndLib.ID)))
	}
}

func TestOfflineMemoizesQueueMetaOpensAsCachedAndSyncsPlaylistRename(t *testing.T) {
	webmData := fixtureBytes(t)
	coverData := testDownloadCover(t)

	s, store, _ := newNavidromeTestService(t)
	dl, dlDir, _ := testDownloadStore(t)
	s.downloads = dl

	localLib, err := store.AddLibrary(library.Library{ID: "local_rn", Name: "Local", Kind: library.KindLocal})
	if err != nil {
		t.Fatal(err)
	}
	pl, err := store.CreatePlaylist(localLib.ID, "Original Mix")
	if err != nil {
		t.Fatal(err)
	}
	s.ytmProv = &ytmProvider{
		index:     newYTMIndex(),
		art:       s.art,
		tracks:    s.tracks,
		downloads: dl,
		log:       s.log,
	}
	s.libs[localLib.ID] = local.New(store, localLib, s.art, nil)
	s.ensureSourceRouter()

	tmp := filepath.Join(t.TempDir(), "q.webm")
	if err := os.WriteFile(tmp, webmData, 0o644); err != nil {
		t.Fatal(err)
	}
	meta := downloadtrack.TrackMeta{
		Title: "Queue Song", Artist: "Artist Q", Album: "Album Q",
		Cover: coverData, CoverMIME: "image/png",
	}
	tagged, ext, err := downloadtrack.PrepareTaggedFile(tmp, ".webm", dlDir, meta)
	if err != nil {
		t.Fatal(err)
	}
	ref := "ytm:queue_cached_1"
	ent, err := dl.Commit(downloadKeyFor(ref), ref, localLib.ID, "Original Mix", ext, tagged, meta)
	if err != nil {
		t.Fatal(err)
	}

	// Opening downloaded YTM track marks openCached true and embeds cover without HTTP.
	if _, err := s.ytmProv.Open(s.ctx, ref); err != nil {
		t.Fatal(err)
	}
	if cached, ok := s.ytmProv.lastOpenCached(ref); !ok || !cached {
		t.Fatalf("lastOpenCached(ref) = (%v, %v), want (true, true)", cached, ok)
	}

	// Second downloadedMeta call reuses memoized entry even if file on disk is gone.
	firstMeta, ok := s.downloadedMeta(ref)
	if !ok || firstMeta.Title != "Queue Song" || firstMeta.CoverID == "" {
		t.Fatalf("first downloadedMeta = (%+v, %v)", firstMeta, ok)
	}
	if err := os.WriteFile(ent.Path, []byte("corrupt-or-changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	secondMeta, ok := s.downloadedMeta(ref)
	if !ok || secondMeta.Title != "Queue Song" || secondMeta.CoverID != firstMeta.CoverID {
		t.Fatalf("expected memoized downloadedMeta, got (%+v, %v)", secondMeta, ok)
	}

	// Renaming playlist moves its download subfolder and preserves folder membership.
	if err := s.RenamePlaylist(localLib.ID, pl.ID, "Renamed Mix"); err != nil {
		t.Fatalf("RenamePlaylist failed: %v", err)
	}
	if got := s.DownloadedTrackRefsInFolder([]string{ref}, "Renamed Mix"); len(got) != 1 || got[0] != ref {
		t.Fatalf("DownloadedTrackRefsInFolder after rename = %v", got)
	}
	if _, err := os.Stat(filepath.Join(dlDir, "Original Mix")); !os.IsNotExist(err) {
		t.Fatalf("old folder left after RenamePlaylist: %v", err)
	}
}

func TestOfflineDownloadedDurationFallbackWithoutSQLite(t *testing.T) {
	s, store, _ := newNavidromeTestService(t)
	dl, dlDir, _ := testDownloadStore(t)
	s.downloads = dl

	lib, err := store.AddLibrary(library.Library{ID: "nd_dur", Name: "Navidrome", Kind: library.KindNavidrome})
	if err != nil {
		t.Fatal(err)
	}
	coverData := testDownloadCover(t)

	fixtures := []struct {
		name string
		src  string
		ext  string
		ref  string
	}{
		{name: "flac", src: filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.flac"), ext: ".flac", ref: library.ScopedRemoteRef(library.KindNavidrome, lib.ID, "dur_flac")},
		{name: "mp3", src: filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.mp3"), ext: ".mp3", ref: library.ScopedRemoteRef(library.KindNavidrome, lib.ID, "dur_mp3")},
		{name: "m4a", src: filepath.Join("..", "molo", "decode", "testdata", "sine_stereo_48k.m4a"), ext: ".m4a", ref: library.ScopedRemoteRef(library.KindNavidrome, lib.ID, "dur_m4a")},
		{name: "opus", src: filepath.Join("..", "molo", "decode", "testdata", "stereo_2s.opus"), ext: ".opus", ref: "ytm:dur_opus"},
	}

	for _, tc := range fixtures {
		raw, rerr := os.ReadFile(tc.src)
		if rerr != nil {
			t.Fatalf("%s read fixture: %v", tc.name, rerr)
		}
		tmp := filepath.Join(t.TempDir(), "src"+tc.ext)
		if werr := os.WriteFile(tmp, raw, 0o644); werr != nil {
			t.Fatal(werr)
		}
		meta := downloadtrack.TrackMeta{
			Title:     "Duration " + tc.name,
			Artist:    "TUYU",
			Album:     "It's Raining After All",
			Cover:     coverData,
			CoverMIME: "image/png",
		}
		tagged, finalExt, perr := downloadtrack.PrepareTaggedFile(tmp, tc.ext, dlDir, meta)
		if perr != nil {
			t.Fatalf("%s PrepareTaggedFile: %v", tc.name, perr)
		}
		if _, cerr := dl.Commit(downloadKeyFor(tc.ref), tc.ref, lib.ID, "It's Raining After All", finalExt, tagged, meta); cerr != nil {
			t.Fatalf("%s Commit: %v", tc.name, cerr)
		}
	}

	entries := s.downloadedEntries(lib.ID)
	if len(entries) != len(fixtures) {
		t.Fatalf("downloadedEntries count = %d, want %d", len(entries), len(fixtures))
	}
	page := s.downloadedPlaylistPage(lib.ID)
	if len(page.Shelves) != 1 || len(page.Shelves[0].Items) != len(fixtures) {
		t.Fatalf("downloadedPlaylistPage shelves mismatch: %+v", page.Shelves)
	}
	for _, item := range page.Shelves[0].Items {
		if item.DurationMs <= 0 {
			t.Fatalf("shelf item %s (%s) missing DurationMs: got %d", item.Title, item.Ref, item.DurationMs)
		}
	}
	for _, ent := range entries {
		tr := s.downloadedTrack(lib.ID, ent)
		if tr.DurationMs <= 0 {
			t.Fatalf("track %s (%s) missing probed DurationMs when absent from SQLite: got %d", tr.Title, tr.Ref, tr.DurationMs)
		}
		qm, ok := s.downloadedMeta(tr.Ref)
		if !ok || qm.DurationMs <= 0 {
			t.Fatalf("downloadedMeta(%s) = (%+v, %v), want DurationMs > 0", tr.Ref, qm, ok)
		}
	}
}

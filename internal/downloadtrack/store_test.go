package downloadtrack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreCommitPathLayoutPinAndRemoval(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(t.TempDir(), "downloads.json")
	s, err := Open(dir, idx)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	tmpSingle := filepath.Join(t.TempDir(), "single.tmp")
	if err := os.WriteFile(tmpSingle, []byte("opus-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	single, err := s.Commit("ytm:s1", "ytm:lib:s1", "lib", "", ".opus", tmpSingle, TrackMeta{
		Title:  "Track: One?",
		Artist: "Artist/A",
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(single.Path) != dir || filepath.Base(single.Path) != "Artist A - Track One.opus" {
		t.Fatalf("single path = %q", single.Path)
	}

	clock = clock.Add(time.Minute)
	tmpPlaylist := filepath.Join(t.TempDir(), "pl.tmp")
	if err := os.WriteFile(tmpPlaylist, []byte("flac-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	plEntry, err := s.Commit("navidrome:lib:p1", "navidrome:lib:p1", "lib", "My: Mix*", ".flac", tmpPlaylist, TrackMeta{
		Title:  "Second",
		Artist: "Artist B",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantSubdir := filepath.Join(dir, "My Mix")
	if filepath.Dir(plEntry.Path) != wantSubdir {
		t.Fatalf("playlist dir = %q, want %q", filepath.Dir(plEntry.Path), wantSubdir)
	}

	// Reload verifies index persistence under UserConfigDir without sidecars in dir.
	reopened, err := Open(dir, idx)
	if err != nil {
		t.Fatal(err)
	}
	entries := reopened.Entries()
	if len(entries) != 2 || entries[0].Ref != "navidrome:lib:p1" || entries[1].Ref != "ytm:lib:s1" {
		t.Fatalf("reopened entries = %+v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, ".molow")); !os.IsNotExist(err) {
		t.Fatalf("unexpected sidecar dir in %s", dir)
	}

	// Active playback handle blocks removal.
	rc, sz, ok := reopened.Get("navidrome:lib:p1")
	if !ok || sz != 9 {
		t.Fatalf("Get = (%v, %d)", ok, sz)
	}
	if err := reopened.Remove("navidrome:lib:p1"); err != ErrInUse {
		t.Fatalf("Remove while open = %v, want ErrInUse", err)
	}
	_ = rc.Close()

	// Removing last track in subfolder cleans empty subfolder.
	if err := reopened.Remove("navidrome:lib:p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wantSubdir); !os.IsNotExist(err) {
		t.Fatalf("empty playlist subdir still exists: %v", err)
	}
	if err := os.Remove(single.Path); err != nil {
		t.Fatal(err)
	}
	if reopened.Has("ytm:s1") || reopened.Stats().Count != 0 {
		t.Fatalf("deleted file stayed indexed: %+v", reopened.Stats())
	}
}

func TestStoreCollisionSuffixes(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, filepath.Join(t.TempDir(), "downloads.json"))
	if err != nil {
		t.Fatal(err)
	}
	for i, ref := range []string{"ytm:lib:1", "ytm:lib:2"} {
		tmp := filepath.Join(t.TempDir(), "a.tmp")
		if err := os.WriteFile(tmp, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		ent, err := s.Commit(ref, ref, "lib", "", ".opus", tmp, TrackMeta{Title: "Same", Artist: "Artist"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && !strings.HasSuffix(ent.Path, "Artist - Same (2).opus") {
			t.Fatalf("collision path = %q", ent.Path)
		}
	}
}

func TestStoreMultiFolderCopiesAndScopedRemoval(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(t.TempDir(), "downloads.json")
	s, err := Open(dir, idx)
	if err != nil {
		t.Fatal(err)
	}

	writeTmp := func(payload string) string {
		p := filepath.Join(t.TempDir(), "audio.tmp")
		if err := os.WriteFile(p, []byte(payload), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	meta := TrackMeta{Title: "Shared Track", Artist: "Artist"}
	rootEnt, err := s.Commit("ytm:shared", "ytm:lib:shared", "lib", "", ".opus", writeTmp("single-bytes"), meta)
	if err != nil {
		t.Fatal(err)
	}
	plEnt, err := s.Commit("ytm:shared", "ytm:lib:shared", "lib", "Playlist A", ".opus", writeTmp("single-bytes"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if rootEnt.Path == plEnt.Path {
		t.Fatalf("expected distinct paths, got %q", rootEnt.Path)
	}
	if !s.HasInFolder("ytm:shared", "") || !s.HasInFolder("ytm:shared", "Playlist A") || s.HasInFolder("ytm:shared", "Playlist B") {
		t.Fatal("unexpected folder presence state")
	}

	// Pin root copy and ensure Playlist A copy can still be removed independently.
	rc, _, ok := s.Get("ytm:shared")
	if !ok {
		t.Fatal("expected Get hit")
	}
	if err := s.RemoveFromFolder("ytm:shared", "Playlist A"); err != nil {
		t.Fatalf("RemoveFromFolder blocked by root handle: %v", err)
	}
	if s.HasInFolder("ytm:shared", "Playlist A") || !s.HasInFolder("ytm:shared", "") {
		t.Fatal("expected Playlist A removed while keeping root copy")
	}
	if err := s.Remove("ytm:shared"); err != ErrInUse {
		t.Fatalf("Remove while open = %v, want ErrInUse", err)
	}
	_ = rc.Close()

	// Re-commit Playlist A and verify Remove(key) cleans all copies.
	if _, err := s.Commit("ytm:shared", "ytm:lib:shared", "lib", "Playlist A", ".opus", writeTmp("single-bytes"), meta); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("ytm:shared"); err != nil {
		t.Fatal(err)
	}
	if s.Has("ytm:shared") || s.Stats().Count != 0 {
		t.Fatalf("expected all copies removed: %+v", s.Stats())
	}
}

func TestStoreCommitPreservesPreviousOnSaveFailureAndRenameFolder(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(t.TempDir(), "downloads.json")
	s, err := Open(dir, idx)
	if err != nil {
		t.Fatal(err)
	}

	writeTmp := func(payload string) string {
		p := filepath.Join(t.TempDir(), "audio.tmp")
		if err := os.WriteFile(p, []byte(payload), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Sanitized non-empty folder names must not collapse into root.
	if sanitizeFolder("???") != "Folder" || sanitizeFolder("CON") != "Folder" || sanitizeFolder("") != "" {
		t.Fatalf("unexpected sanitizeFolder outputs")
	}

	prev, err := s.Commit("ytm:k1", "ytm:lib:k1", "lib", "Old Name", ".opus", writeTmp("old-audio"), TrackMeta{
		Title: "Old Title", Artist: "Artist",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Break index save to ensure replacement leaves the existing file and entry intact.
	_ = os.Remove(idx)
	if err := os.Mkdir(idx, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit("ytm:k1", "ytm:lib:k1", "lib", "Old Name", ".opus", writeTmp("new-audio"), TrackMeta{
		Title: "New Title", Artist: "Artist",
	}); err == nil {
		t.Fatal("expected Commit save error")
	}
	if _, err := os.Stat(prev.Path); err != nil {
		t.Fatalf("previous download deleted on failed replacement: %v", err)
	}
	if got, ok := s.Entry("ytm:k1"); !ok || got.Path != prev.Path {
		t.Fatalf("entry after failed replacement = (%+v, %v), want %q", got, ok, prev.Path)
	}

	// Restore writable index and test folder rename + empty old folder cleanup.
	_ = os.Remove(idx)
	if err := s.RenameFolder("lib", "Old Name", "Renamed Mix"); err != nil {
		t.Fatalf("RenameFolder failed: %v", err)
	}
	newPath, ok := s.PathInFolder("ytm:k1", "Renamed Mix")
	if !ok || filepath.Dir(newPath) != filepath.Join(dir, "Renamed Mix") {
		t.Fatalf("renamed path = (%q, %v)", newPath, ok)
	}
	if _, err := os.Stat(filepath.Join(dir, "Old Name")); !os.IsNotExist(err) {
		t.Fatalf("old folder left behind: %v", err)
	}
}

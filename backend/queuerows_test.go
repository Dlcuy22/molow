package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dlcuy22/molow/internal/trackcache"
)

// A media-kind stub entry must not block the trackcache meta fill for the
// active queue row: the stub has no title, and lookup hits it forever.
func TestQueueRowsFillsMetaPastMediaKindStub(t *testing.T) {
	dir := t.TempDir()
	store, err := trackcache.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	tmpAudio := filepath.Join(dir, "download.tmp")
	if err := os.WriteFile(tmpAudio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, err := store.CommitFileExtMeta("vid123", ".webm", tmpAudio, &trackcache.Meta{
		Ref:      "ytm:lib1:vid123",
		NativeID: "vid123",
		Title:    "Song One",
		Artist:   "Artist One",
		Album:    "Album One",
		CoverID:  "cover1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !committed {
		t.Fatal("seed commit did not store the pair")
	}

	svc := &PlayerService{ytm: newYTMIndex(), tracks: store}
	svc.ytm.setMediaKind("ytm:lib1:vid123", "song")

	rows := svc.queueRows([]string{"ytm:lib1:vid123"}, 0)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Title != "Song One" || rows[0].Artist != "Artist One" || rows[0].Album != "Album One" || rows[0].CoverID != "cover1" {
		t.Fatalf("row = %+v, want meta filled from trackcache pair past the stub", rows[0])
	}
}

// Same stub on an upcoming row: adding a whole home shelf queues many refs
// at once, and rows past the active one must fill their meta too.
func TestQueueRowsFillsUpcomingRowPastMediaKindStub(t *testing.T) {
	dir := t.TempDir()
	store, err := trackcache.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id, title string) {
		tmpAudio := filepath.Join(dir, id+".tmp")
		if err := os.WriteFile(tmpAudio, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		committed, err := store.CommitFileExtMeta(id, ".webm", tmpAudio, &trackcache.Meta{
			Ref:      "ytm:lib1:" + id,
			NativeID: id,
			Title:    title,
			Artist:   "Artist " + id,
			Album:    "Album " + id,
			CoverID:  "cover-" + id,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !committed {
			t.Fatalf("seed commit for %s did not store the pair", id)
		}
	}
	seed("vidA", "Song A")
	seed("vidB", "Song B")

	svc := &PlayerService{ytm: newYTMIndex(), tracks: store}
	svc.ytm.setMediaKind("ytm:lib1:vidB", "song")

	rows := svc.queueRows([]string{"ytm:lib1:vidA", "ytm:lib1:vidB"}, 0)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[1].Title != "Song B" || rows[1].Artist != "Artist vidB" || rows[1].Album != "Album vidB" || rows[1].CoverID != "cover-vidB" {
		t.Fatalf("upcoming row = %+v, want meta filled from trackcache pair past the stub", rows[1])
	}
}

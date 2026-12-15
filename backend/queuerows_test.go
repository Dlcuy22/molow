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

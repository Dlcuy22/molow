package downloadtrack

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/dlcuy22/molo/decode"
	mmeta "github.com/dlcuy22/molo/meta"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.Set(x, y, color.RGBA{R: 20, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("..", "..", "molo", "decode", "testdata", name)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

func verifyReadableAndPlayable(t *testing.T, path string, want TrackMeta, wantSamples bool) {
	t.Helper()
	tags := ReadFileTags(path)
	if tags.Title != want.Title || tags.Artist != want.Artist || tags.Album != want.Album ||
		tags.AlbumArtist != want.AlbumArtist || tags.Genre != want.Genre || tags.Year != want.Year ||
		tags.TrackNo != want.TrackNo || tags.DiscNo != want.DiscNo {
		t.Fatalf("tags mismatch:\ngot  %+v\nwant %+v", tags, want)
	}
	if !bytes.Equal(tags.Cover, want.Cover) {
		t.Fatalf("cover mismatch: got %d bytes, want %d bytes", len(tags.Cover), len(want.Cover))
	}

	if hasMetaContent(want) {
		resolved, err := mmeta.NewEmbeddedTags().Resolve(context.Background(), path)
		if err != nil {
			t.Fatalf("molo/meta resolve %s: %v", path, err)
		}
		if resolved.Tags.Title != want.Title || len(resolved.Tags.Cover) != len(want.Cover) {
			t.Fatalf("resolved meta = %+v", resolved.Tags)
		}
	}

	dec, err := decode.Default.Open(path)
	if err != nil {
		t.Fatalf("decode.Default.Open(%s): %v", path, err)
	}
	defer dec.Close()

	if wantSamples {
		buf := make([]float32, 4096)
		total := 0
		for {
			n, derr := dec.ReadFrames(buf)
			total += n
			if derr == io.EOF {
				break
			}
			if derr != nil {
				t.Fatalf("ReadFrames(%s): %v", path, derr)
			}
		}
		if total <= 0 {
			t.Fatalf("decoded 0 frames from %s", path)
		}
	}
}

func TestPrepareTaggedFileFormatsRoundtrip(t *testing.T) {
	cover := testPNG(t)
	want := TrackMeta{
		Title:       "Test Song",
		Artist:      "Test Artist",
		Album:       "Test Album",
		AlbumArtist: "Album Artist",
		Genre:       "Electronic",
		Year:        2026,
		TrackNo:     3,
		DiscNo:      1,
		Cover:       cover,
		CoverMIME:   "image/png",
	}

	cases := []struct {
		fixture string
		inExt   string
		wantExt string
	}{
		{"webm_stereo_2s.webm", ".webm", ".opus"},
		{"webm_mono_1s.webm", ".webm", ".opus"},
		{"sine_stereo_48k.m4a", ".m4a", ".m4a"},
		{"sine_stereo_48k.flac", ".flac", ".flac"},
		{"sine_stereo_48k.mp3", ".mp3", ".mp3"},
		{"stereo_2s.opus", ".opus", ".opus"},
	}

	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			src := copyFixture(t, tc.fixture)
			tmpDir := t.TempDir()
			out, ext, err := PrepareTaggedFile(src, tc.inExt, tmpDir, want)
			if err != nil {
				t.Fatalf("PrepareTaggedFile(%s): %v", tc.fixture, err)
			}
			if ext != tc.wantExt {
				t.Fatalf("ext = %q, want %q", ext, tc.wantExt)
			}
			verifyReadableAndPlayable(t, out, want, true)
		})
	}

	t.Run("preserves already tagged file unchanged", func(t *testing.T) {
		src := copyFixture(t, "sine_stereo_48k.flac")
		tagged, ext, err := PrepareTaggedFile(src, ".flac", t.TempDir(), want)
		if err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(tagged)
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := PrepareTaggedFile(tagged, ext, t.TempDir(), TrackMeta{
			Title:  "Different",
			Artist: "Other",
		})
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("already-tagged file was unnecessarily rewritten")
		}
	})

	t.Run("remuxes webm to opus even with empty metadata", func(t *testing.T) {
		src := copyFixture(t, "webm_stereo_2s.webm")
		out, ext, err := PrepareTaggedFile(src, ".webm", t.TempDir(), TrackMeta{})
		if err != nil {
			t.Fatal(err)
		}
		if ext != ".opus" || filepath.Ext(out) != ".opus" {
			t.Fatalf("ext/out = (%q, %q), want .opus", ext, out)
		}
		verifyReadableAndPlayable(t, out, TrackMeta{}, true)
	})
}

package downloadtrack

import (
	"path/filepath"
	"testing"
)

func TestReadFileDurationMs(t *testing.T) {
	cases := []struct {
		file string
	}{
		{file: "sine_stereo_48k.flac"},
		{file: "sine_stereo_48k.mp3"},
		{file: "sine_stereo_48k.m4a"},
		{file: "stereo_2s.opus"},
	}

	for _, tc := range cases {
		p := filepath.Join("..", "..", "molo", "decode", "testdata", tc.file)
		d1 := ReadFileDurationMs(p)
		if d1 <= 0 {
			t.Fatalf("ReadFileDurationMs(%s) = %d, want > 0", tc.file, d1)
		}
		// Second read should return identical cached value.
		d2 := ReadFileDurationMs(p)
		if d2 != d1 {
			t.Fatalf("ReadFileDurationMs(%s) second call = %d, want %d", tc.file, d2, d1)
		}
	}

	if got := ReadFileDurationMs(filepath.Join(t.TempDir(), "missing.flac")); got != 0 {
		t.Fatalf("missing file duration = %d, want 0", got)
	}
}

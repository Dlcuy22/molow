package backend

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/molow/internal/trackcache"
	flacpcm "github.com/tphakala/go-flac/pcm"
)

func encodeMultiFrameFLAC(t *testing.T, seconds int) []byte {
	t.Helper()
	const (
		rate     = 48000
		channels = 2
	)
	samples := seconds * rate
	raw := make([]byte, samples*channels*2)
	var state uint32 = 0x12345678
	for i := 0; i < samples*channels; i++ {
		state = state*1664525 + 1013904223
		s := int16(state >> 16)
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(s))
	}

	var buf bytes.Buffer
	enc, err := flacpcm.NewEncoder(&buf, flacpcm.Config{
		SampleRate:       rate,
		BitDepth:         16,
		Channels:         channels,
		CompressionLevel: 0,
		TotalSamples:     uint64(samples),
	})
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	if _, err := enc.Write(raw); err != nil {
		t.Fatalf("enc.Write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("enc.Close: %v", err)
	}
	return buf.Bytes()
}

func TestProgressiveDecoderSeeksInDownloadedPrefixAndRefusesPastEnd(t *testing.T) {
	raw := encodeMultiFrameFLAC(t, 4)
	split := len(raw) * 6 / 10

	tc, err := trackcache.Open(t.TempDir(), int64(len(raw)*4))
	if err != nil {
		t.Fatal(err)
	}

	b := trackcache.NewStreamBuffer("flac-prefix", tc, nil)
	b.SetExt(".flac")
	if err := b.InitFile(); err != nil {
		t.Fatal(err)
	}
	if err := b.Append(raw[:split]); err != nil {
		t.Fatal(err)
	}

	r, err := b.Reader()
	if err != nil {
		t.Fatal(err)
	}
	inner, err := decode.Default.OpenReader(r)
	if err != nil {
		_ = r.Close()
		b.Finish(nil)
		t.Fatalf("OpenReader: %v", err)
	}
	dec := wrapProgressiveDecoder(inner, r, b)
	defer dec.Close()

	seeker, ok := dec.(decode.Seeker)
	if !ok {
		t.Fatal("progressiveDecoder does not implement decode.Seeker")
	}

	pcm := make([]float32, 2*512)
	if n, err := dec.ReadFrames(pcm); err != nil || n == 0 {
		t.Fatalf("initial ReadFrames = (%d, %v)", n, err)
	}

	// Seeking backward within the already-downloaded prefix lands natively while
	// the download is still incomplete.
	if err := seeker.SeekFrame(8192); err != nil {
		t.Fatalf("backward SeekFrame(8192): %v", err)
	}
	if n, err := dec.ReadFrames(pcm); err != nil || n == 0 {
		t.Fatalf("ReadFrames after backward seek = (%d, %v)", n, err)
	}

	// Seeking past the downloaded prefix reports ErrNotSeekable so the streamer
	// can fall back to reopen-and-discard without disturbing the active decoder.
	totalFrames := dec.Info().TotalFrames
	if totalFrames <= 0 {
		t.Fatalf("unexpected TotalFrames = %d", totalFrames)
	}
	pastTarget := totalFrames * 9 / 10
	if err := seeker.SeekFrame(pastTarget); !errors.Is(err, decode.ErrNotSeekable) {
		t.Fatalf("SeekFrame(%d) past prefix = %v, want ErrNotSeekable", pastTarget, err)
	}

	if err := b.Append(raw[split:]); err != nil {
		t.Fatal(err)
	}
	b.Finish(nil)

	if err := seeker.SeekFrame(pastTarget); err != nil {
		t.Fatalf("SeekFrame(%d) after Finish: %v", pastTarget, err)
	}
	if n, err := dec.ReadFrames(pcm); err != nil || n == 0 {
		t.Fatalf("ReadFrames after final upgrade seek = (%d, %v)", n, err)
	}
}

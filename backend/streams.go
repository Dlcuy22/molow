package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/dlcuy22/molo/core"
	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/molow/internal/trackcache"
)

// openSeekableBufferDecoder opens a completed StreamBuffer through the decode
// registry, marking the buffer verified before promotion into trackcache.
func openSeekableBufferDecoder(b *trackcache.StreamBuffer) (decode.Decoder, error) {
	rc, err := b.OpenSeekable()
	if err != nil {
		return nil, err
	}
	dec, err := openSeekableContainer(rc)
	if err != nil {
		_ = rc.Close()

		return nil, err
	}
	// A file no decoder accepted must not enter trackcache: the bytes would be
	// replayed on every later open, and the failure would outlive a restart.
	b.MarkVerified()

	return wrapClosingDecoder(dec, rc), nil
}

// openSeekableContainer opens the local file behind rc through the decode
// registry, so the container is chosen from the bytes.
func openSeekableContainer(rc io.ReadSeekCloser) (decode.Decoder, error) {
	named, ok := rc.(interface{ Name() string })
	if !ok {
		return decode.NewWebMOpusFactory().OpenReader(rc)
	}

	return decode.Default.Open(named.Name())
}

type closingDecoder struct {
	decode.Decoder
	closer io.Closer
}

func (d closingDecoder) Close() error {
	decErr := d.Decoder.Close()
	closeErr := d.closer.Close()
	if decErr != nil {
		return decErr
	}

	return closeErr
}

func (d closingDecoder) DecoderName() string {
	name, _ := decode.Describe(d.Decoder)

	return name
}

func (d closingDecoder) ParserName() string {
	_, parser := decode.Describe(d.Decoder)

	return parser
}

type seekableClosingDecoder struct {
	closingDecoder
	seeker decode.Seeker
}

func (d seekableClosingDecoder) SeekFrame(frame int64) error {
	return d.seeker.SeekFrame(frame)
}

func wrapClosingDecoder(dec decode.Decoder, c io.Closer) decode.Decoder {
	base := closingDecoder{Decoder: dec, closer: c}
	if s, ok := dec.(decode.Seeker); ok {
		return seekableClosingDecoder{closingDecoder: base, seeker: s}
	}

	return base
}

type progressiveDecoder struct {
	mu       sync.Mutex
	dec      decode.Decoder
	buf      *trackcache.StreamBuffer
	upgraded bool
}

func wrapProgressiveDecoder(dec decode.Decoder, c io.Closer, buf *trackcache.StreamBuffer) decode.Decoder {
	base := wrapClosingDecoder(dec, c)
	if buf == nil {
		return base
	}

	return &progressiveDecoder{dec: base, buf: buf}
}

func (d *progressiveDecoder) Info() core.StreamInfo {
	d.mu.Lock()
	dec := d.dec
	d.mu.Unlock()

	return dec.Info()
}

func (d *progressiveDecoder) ReadFrames(dst []float32) (int, error) {
	d.mu.Lock()
	dec := d.dec
	d.mu.Unlock()

	return dec.ReadFrames(dst)
}

func (d *progressiveDecoder) Close() error {
	d.mu.Lock()
	dec := d.dec
	d.mu.Unlock()

	return dec.Close()
}

func (d *progressiveDecoder) DecoderName() string {
	d.mu.Lock()
	dec := d.dec
	d.mu.Unlock()
	name, _ := decode.Describe(dec)

	return name
}

func (d *progressiveDecoder) ParserName() string {
	d.mu.Lock()
	dec := d.dec
	d.mu.Unlock()
	_, parser := decode.Describe(dec)

	return parser
}

func (d *progressiveDecoder) swap(next decode.Decoder, upgraded bool) {
	d.mu.Lock()
	old := d.dec
	d.dec = next
	d.upgraded = upgraded
	d.mu.Unlock()
	_ = old.Close()
}

func (d *progressiveDecoder) SeekFrame(frame int64) error {
	if frame < 0 {
		return fmt.Errorf("decode: negative seek target %d", frame)
	}

	d.mu.Lock()
	cur := d.dec
	upgraded := d.upgraded
	d.mu.Unlock()

	if upgraded {
		if seeker, ok := cur.(decode.Seeker); ok {
			return seeker.SeekFrame(frame)
		}

		return decode.ErrNotSeekable
	}

	dl, _, done, _ := d.buf.Progress()
	if done {
		next, err := openSeekableBufferDecoder(d.buf)
		if err != nil {
			return decode.ErrNotSeekable
		}
		seeker, ok := next.(decode.Seeker)
		if !ok {
			_ = next.Close()

			return decode.ErrNotSeekable
		}
		if err := seeker.SeekFrame(frame); err != nil {
			_ = next.Close()

			return err
		}
		d.swap(next, true)

		return nil
	}

	// Only codecs whose OpenReader stops after the leading header can seek on
	// a growing file; container index walkers would stall waiting for EOF.
	name, _ := decode.Describe(cur)
	if name != "go-flac" || dl <= 0 {
		return decode.ErrNotSeekable
	}

	sr, err := d.buf.SeekableReader()
	if err != nil {
		return decode.ErrNotSeekable
	}
	cand, err := decode.Default.OpenReader(sr)
	if err != nil {
		_ = sr.Close()

		return decode.ErrNotSeekable
	}
	wrapped := wrapClosingDecoder(cand, sr)
	seeker, ok := wrapped.(decode.Seeker)
	if !ok {
		_ = wrapped.Close()

		return decode.ErrNotSeekable
	}
	if err := seeker.SeekFrame(frame); err != nil {
		_ = wrapped.Close()

		return decode.ErrNotSeekable
	}

	// Probe one short slice to catch a target past the downloaded prefix
	// before swapping, since go-flac clamps past-end seeks to EOF silently.
	probe := make([]float32, 2*32)
	if n, err := wrapped.ReadFrames(probe); n == 0 || (err != nil && !errors.Is(err, io.EOF)) {
		_ = wrapped.Close()

		return decode.ErrNotSeekable
	}
	if err := seeker.SeekFrame(frame); err != nil {
		_ = wrapped.Close()

		return decode.ErrNotSeekable
	}
	sr.UnlockTail()

	d.swap(wrapped, false)

	return nil
}

func copyStreamToBuffer(ctx context.Context, body io.Reader, b *trackcache.StreamBuffer, limit int64) error {
	chunk := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := body.Read(chunk)
		if n > 0 {
			total += int64(n)
			if total > limit {
				return fmt.Errorf("stream exceeds %d bytes", limit)
			}
			if werr := b.Append(chunk[:n]); werr != nil {
				return werr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}
	}
}

package trackcache

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"sync"
)

// StreamTracker indexes active progressive stream buffers by track ref so
// snapshot reads can inspect download progress and reader stalls during a seek.
type StreamTracker struct {
	mu     sync.Mutex
	byRef  map[string]*StreamBuffer
	onWait func()
}

// NewStreamTracker constructs a StreamTracker that invokes onWait whenever a
// reader stalls on undownloaded bytes or a tracked stream updates its total.
func NewStreamTracker(onWait func()) *StreamTracker {
	return &StreamTracker{
		byRef:  make(map[string]*StreamBuffer),
		onWait: onWait,
	}
}

// Notify fires the registered wake callback, if any.
func (t *StreamTracker) Notify() {
	if t == nil || t.onWait == nil {
		return
	}
	t.onWait()
}

// Track binds b to ref and wires the tracker's wake callback onto b.
func (t *StreamTracker) Track(ref string, b *StreamBuffer) {
	if t == nil || ref == "" || b == nil {
		return
	}
	b.SetWaitCallback(t.onWait)
	t.mu.Lock()
	if t.byRef == nil {
		t.byRef = make(map[string]*StreamBuffer)
	}
	t.byRef[ref] = b
	t.mu.Unlock()
}

// RetainOnly removes every tracked buffer except ref so inactive entries drop
// on track switches.
func (t *StreamTracker) RetainOnly(ref string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	for k := range t.byRef {
		if k != ref {
			delete(t.byRef, k)
		}
	}
	t.mu.Unlock()
}

// ProtectActive marks the existing transfer before its last reader releases it.
func (t *StreamTracker) ProtectActive(key string) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range t.byRef {
		if b.id != key {
			continue
		}
		b.mu.Lock()
		active := b.meta != nil && b.path != "" && b.err == nil && !b.cleaned && !b.committed && (!b.done || b.readers > 0)
		if active {
			b.meta.Protected = true
		}
		b.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

// Progress reports the current download metrics for ref if actively tracked.
func (t *StreamTracker) Progress(ref string) (downloaded, total int64, done, waiting, ok bool) {
	if t == nil || ref == "" {
		return 0, 0, false, false, false
	}
	t.mu.Lock()
	b := t.byRef[ref]
	t.mu.Unlock()
	if b == nil {
		return 0, 0, false, false, false
	}
	dl, tot, fin, wait := b.Progress()

	return dl, tot, fin, wait, true
}

// StreamBuffer streams one downloaded track into a temporary file on disk.
// A single producer writes chunks sequentially; forward readers open their own
// read handle and park on cond until written advances past their cursor or the
// download ends. When all readers close after a clean finish, a verified file
// within the cache budget is promoted atomically into [Store].
type StreamBuffer struct {
	mu          sync.Mutex
	cond        *sync.Cond
	id          string
	ext         string
	tracks      *Store
	log         *slog.Logger
	dir         string
	path        string
	writer      *os.File
	written     int64
	total       int64
	waiting     int
	onWait      func()
	done        bool
	err         error
	meta        *Meta
	verified    bool
	committed   bool
	cleaned     bool
	hadSeekable bool
	readers     int
}

// NewStreamBuffer prepares a progressive buffer backed by tracks when non-nil.
func NewStreamBuffer(id string, tracks *Store, log *slog.Logger) *StreamBuffer {
	dir := ""
	if tracks != nil {
		dir = tracks.Dir()
	}
	b := &StreamBuffer{
		id:     id,
		tracks: tracks,
		log:    log,
		dir:    dir,
	}
	b.cond = sync.NewCond(&b.mu)

	return b
}

// SetDir overrides the temporary file directory when no Store is configured.
func (b *StreamBuffer) SetDir(dir string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.dir = dir
	b.mu.Unlock()
}

// SetExt records the container extension used when committing into [Store].
func (b *StreamBuffer) SetExt(ext string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.ext = ext
	b.mu.Unlock()
}

// Ext reports the container extension recorded on b.
func (b *StreamBuffer) Ext() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	ext := b.ext
	b.mu.Unlock()

	return ext
}

// SetMeta records the metadata pair written when the buffer is promoted into
// the store. Callers set it once the track's identity is known.
func (b *StreamBuffer) SetMeta(meta Meta) {
	if b == nil || meta.Ref == "" {
		return
	}
	b.mu.Lock()
	copied := meta
	b.meta = &copied
	b.mu.Unlock()
}

// SetTotal records the expected stream size in bytes when known.
func (b *StreamBuffer) SetTotal(total int64) {
	if b == nil || total <= 0 {
		return
	}
	b.mu.Lock()
	b.total = total
	b.mu.Unlock()
}

// SetWaitCallback registers fn to run when a reader parks on undownloaded data.
func (b *StreamBuffer) SetWaitCallback(fn func()) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.onWait = fn
	b.mu.Unlock()
}

// MarkVerified marks the buffered file as accepted by a decoder so Finish can
// promote it into [Store].
func (b *StreamBuffer) MarkVerified() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.verified = true
	b.mu.Unlock()
}

// Progress returns written bytes, expected total bytes, completion state, and
// whether any reader is currently blocked waiting for new chunks.
func (b *StreamBuffer) Progress() (downloaded, total int64, done, waiting bool) {
	if b == nil {
		return 0, 0, false, false
	}
	b.mu.Lock()
	downloaded = b.written
	total = b.total
	done = b.done
	waiting = b.waiting > 0
	b.mu.Unlock()

	return downloaded, total, done, waiting
}

// InitFile opens the backing temporary file on disk.
func (b *StreamBuffer) InitFile() error {
	b.mu.Lock()
	dir := b.dir
	id := b.id
	b.mu.Unlock()

	pattern := "molow-stream-*.tmp"
	if id != "" {
		pattern = id + ".tmp*"
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	path := f.Name()
	runtime.AddCleanup(b, func(p string) {
		_ = os.Remove(p)
	}, path)

	b.mu.Lock()
	b.path = path
	b.writer = f
	b.mu.Unlock()

	return nil
}

// Append writes one chunk to the temp file and wakes any reader waiting on it.
func (b *StreamBuffer) Append(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	b.mu.Lock()
	w := b.writer
	b.mu.Unlock()
	if w == nil {
		return errors.New("trackcache: stream writer closed")
	}
	if _, err := w.Write(p); err != nil {
		return err
	}
	b.mu.Lock()
	b.written += int64(len(p))
	b.cond.Broadcast()
	b.mu.Unlock()

	return nil
}

// Finish closes the writer and marks the end of the download. err, when
// non-nil, is surfaced to readers once all written bytes are drained.
func (b *StreamBuffer) Finish(err error) {
	b.mu.Lock()
	w := b.writer
	b.writer = nil
	b.done = true
	b.err = err
	b.cond.Broadcast()
	b.mu.Unlock()

	if w != nil {
		if cerr := w.Close(); cerr != nil && err == nil {
			b.mu.Lock()
			b.err = cerr
			b.mu.Unlock()
		}
	}

	b.mu.Lock()
	promoted, written := b.maybeFinalizeLocked()
	b.mu.Unlock()

	b.logStored(promoted, written)
}

func (b *StreamBuffer) logStored(promoted bool, written int64) {
	if !promoted || b.tracks == nil || b.log == nil {
		return
	}
	st := b.tracks.Stats()
	b.log.Debug("trackcache: stored", "id", b.id, "bytes", written, "files", st.Count, "totalBytes", st.TotalBytes)
}

// maybeFinalizeLocked promotes the finished temp file into trackcache once no
// reader still holds the temp path open (Windows refuses os.Rename over an
// open handle). Unpromoted temp files stay available for reopen/Upgrade until
// a seekable reader closes or the download fails.
func (b *StreamBuffer) maybeFinalizeLocked() (bool, int64) {
	if !b.done || b.readers > 0 || b.cleaned || b.committed || b.path == "" {
		return false, 0
	}
	if b.err == nil && b.verified && b.tracks != nil && b.written > 0 {
		var (
			promoted bool
			err      error
		)
		promoted, err = b.tracks.CommitFileExtMeta(b.id, b.ext, b.path, b.meta)
		if err != nil {
			if b.log != nil {
				b.log.Warn("trackcache: store failed", "id", b.id, "error", err)
			}
		} else if promoted {
			b.committed = true
			b.path = ""

			return true, b.written
		}
	}

	if b.err != nil || b.hadSeekable {
		_ = os.Remove(b.path)
		b.cleaned = true
		b.path = ""
	}

	return false, 0
}

func (b *StreamBuffer) releaseReader() {
	b.mu.Lock()
	if b.readers > 0 {
		b.readers--
	}
	promoted, written := b.maybeFinalizeLocked()
	b.mu.Unlock()

	b.logStored(promoted, written)
}

// Reader returns a fresh forward-only reader starting at byte zero. It
// intentionally does not implement [io.Seeker], so decoders read sequentially
// while chunks continue arriving on disk.
func (b *StreamBuffer) Reader() (io.ReadCloser, error) {
	rc, f, _, err := b.openReaderFile(false)
	if err != nil {
		return nil, err
	}
	if rc != nil {
		return rc, nil
	}

	return &streamReader{buf: b, f: f}, nil
}

// SeekableReader returns a seekable handle whose SeekEnd is pinned to the
// bytes written so far, keeping header-only decoders within the downloaded
// prefix until UnlockTail resumes live streaming past seekEnd.
func (b *StreamBuffer) SeekableReader() (*SeekStreamReader, error) {
	rc, f, seekEnd, err := b.openReaderFile(true)
	if err != nil {
		return nil, err
	}
	if rc != nil {
		return &SeekStreamReader{file: rc}, nil
	}

	return &SeekStreamReader{
		streamReader: streamReader{buf: b, f: f},
		seekEnd:      seekEnd,
		capped:       true,
	}, nil
}

func (b *StreamBuffer) openReaderFile(seekable bool) (io.ReadSeekCloser, *os.File, int64, error) {
	b.mu.Lock()
	if b.done && b.err != nil {
		err := b.err
		b.mu.Unlock()

		return nil, nil, 0, err
	}
	path := b.path
	if path == "" && b.committed && b.tracks != nil {
		id := b.id
		tracks := b.tracks
		b.mu.Unlock()
		if rc, _, ok := tracks.Get(id); ok {
			return rc, nil, 0, nil
		}

		return nil, nil, 0, errors.New("trackcache: cached track evicted before open")
	}
	if path == "" {
		b.mu.Unlock()

		return nil, nil, 0, errors.New("trackcache: stream file unavailable")
	}
	var seekEnd int64
	if seekable {
		seekEnd = b.written
	}
	b.readers++
	b.mu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		b.releaseReader()

		return nil, nil, 0, err
	}

	return nil, f, seekEnd, nil
}

// Wait blocks until the download finishes or ctx is cancelled.
func (b *StreamBuffer) Wait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// Waking on cancellation takes the lock, so the wake cannot slip between
	// the check in the loop and the park; Broadcast alone would race.
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		b.cond.Broadcast()
		b.mu.Unlock()
	})
	defer stop()

	b.mu.Lock()
	defer b.mu.Unlock()
	for !b.done {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.cond.Wait()
	}

	return b.err
}

// WaitStop blocks until the download finishes, ctx cancels, or stop closes.
func (b *StreamBuffer) WaitStop(ctx context.Context, stop <-chan struct{}) error {
	if stop == nil {
		return b.Wait(ctx)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			cancel()
		case <-done:
		}
	}()

	return b.Wait(wctx)
}

// OpenSeekable returns a seekable handle once the stream has completed cleanly.
func (b *StreamBuffer) OpenSeekable() (io.ReadSeekCloser, error) {
	b.mu.Lock()
	if !b.done {
		b.mu.Unlock()

		return nil, errors.New("trackcache: stream not finished")
	}
	if b.err != nil {
		err := b.err
		b.mu.Unlock()

		return nil, err
	}
	if b.committed && b.tracks != nil {
		id := b.id
		tracks := b.tracks
		b.mu.Unlock()
		if rc, _, ok := tracks.Get(id); ok {
			return rc, nil
		}

		return nil, errors.New("trackcache: cached track evicted before open")
	}
	path := b.path
	if path == "" {
		b.mu.Unlock()

		return nil, errors.New("trackcache: stream file unavailable")
	}
	b.hadSeekable = true
	b.readers++
	b.mu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		b.releaseReader()

		return nil, err
	}

	return &tempReader{File: f, buf: b}, nil
}

type streamReader struct {
	buf  *StreamBuffer
	f    *os.File
	off  int64
	once sync.Once
}

func (r *streamReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.buf.mu.Lock()
	if r.off >= r.buf.written && !r.buf.done {
		r.buf.waiting++
		var notify func()
		if r.buf.waiting == 1 {
			notify = r.buf.onWait
		}
		if notify != nil {
			r.buf.mu.Unlock()
			notify()
			r.buf.mu.Lock()
		}
		for r.off >= r.buf.written && !r.buf.done {
			r.buf.cond.Wait()
		}
		r.buf.waiting--
	}
	avail := r.buf.written - r.off
	done := r.buf.done
	berr := r.buf.err
	r.buf.mu.Unlock()

	if avail <= 0 {
		if done && berr != nil {
			return 0, berr
		}

		return 0, io.EOF
	}
	if int64(len(p)) > avail {
		p = p[:avail]
	}
	n, err := r.f.ReadAt(p, r.off)
	r.off += int64(n)
	if n > 0 {
		return n, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	if done && berr != nil {
		return 0, berr
	}

	return 0, io.EOF
}

func (r *streamReader) Close() error {
	var err error
	r.once.Do(func() {
		err = r.f.Close()
		r.buf.releaseReader()
	})

	return err
}

// SeekStreamReader reads sequentially from a live StreamBuffer while keeping
// seeks bounded to the downloaded snapshot until UnlockTail clears the cap.
type SeekStreamReader struct {
	streamReader
	file    io.ReadSeekCloser
	seekEnd int64
	mu      sync.Mutex
	capped  bool
}

// UnlockTail switches Read from the bounded snapshot cap to live streaming so
// sequential playback past seekEnd waits on incoming chunks.
func (r *SeekStreamReader) UnlockTail() {
	if r == nil || r.file != nil {
		return
	}
	r.mu.Lock()
	r.capped = false
	r.mu.Unlock()
}

// Read satisfies io.Reader, stopping at seekEnd while capped.
func (r *SeekStreamReader) Read(p []byte) (int, error) {
	if r.file != nil {
		return r.file.Read(p)
	}
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	capped := r.capped
	seekEnd := r.seekEnd
	r.mu.Unlock()
	if capped {
		avail := seekEnd - r.off
		if avail <= 0 {
			return 0, io.EOF
		}
		if int64(len(p)) > avail {
			p = p[:avail]
		}
		n, err := r.f.ReadAt(p, r.off)
		r.off += int64(n)
		if n > 0 {
			return n, nil
		}
		if err != nil {
			return 0, err
		}

		return 0, io.EOF
	}

	return r.streamReader.Read(p)
}

// Seek repositions within [0, seekEnd] when backed by a live buffer.
func (r *SeekStreamReader) Seek(offset int64, whence int) (int64, error) {
	if r.file != nil {
		return r.file.Seek(offset, whence)
	}
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = r.off + offset
	case io.SeekEnd:
		next = r.seekEnd + offset
	default:
		return 0, errors.New("trackcache: invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("trackcache: negative seek offset")
	}
	r.off = next

	return next, nil
}

// Close releases the underlying file handle and reader reference.
func (r *SeekStreamReader) Close() error {
	if r.file != nil {
		return r.file.Close()
	}

	return r.streamReader.Close()
}

type tempReader struct {
	*os.File
	buf  *StreamBuffer
	once sync.Once
}

func (r *tempReader) Close() error {
	var err error
	r.once.Do(func() {
		err = r.File.Close()
		r.buf.releaseReader()
	})

	return err
}

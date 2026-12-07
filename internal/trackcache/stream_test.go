package trackcache

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestStreamBufferWakesBlockedReader(t *testing.T) {
	b := NewStreamBuffer("wake", nil, nil)
	b.SetDir(t.TempDir())
	if err := b.InitFile(); err != nil {
		t.Fatal(err)
	}
	r, err := b.Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer b.Finish(nil)

	started := make(chan struct{})
	got := make(chan string, 1)
	go func() {
		close(started)
		p := make([]byte, 4)
		n, err := r.Read(p)
		if err != nil {
			got <- "error: " + err.Error()

			return
		}
		got <- string(p[:n])
	}()

	<-started
	time.Sleep(10 * time.Millisecond)
	if err := b.Append([]byte("abcd")); err != nil {
		t.Fatal(err)
	}

	select {
	case s := <-got:
		if s != "abcd" {
			t.Fatalf("Read got %q, want abcd", s)
		}
	case <-time.After(time.Second):
		t.Fatal("Append did not wake a blocked Read")
	}
}

func TestStreamBufferFinishesWithEOFOrError(t *testing.T) {
	p := make([]byte, 8)

	eof := NewStreamBuffer("eof", nil, nil)
	eof.SetDir(t.TempDir())
	if err := eof.InitFile(); err != nil {
		t.Fatal(err)
	}
	r, err := eof.Reader()
	if err != nil {
		t.Fatal(err)
	}
	if err := eof.Append([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	eof.Finish(nil)
	if n, err := r.Read(p); n != 3 || err != nil {
		t.Fatalf("Read = (%d, %v), want (3, nil)", n, err)
	}
	if n, err := r.Read(p); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("Read after drain = (%d, %v), want (0, io.EOF)", n, err)
	}
	_ = r.Close()

	cause := errors.New("download failed")
	failed := NewStreamBuffer("fail", nil, nil)
	failed.SetDir(t.TempDir())
	if err := failed.InitFile(); err != nil {
		t.Fatal(err)
	}
	rf, err := failed.Reader()
	if err != nil {
		t.Fatal(err)
	}
	if err := failed.Append([]byte("xy")); err != nil {
		t.Fatal(err)
	}
	failed.Finish(cause)
	if n, err := rf.Read(p); n != 2 || err != nil {
		t.Fatalf("Read = (%d, %v), want (2, nil)", n, err)
	}
	if n, err := rf.Read(p); n != 0 || !errors.Is(err, cause) {
		t.Fatalf("Read after drain = (%d, %v), want (0, %v)", n, err, cause)
	}
	_ = rf.Close()
}

func TestStreamBufferWaitReturnsBodyAndHonoursContext(t *testing.T) {
	b := NewStreamBuffer("wait", nil, nil)
	b.SetDir(t.TempDir())
	if err := b.InitFile(); err != nil {
		t.Fatal(err)
	}
	if err := b.Append([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	b.Finish(nil)
	if err := b.Wait(context.Background()); err != nil {
		t.Fatalf("Wait = %v, want nil", err)
	}
	rc, err := b.OpenSeekable()
	if err != nil {
		t.Fatalf("OpenSeekable: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != "hello" {
		t.Fatalf("OpenSeekable read = (%q, %v), want hello", got, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	blocked := NewStreamBuffer("cancel", nil, nil)
	done := make(chan error, 1)
	go func() {
		done <- blocked.Wait(ctx)
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Wait did not return on context cancellation")
	}
}

func TestStreamBufferSeekableReaderBoundsSeekEndAndStreamsPastIt(t *testing.T) {
	b := NewStreamBuffer("seekable", nil, nil)
	b.SetDir(t.TempDir())
	if err := b.InitFile(); err != nil {
		t.Fatal(err)
	}
	if err := b.Append([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}

	rs, err := b.SeekableReader()
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	defer b.Finish(nil)

	end, err := rs.Seek(0, io.SeekEnd)
	if err != nil || end != 10 {
		t.Fatalf("Seek(0, SeekEnd) = (%d, %v), want (10, nil)", end, err)
	}
	if pos, err := rs.Seek(2, io.SeekStart); err != nil || pos != 2 {
		t.Fatalf("Seek(2, SeekStart) = (%d, %v), want (2, nil)", pos, err)
	}

	head := make([]byte, 5)
	if n, err := io.ReadFull(rs, head); err != nil || string(head[:n]) != "23456" {
		t.Fatalf("read prefix = (%q, %v), want 23456", head[:n], err)
	}
	if n, err := io.ReadAll(rs); err != nil || string(n) != "789" {
		t.Fatalf("capped tail = (%q, %v), want 789", n, err)
	}

	rs.UnlockTail()
	if pos, err := rs.Seek(7, io.SeekStart); err != nil || pos != 7 {
		t.Fatalf("Seek(7, SeekStart) = (%d, %v), want (7, nil)", pos, err)
	}
	if err := b.Append([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	b.Finish(nil)

	tail, err := io.ReadAll(rs)
	if err != nil || string(tail) != "789abcdef" {
		t.Fatalf("read tail = (%q, %v), want 789abcdef", tail, err)
	}
}

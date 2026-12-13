package backend

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	ytm "github.com/dlcuy22/ytm-go"
)

func dnsFailure() error {
	return fmt.Errorf("Post %q: %w", "https://music.youtube.com/youtubei/v1/player", &net.DNSError{
		Err: "no such host", Name: "music.youtube.com", IsNotFound: true,
	})
}

func newRetryTestProvider(t *testing.T) (*ytmProvider, *[]time.Duration, *int) {
	t.Helper()
	p := newYTMProvider(newYTMIndex(), nil, false, nil)
	waits := &[]time.Duration{}
	notified := new(int)
	p.retrySleep = func(_ context.Context, d time.Duration) error {
		*waits = append(*waits, d)
		return nil
	}
	p.onConnectionFailed = func() { *notified++ }

	return p, waits, notified
}

func TestRetryStreamsSucceedsAfterConnectivityFailures(t *testing.T) {
	p, waits, notified := newRetryTestProvider(t)

	attempts := 0
	var retryingDuringWait []bool
	p.retrySleep = func(_ context.Context, d time.Duration) error {
		*waits = append(*waits, d)
		retryingDuringWait = append(retryingDuringWait, p.retrying.Load())
		return nil
	}
	streams, err := p.retryStreams(context.Background(), func() (*ytm.Streams, error) {
		attempts++
		if attempts < 3 {
			return nil, dnsFailure()
		}
		return &ytm.Streams{}, nil
	})
	if err != nil {
		t.Fatalf("retryStreams: %v", err)
	}
	if streams == nil || attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
	if len(*waits) != 2 || (*waits)[0] != time.Second || (*waits)[1] != 2*time.Second {
		t.Fatalf("waits = %v, want [1s 2s]", *waits)
	}
	if len(retryingDuringWait) != 2 || !retryingDuringWait[0] || !retryingDuringWait[1] {
		t.Fatalf("retrying during waits = %v, want [true true]", retryingDuringWait)
	}
	if p.retrying.Load() {
		t.Fatal("retrying still set after success")
	}
	if *notified != 0 {
		t.Fatalf("connection-failed notifications = %d, want 0", *notified)
	}
}

func TestRetryStreamsExhaustsAndNotifiesOnce(t *testing.T) {
	p, waits, notified := newRetryTestProvider(t)

	attempts := 0
	_, err := p.retryStreams(context.Background(), func() (*ytm.Streams, error) {
		attempts++
		return nil, dnsFailure()
	})
	if !isConnectivityError(err) {
		t.Fatalf("err = %v, want the connectivity failure", err)
	}
	if attempts != 1+ytmResolveMaxRetries {
		t.Fatalf("attempts = %d, want %d", attempts, 1+ytmResolveMaxRetries)
	}
	if len(*waits) != ytmResolveMaxRetries {
		t.Fatalf("waits = %v, want %d waits", *waits, ytmResolveMaxRetries)
	}
	if *notified != 1 {
		t.Fatalf("connection-failed notifications = %d, want 1", *notified)
	}
	if p.retrying.Load() {
		t.Fatal("retrying still set after exhaustion")
	}
}

func TestRetryStreamsDoesNotRetryOtherErrors(t *testing.T) {
	p, waits, notified := newRetryTestProvider(t)

	attempts := 0
	_, err := p.retryStreams(context.Background(), func() (*ytm.Streams, error) {
		attempts++
		return nil, errors.New("status 401")
	})
	if err == nil || attempts != 1 {
		t.Fatalf("attempts = %d err = %v, want 1 attempt with the error", attempts, err)
	}
	if len(*waits) != 0 || *notified != 0 {
		t.Fatalf("waits = %v notified = %d, want no retry and no modal event", *waits, *notified)
	}
}

func TestRetryStreamsAbortsWhenWaitIsCancelled(t *testing.T) {
	p, _, notified := newRetryTestProvider(t)
	p.retrySleep = func(context.Context, time.Duration) error { return context.Canceled }

	attempts := 0
	_, err := p.retryStreams(context.Background(), func() (*ytm.Streams, error) {
		attempts++
		return nil, dnsFailure()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context canceled", err)
	}
	if attempts != 1 || *notified != 0 || p.retrying.Load() {
		t.Fatalf("attempts = %d notified = %d retrying = %v, want abort without another attempt or notification", attempts, *notified, p.retrying.Load())
	}
}

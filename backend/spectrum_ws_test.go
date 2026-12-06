package backend

import (
	"context"
	"encoding/binary"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type finiteCountingTap struct {
	reads int
}

func (f *finiteCountingTap) Read([]float32) int {
	f.reads++
	return 0
}

func waitWSClients(t *testing.T, svc *PlayerService, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.spectrumWS.mu.Lock()
		n := len(svc.spectrumWS.clients)
		svc.spectrumWS.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	svc.spectrumWS.mu.Lock()
	got := len(svc.spectrumWS.clients)
	svc.spectrumWS.mu.Unlock()
	t.Fatalf("ws client count = %d, want %d", got, want)
}

func TestSpectrumWSAuthAndBinaryDelivery(t *testing.T) {
	svc := spectrumService(t)
	svc.tap = &finiteCountingTap{}
	if err := svc.rebuildRunner(); err != nil {
		t.Fatalf("rebuildRunner: %v", err)
	}

	var emitted int
	svc.emitHook = func(name string, _ any) {
		if name == eventFrame {
			emitted++
		}
	}

	svc.startSpectrumWS()
	defer svc.stopSpectrumWS()

	wsURL := svc.SpectrumStreamURL()
	if !strings.HasPrefix(wsURL, "ws://127.0.0.1:") {
		t.Fatalf("SpectrumStreamURL = %q, want ws://127.0.0.1:<port>/<token>/spectrum", wsURL)
	}

	httpURL := "http" + strings.TrimPrefix(wsURL, "ws")
	badURL := httpURL[:strings.Index(httpURL[7:], "/")+7] + "/wrongtoken/spectrum"
	respBad, err := http.Get(badURL)
	if err != nil {
		t.Fatalf("bad token get: %v", err)
	}
	respBad.Body.Close()
	if respBad.StatusCode != http.StatusNotFound {
		t.Fatalf("bad token status = %d, want 404", respBad.StatusCode)
	}

	respPost, err := http.Post(httpURL, "text/plain", nil)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	respPost.Body.Close()
	if respPost.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("post status = %d, want 405", respPost.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	waitWSClients(t, svc, 1)

	want := []float64{0.125, 0.5, 0.875}
	if !svc.broadcastSpectrumWS(want) {
		t.Fatal("broadcastSpectrumWS = false with client connected, want true")
	}

	msgType, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("conn.Read: %v", err)
	}
	if msgType != websocket.MessageBinary {
		t.Fatalf("msgType = %v, want binary", msgType)
	}
	if len(payload) != len(want)*4 {
		t.Fatalf("payload len = %d, want %d bytes", len(payload), len(want)*4)
	}
	for i, w := range want {
		got := float64(math.Float32frombits(binary.LittleEndian.Uint32(payload[i*4:])))
		if math.Abs(got-w) > 1e-6 {
			t.Fatalf("band[%d] = %v, want %v", i, got, w)
		}
	}

	// While connected, publishSpectrum routes frames over WS and skips eventFrame.
	svc.publishSpectrum()
	if emitted != 0 {
		t.Fatalf("eventFrame emitHook called %d times while WS client connected, want 0", emitted)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("conn.Read publishSpectrum: %v", err)
	}

	// Disconnecting the client restores Wails event fallback cleanly.
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	waitWSClients(t, svc, 0)

	svc.spectrumMu.Lock()
	svc.spectrumLast = svc.spectrumLast[:0]
	svc.spectrumLastSilent = false
	svc.spectrumMu.Unlock()

	svc.publishSpectrum()
	if emitted != 1 {
		t.Fatalf("fallback emitHook called %d times after WS disconnect, want 1", emitted)
	}

	svc.stopSpectrumWS()
	if got := svc.SpectrumStreamURL(); got != "" {
		t.Fatalf("SpectrumStreamURL after stop = %q, want empty", got)
	}
}

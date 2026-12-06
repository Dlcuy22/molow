package backend

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	spectrumWSPathSuffix = "/spectrum"
	spectrumWSWriteLimit = 2 * time.Second
)

type spectrumWSServer struct {
	mu      sync.Mutex
	srv     *http.Server
	ctx     context.Context
	cancel  context.CancelFunc
	url     string
	clients map[*spectrumWSClient]struct{}
	wg      sync.WaitGroup

	encodeMu  sync.Mutex
	encodeBuf []byte
}

type spectrumWSClient struct {
	mu      sync.Mutex
	pending []byte
	writing []byte
	notify  chan struct{}
}

func newSpectrumWSClient() *spectrumWSClient {
	return &spectrumWSClient{
		notify: make(chan struct{}, 1),
	}
}

// queue overwrites any unread frame so a stalled consumer never backpressures
// the 60 Hz audio pump.
func (c *spectrumWSClient) queue(frame []byte) {
	c.mu.Lock()
	c.pending = append(c.pending[:0], frame...)
	c.mu.Unlock()

	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *spectrumWSClient) take() []byte {
	c.mu.Lock()
	if len(c.pending) == 0 {
		c.mu.Unlock()
		return nil
	}
	c.pending, c.writing = c.writing, c.pending
	c.pending = c.pending[:0]
	out := c.writing
	c.mu.Unlock()
	return out
}

// encodeSpectrumBinary encodes float64 band levels as packed little-endian
// float32s so the frontend can view the ArrayBuffer directly with zero parsing.
func encodeSpectrumBinary(bands []float64, dst []byte) []byte {
	need := len(bands) * 4
	if cap(dst) < need {
		dst = make([]byte, need)
	} else {
		dst = dst[:need]
	}
	for i, v := range bands {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(float32(v)))
	}
	return dst
}

// SpectrumStreamURL returns the authenticated loopback WebSocket URL used for
// binary 60 Hz spectrum delivery, or empty when the socket server is inactive.
func (s *PlayerService) SpectrumStreamURL() string {
	s.spectrumWS.mu.Lock()
	defer s.spectrumWS.mu.Unlock()
	return s.spectrumWS.url
}

func (s *PlayerService) startSpectrumWS() {
	s.spectrumWS.mu.Lock()
	if s.spectrumWS.srv != nil {
		s.spectrumWS.mu.Unlock()
		return
	}

	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		s.spectrumWS.mu.Unlock()
		s.logger().Warn("spectrum: loopback token failed", "error", err)
		return
	}
	token := hex.EncodeToString(tokenBytes[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.spectrumWS.mu.Unlock()
		s.logger().Warn("spectrum: loopback listen failed", "error", err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           s.newSpectrumWSHandler(token),
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.spectrumWS.srv = srv
	s.spectrumWS.ctx = ctx
	s.spectrumWS.cancel = cancel
	s.spectrumWS.url = fmt.Sprintf("ws://%s/%s%s", ln.Addr().String(), token, spectrumWSPathSuffix)
	if s.spectrumWS.clients == nil {
		s.spectrumWS.clients = make(map[*spectrumWSClient]struct{})
	}
	s.spectrumWS.mu.Unlock()

	s.logger().Debug("spectrum: websocket listening", "addr", ln.Addr().String())
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.logger().Warn("spectrum: websocket stopped", "error", err)
		}
	}()
}

func (s *PlayerService) stopSpectrumWS() {
	s.spectrumWS.mu.Lock()
	srv := s.spectrumWS.srv
	cancel := s.spectrumWS.cancel
	s.spectrumWS.srv = nil
	s.spectrumWS.ctx = nil
	s.spectrumWS.cancel = nil
	s.spectrumWS.url = ""
	s.spectrumWS.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if srv != nil {
		_ = srv.Close()
	}
	s.spectrumWS.wg.Wait()
}

func (s *PlayerService) newSpectrumWSHandler(token string) http.Handler {
	expectedPath := "/" + token + spectrumWSPathSuffix
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(expectedPath)) != 1 {
			http.NotFound(w, r)
			return
		}
		// Any local webview origin (wails.localhost, wails://, localhost dev) may connect;
		// the per-process 128-bit path token restricts access to authorized callers.
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			InsecureSkipVerify: true,
			CompressionMode:    websocket.CompressionDisabled,
		})
		if err != nil {
			return
		}
		s.serveSpectrumWSClient(conn)
	})
}

func (s *PlayerService) serveSpectrumWSClient(conn *websocket.Conn) {
	client := newSpectrumWSClient()

	s.spectrumWS.mu.Lock()
	baseCtx := s.spectrumWS.ctx
	if s.spectrumWS.srv == nil || baseCtx == nil {
		s.spectrumWS.mu.Unlock()
		_ = conn.Close(websocket.StatusGoingAway, "")
		return
	}
	if s.spectrumWS.clients == nil {
		s.spectrumWS.clients = make(map[*spectrumWSClient]struct{})
	}
	s.spectrumWS.clients[client] = struct{}{}
	s.spectrumWS.wg.Add(1)
	s.spectrumWS.mu.Unlock()

	defer func() {
		s.spectrumWS.mu.Lock()
		delete(s.spectrumWS.clients, client)
		s.spectrumWS.mu.Unlock()
		_ = conn.CloseNow()
		s.spectrumWS.wg.Done()
	}()

	if seed := s.lastSpectrumFrameCopy(); len(seed) > 0 {
		s.spectrumWS.encodeMu.Lock()
		s.spectrumWS.encodeBuf = encodeSpectrumBinary(seed, s.spectrumWS.encodeBuf)
		client.queue(s.spectrumWS.encodeBuf)
		s.spectrumWS.encodeMu.Unlock()
	}

	readCtx := conn.CloseRead(baseCtx)
	for {
		select {
		case <-readCtx.Done():
			return
		case <-client.notify:
			frame := client.take()
			if len(frame) == 0 {
				continue
			}
			writeCtx, writeCancel := context.WithTimeout(readCtx, spectrumWSWriteLimit)
			err := conn.Write(writeCtx, websocket.MessageBinary, frame)
			writeCancel()
			if err != nil {
				return
			}
		}
	}
}

func (s *PlayerService) lastSpectrumFrameCopy() []float64 {
	s.spectrumMu.Lock()
	defer s.spectrumMu.Unlock()
	if s.spectrumLastSilent || len(s.spectrumLast) == 0 {
		return nil
	}
	out := make([]float64, len(s.spectrumLast))
	copy(out, s.spectrumLast)
	return out
}

// broadcastSpectrumWS encodes bands once and fans the binary frame out to
// connected WebSocket subscribers. It reports false when no subscriber is
// connected so the caller can fall back to Wails' event bridge.
func (s *PlayerService) broadcastSpectrumWS(bands []float64) bool {
	s.spectrumWS.mu.Lock()
	if len(s.spectrumWS.clients) == 0 {
		s.spectrumWS.mu.Unlock()
		return false
	}

	s.spectrumWS.encodeMu.Lock()
	s.spectrumWS.encodeBuf = encodeSpectrumBinary(bands, s.spectrumWS.encodeBuf)
	frame := s.spectrumWS.encodeBuf
	for client := range s.spectrumWS.clients {
		client.queue(frame)
	}
	s.spectrumWS.encodeMu.Unlock()
	s.spectrumWS.mu.Unlock()
	return true
}

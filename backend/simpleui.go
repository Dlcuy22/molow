package backend

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	simpleUIStatePath    = "/simple/state"
	simpleUIEventsPath   = "/simple/events"
	simpleUIControlPath  = "/simple/control"
	simpleUIArtPrefix    = "/simple/art/"
	simpleUIWriteTimeout = 2 * time.Second
)

type simpleUIState struct {
	mu      sync.Mutex
	srv     *http.Server
	ctx     context.Context
	cancel  context.CancelFunc
	baseURL string
	token   string
	clients map[*simpleUIClient]struct{}
	wg      sync.WaitGroup

	proc *os.Process
}

type simpleUIClient struct {
	mu      sync.Mutex
	pending [][]byte
	notify  chan struct{}
}

type simpleUIEvent struct {
	Type     string    `json:"type"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

type simpleUIControlRequest struct {
	Action     string  `json:"action"`
	Index      int     `json:"index,omitempty"`
	PositionMs int64   `json:"positionMs,omitempty"`
	Volume     float64 `json:"volume,omitempty"`
	Shuffled   bool    `json:"shuffled,omitempty"`
	Repeat     string  `json:"repeat,omitempty"`
}

func newSimpleUIClient() *simpleUIClient {
	return &simpleUIClient{
		notify: make(chan struct{}, 1),
	}
}

func (c *simpleUIClient) pushState(payload []byte) {
	c.mu.Lock()
	// Coalesce stale snapshots if the consumer lags behind the 4 Hz pump while
	// keeping non-state control messages (e.g. focus) intact.
	kept := c.pending[:0]
	for _, msg := range c.pending {
		if !strings.Contains(string(msg), `"type":"state"`) {
			kept = append(kept, msg)
		}
	}
	c.pending = append(kept, payload)
	c.mu.Unlock()

	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *simpleUIClient) pushMessage(payload []byte) {
	c.mu.Lock()
	c.pending = append(c.pending, payload)
	c.mu.Unlock()

	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *simpleUIClient) takeAll() [][]byte {
	c.mu.Lock()
	if len(c.pending) == 0 {
		c.mu.Unlock()
		return nil
	}
	out := c.pending
	c.pending = nil
	c.mu.Unlock()
	return out
}

func simpleUIBinaryName() string {
	if runtime.GOOS == "windows" {
		return "molow-simple.exe"
	}
	return "molow-simple"
}

func resolveSimpleUIBinary() (string, error) {
	name := simpleUIBinaryName()
	var candidates []string
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name))
	}
	candidates = append(candidates, filepath.Join("bin", name))

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("simple UI binary %q not found next to executable or in bin/", name)
}

func (s *PlayerService) ensureSimpleUIServer() (string, string, error) {
	s.simpleUI.mu.Lock()
	if s.simpleUI.srv != nil {
		url, token := s.simpleUI.baseURL, s.simpleUI.token
		s.simpleUI.mu.Unlock()
		return url, token, nil
	}
	s.simpleUI.mu.Unlock()

	rawToken := make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		return "", "", fmt.Errorf("simple ui token: %w", err)
	}
	token := hex.EncodeToString(rawToken)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", fmt.Errorf("simple ui listen: %w", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return "", "", errors.New("simple ui listen: non-TCP address")
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", addr.Port)

	ctx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler: s.simpleUIHandler(token),
	}

	s.simpleUI.mu.Lock()
	if s.simpleUI.srv != nil {
		existingURL, existingToken := s.simpleUI.baseURL, s.simpleUI.token
		s.simpleUI.mu.Unlock()
		cancel()
		_ = ln.Close()
		return existingURL, existingToken, nil
	}
	s.simpleUI.srv = srv
	s.simpleUI.ctx = ctx
	s.simpleUI.cancel = cancel
	s.simpleUI.baseURL = baseURL
	s.simpleUI.token = token
	if s.simpleUI.clients == nil {
		s.simpleUI.clients = make(map[*simpleUIClient]struct{})
	}
	s.simpleUI.wg.Add(1)
	s.simpleUI.mu.Unlock()

	go func() {
		defer s.simpleUI.wg.Done()
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger().Warn("simple ui server stopped", "error", err)
		}
	}()

	s.logger().Debug("simple ui: listening", "url", baseURL)
	return baseURL, token, nil
}

func (s *PlayerService) simpleUIHandler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(simpleUIStatePath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Snapshot())
	})
	mux.HandleFunc(simpleUIEventsPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		s.serveSimpleUIEvents(w, r)
	})
	mux.HandleFunc(simpleUIControlPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		s.serveSimpleUIControl(w, r)
	})
	mux.HandleFunc(simpleUIArtPrefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		r2 := r.Clone(r.Context())
		u := *r.URL
		u.Path = artRoutePrefix + strings.TrimPrefix(r.URL.Path, simpleUIArtPrefix)
		r2.URL = &u
		s.serveArtwork(w, r2)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validSimpleUIToken(token, r) {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func validSimpleUIToken(expected string, r *http.Request) bool {
	if expected == "" {
		return false
	}
	got := r.URL.Query().Get("token")
	if got == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			got = strings.TrimPrefix(auth, "Bearer ")
		}
	}
	return len(got) == len(expected) && subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

func (s *PlayerService) serveSimpleUIEvents(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()

	s.simpleUI.mu.Lock()
	baseCtx := s.simpleUI.ctx
	if baseCtx == nil || s.simpleUI.clients == nil {
		s.simpleUI.mu.Unlock()
		_ = conn.Close(websocket.StatusGoingAway, "shutting down")
		return
	}
	client := newSimpleUIClient()
	s.simpleUI.clients[client] = struct{}{}
	s.simpleUI.mu.Unlock()

	defer func() {
		s.simpleUI.mu.Lock()
		delete(s.simpleUI.clients, client)
		s.simpleUI.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()

	snap := s.Snapshot()
	if initial, err := json.Marshal(simpleUIEvent{Type: "state", Snapshot: &snap}); err == nil {
		client.pushState(initial)
	}

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusGoingAway, "shutting down")
			return
		case <-client.notify:
			for _, msg := range client.takeAll() {
				wctx, wcancel := context.WithTimeout(ctx, simpleUIWriteTimeout)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					return
				}
			}
		}
	}
}

func (s *PlayerService) serveSimpleUIControl(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var req simpleUIControlRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	if err := s.applySimpleUIControl(req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *PlayerService) applySimpleUIControl(req simpleUIControlRequest) error {
	switch req.Action {
	case "toggle-pause":
		return s.TogglePause()
	case "next":
		return s.Next()
	case "prev":
		return s.Prev()
	case "play-index":
		return s.PlayIndex(req.Index)
	case "seek":
		return s.SeekTo(req.PositionMs)
	case "set-volume":
		return s.SetVolume(req.Volume)
	case "set-shuffle":
		return s.SetShuffle(req.Shuffled)
	case "set-repeat":
		return s.SetRepeat(req.Repeat)
	case "open-main":
		s.returnToMainUI()
		return nil
	default:
		return fmt.Errorf("unknown action %q", req.Action)
	}
}

func (s *PlayerService) returnToMainUI() {
	if app := application.Get(); app != nil {
		application.InvokeAsync(func() {
			showOrCreateMainWindow(app, s)
		})
	}
}

func (s *PlayerService) syncSimpleUI(snap Snapshot) {
	s.simpleUI.mu.Lock()
	if len(s.simpleUI.clients) == 0 {
		s.simpleUI.mu.Unlock()
		return
	}
	clients := make([]*simpleUIClient, 0, len(s.simpleUI.clients))
	for c := range s.simpleUI.clients {
		clients = append(clients, c)
	}
	s.simpleUI.mu.Unlock()

	payload, err := json.Marshal(simpleUIEvent{Type: "state", Snapshot: &snap})
	if err != nil {
		return
	}
	for _, c := range clients {
		c.pushState(payload)
	}
}

func (s *PlayerService) focusSimpleUI() bool {
	s.simpleUI.mu.Lock()
	running := s.simpleUI.proc != nil
	clients := make([]*simpleUIClient, 0, len(s.simpleUI.clients))
	for c := range s.simpleUI.clients {
		clients = append(clients, c)
	}
	s.simpleUI.mu.Unlock()
	if !running {
		return false
	}
	if payload, err := json.Marshal(simpleUIEvent{Type: "focus"}); err == nil {
		for _, c := range clients {
			c.pushMessage(payload)
		}
	}
	return true
}

// SimpleUISupported reports whether the standalone Simple UI subprocess is
// supported on the current OS.
func (s *PlayerService) SimpleUISupported() bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "linux"
}

// OpenSimpleUI spawns the lightweight player subprocess over a local
// authenticated HTTP/WebSocket bridge and closes the main WebView window.
func (s *PlayerService) OpenSimpleUI() error {
	if !s.SimpleUISupported() {
		return errors.New("simple UI is only available on Windows and Linux")
	}
	baseURL, token, err := s.ensureSimpleUIServer()
	if err != nil {
		return err
	}

	if !s.focusSimpleUI() {
		binPath, err := resolveSimpleUIBinary()
		if err != nil {
			return err
		}
		cmd := exec.Command(binPath)
		cmd.Env = append(
			os.Environ(),
			"MOLOW_SIMPLE_URL="+baseURL,
			"MOLOW_SIMPLE_TOKEN="+token,
		)
		stderr, _ := cmd.StderrPipe()
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("launch simple ui: %w", err)
		}
		proc := cmd.Process
		s.simpleUI.mu.Lock()
		s.simpleUI.proc = proc
		s.simpleUI.mu.Unlock()

		go func() {
			if stderr != nil {
				sc := bufio.NewScanner(stderr)
				for sc.Scan() {
					s.logger().Info(sc.Text())
				}
			}
			_ = cmd.Wait()
			s.simpleUI.mu.Lock()
			if s.simpleUI.proc == proc {
				s.simpleUI.proc = nil
			}
			s.simpleUI.mu.Unlock()
		}()
	}

	if app := application.Get(); app != nil {
		application.InvokeAsync(func() {
			if w, ok := app.Window.GetByName(mainWindowName); ok {
				w.Close()
			}
		})
	}
	return nil
}

func (s *PlayerService) stopSimpleUI() {
	s.simpleUI.mu.Lock()
	srv := s.simpleUI.srv
	cancel := s.simpleUI.cancel
	proc := s.simpleUI.proc
	s.simpleUI.srv = nil
	s.simpleUI.ctx = nil
	s.simpleUI.cancel = nil
	s.simpleUI.baseURL = ""
	s.simpleUI.token = ""
	s.simpleUI.clients = nil
	s.simpleUI.proc = nil
	s.simpleUI.mu.Unlock()

	if proc != nil {
		_ = proc.Kill()
	}
	if cancel != nil {
		cancel()
	}
	if srv != nil {
		ctx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		shutCancel()
	}
	s.simpleUI.wg.Wait()
}

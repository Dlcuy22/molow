//go:build linux && !server

package backend

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type videoHTTPProxy struct {
	mu      sync.Mutex
	srv     *http.Server
	baseURL string
}

// startVideoHTTPProxy serves /video/ over loopback HTTP on Linux desktop
// builds because WebKitGTK's GStreamer media pipeline rejects custom wails://
// URI schemes in isProtocolAllowed and lacks a GstURIHandler for them.
func (s *PlayerService) startVideoHTTPProxy() {
	s.videoProxy.mu.Lock()
	defer s.videoProxy.mu.Unlock()
	if s.videoProxy.srv != nil {
		return
	}

	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		s.logger().Warn("video: loopback token failed", "error", err)
		return
	}
	token := hex.EncodeToString(tokenBytes[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.logger().Warn("video: loopback listen failed", "error", err)
		return
	}

	srv := &http.Server{
		Handler:           s.newVideoLoopbackHandler(token),
		ReadHeaderTimeout: 5 * time.Second,
	}
	s.videoProxy.srv = srv
	s.videoProxy.baseURL = fmt.Sprintf("http://%s/%s", ln.Addr().String(), token)
	s.logger().Debug("video: loopback proxy listening", "addr", ln.Addr().String())

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.logger().Warn("video: loopback proxy stopped", "error", err)
		}
	}()
}

func (s *PlayerService) stopVideoHTTPProxy() {
	s.videoProxy.mu.Lock()
	srv := s.videoProxy.srv
	s.videoProxy.srv = nil
	s.videoProxy.baseURL = ""
	s.videoProxy.mu.Unlock()

	if srv != nil {
		_ = srv.Close()
	}
}

func (s *PlayerService) videoProxyBaseURL() string {
	s.videoProxy.mu.Lock()
	defer s.videoProxy.mu.Unlock()
	return s.videoProxy.baseURL
}

func (s *PlayerService) newVideoLoopbackHandler(token string) http.Handler {
	tokenPrefix := "/" + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/") {
			http.NotFound(w, r)
			return
		}
		trimmed := strings.TrimPrefix(path, "/")
		seg, rest, hasSlash := strings.Cut(trimmed, "/")
		if !hasSlash || subtle.ConstantTimeCompare([]byte(seg), []byte(token)) != 1 {
			http.NotFound(w, r)
			return
		}
		videoPath := "/" + rest
		if !strings.HasPrefix(videoPath, videoRoutePrefix) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		req := r.Clone(r.Context())
		req.URL.Path = strings.TrimPrefix(path, tokenPrefix)
		if req.URL.RawPath != "" {
			req.URL.RawPath = strings.TrimPrefix(req.URL.RawPath, tokenPrefix)
		}
		s.serveVideoWithCap(w, req, false)
	})
}

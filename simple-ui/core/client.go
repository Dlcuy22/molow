package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// QueueRow describes a single track entry from the backend snapshot.
type QueueRow struct {
	Index   int    `json:"index"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Album   string `json:"album"`
	CoverID string `json:"coverId"`
	Active  bool   `json:"active"`
}

// Snapshot mirrors the player state payload pushed by the backend.
type Snapshot struct {
	State      string     `json:"state"`
	Path       string     `json:"path"`
	Title      string     `json:"title"`
	Artist     string     `json:"artist"`
	Album      string     `json:"album"`
	CoverID    string     `json:"coverId"`
	Position   int64      `json:"position"`
	Duration   int64      `json:"duration"`
	Volume     float64    `json:"volume"`
	Shuffled   bool       `json:"shuffled"`
	Repeat     string     `json:"repeat"`
	QueueIndex int        `json:"queueIndex"`
	Queue      []QueueRow `json:"queue"`
}

type simpleEvent struct {
	Type     string    `json:"type"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// ControlRequest encodes a playback, seek, volume, or window command for the backend.
type ControlRequest struct {
	Action     string  `json:"action"`
	Index      int     `json:"index,omitempty"`
	PositionMs int64   `json:"positionMs,omitempty"`
	Volume     float64 `json:"volume,omitempty"`
	Shuffled   bool    `json:"shuffled,omitempty"`
	Repeat     string  `json:"repeat,omitempty"`
}

// BackendClient speaks the authenticated Simple UI HTTP/WebSocket protocol.
type BackendClient struct {
	baseURL string
	token   string
	http    *http.Client

	mu       sync.Mutex
	coverID  string
	coverReq string

	volMu      sync.Mutex
	volPending float64
	volHas     bool
	volSending bool
}

// NewBackendClient constructs an authenticated loopback client for baseURL.
func NewBackendClient(baseURL, token string) *BackendClient {
	return &BackendClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 4 * time.Second},
	}
}

// RunEvents connects to the event stream and dispatches snapshots and focus requests
// until ctx cancels, auth fails, or reconnect retries are exhausted.
func (c *BackendClient) RunEvents(ctx context.Context, onState func(Snapshot), onFocus func(), onDisconnect func()) {
	defer onDisconnect()

	if snap, err := c.fetchState(ctx); err == nil {
		onState(snap)
	}

	failures := 0
	for {
		if ctx.Err() != nil {
			return
		}
		err := c.readStream(ctx, onState, onFocus)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errUnauthorized) {
			return
		}
		failures++
		if failures >= 6 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(350 * time.Millisecond):
		}
	}
}

var errUnauthorized = errors.New("unauthorized")

func (c *BackendClient) readStream(ctx context.Context, onState func(Snapshot), onFocus func()) error {
	wsURL := "ws" + strings.TrimPrefix(c.baseURL, "http") + "/simple/events?token=" + url.QueryEscape(c.token)
	conn, resp, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return errUnauthorized
		}
		return err
	}
	defer conn.CloseNow()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var ev simpleEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "state":
			if ev.Snapshot != nil {
				onState(*ev.Snapshot)
			}
		case "focus":
			onFocus()
		}
	}
}

func (c *BackendClient) fetchState(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/simple/state", nil)
	if err != nil {
		return Snapshot{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	var snap Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// SendControl posts a single control request asynchronously.
func (c *BackendClient) SendControl(reqBody ControlRequest) {
	c.SendControlThen(reqBody, nil)
}

// SendControlThen posts reqBody asynchronously and calls onDone after completion.
func (c *BackendClient) SendControlThen(reqBody ControlRequest, onDone func()) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		if onDone != nil {
			onDone()
		}
		return
	}
	go func() {
		c.postControl(payload)
		if onDone != nil {
			onDone()
		}
	}()
}

// SendVolume coalesces rapid slider drag updates so only the latest volume is
// sent in flight without spawning a goroutine per mouse-move pixel.
func (c *BackendClient) SendVolume(v float64) {
	c.volMu.Lock()
	c.volPending = v
	c.volHas = true
	if c.volSending {
		c.volMu.Unlock()
		return
	}
	c.volSending = true
	c.volMu.Unlock()

	go func() {
		for {
			c.volMu.Lock()
			if !c.volHas {
				c.volSending = false
				c.volMu.Unlock()
				return
			}
			next := c.volPending
			c.volHas = false
			c.volMu.Unlock()

			if payload, err := json.Marshal(ControlRequest{Action: "set-volume", Volume: next}); err == nil {
				c.postControl(payload)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}()
}

func (c *BackendClient) postControl(payload []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/simple/control", bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// RequestCover fetches and decodes cover artwork if id is not already cached or in flight.
func (c *BackendClient) RequestCover(id, trackPath string, onLoaded func(string, image.Image)) {
	if id == "" {
		return
	}

	c.mu.Lock()
	if c.coverID == id || c.coverReq == id {
		c.mu.Unlock()
		return
	}
	c.coverReq = id
	c.mu.Unlock()

	go func() {
		artURL := c.baseURL + "/simple/art/" + url.PathEscape(id) + "?s=384"
		if trackPath != "" {
			artURL += "&path=" + url.QueryEscape(trackPath)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, artURL, nil)
		if err != nil {
			c.clearPendingCover(id)
			return
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		resp, err := c.http.Do(req)
		if err != nil {
			c.clearPendingCover(id)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			c.clearPendingCover(id)
			return
		}
		img, _, err := image.Decode(resp.Body)
		if err != nil {
			c.clearPendingCover(id)
			return
		}
		c.mu.Lock()
		if c.coverReq == id {
			c.coverReq = ""
		}
		c.coverID = id
		c.mu.Unlock()
		onLoaded(id, img)
	}()
}

func (c *BackendClient) clearPendingCover(id string) {
	c.mu.Lock()
	if c.coverReq == id {
		c.coverReq = ""
	}
	c.mu.Unlock()
}

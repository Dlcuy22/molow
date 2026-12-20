package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dlcuy22/molow/internal/artwork"
)

func TestSimpleUISupportedPlatforms(t *testing.T) {
	svc := newPlayerService()
	want := runtime.GOOS == "windows" || runtime.GOOS == "linux"
	if got := svc.SimpleUISupported(); got != want {
		t.Fatalf("SimpleUISupported() = %v, want %v on %s", got, want, runtime.GOOS)
	}
	if !want {
		if err := svc.OpenSimpleUI(); err == nil {
			t.Fatal("expected OpenSimpleUI error on unsupported platform")
		}
	}
}

func TestSimpleUIAuthAndEndpoints(t *testing.T) {
	svc := newPlayerService()
	svc.player = newFakePlayer()
	svc.art = &artwork.Store{}
	t.Cleanup(svc.stopSimpleUI)

	url, token, err := svc.ensureSimpleUIServer()
	if err != nil {
		t.Fatalf("ensureSimpleUIServer: %v", err)
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("unexpected loopback url %q", url)
	}

	resp, err := http.Get(url + simpleUIStatePath)
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	wsURL := "ws" + strings.TrimPrefix(url, "http") + simpleUIEventsPath + "?token=" + token
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.CloseNow()

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("initial ws read: %v", err)
	}
	var initial simpleUIEvent
	if err := json.Unmarshal(data, &initial); err != nil {
		t.Fatalf("unmarshal initial event: %v", err)
	}
	if initial.Type != "state" || initial.Snapshot == nil {
		t.Fatalf("unexpected initial event %+v", initial)
	}

	svc.syncSimpleUI(Snapshot{State: "playing", Title: "Song A"})
	_, data2, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("pushed ws read: %v", err)
	}
	var pushed simpleUIEvent
	if err := json.Unmarshal(data2, &pushed); err != nil {
		t.Fatalf("unmarshal pushed event: %v", err)
	}
	if pushed.Snapshot == nil || pushed.Snapshot.Title != "Song A" {
		t.Fatalf("expected Song A push, got %+v", pushed)
	}
}

func TestSimpleUIControlRejectsUnknownAction(t *testing.T) {
	svc := newPlayerService()
	svc.player = newFakePlayer()
	handler := svc.simpleUIHandler("secret")

	req := httptest.NewRequest(http.MethodPost, simpleUIControlPath, bytes.NewBufferString(`{"action":"bogus"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown action, got %d", rec.Code)
	}

	okReq := httptest.NewRequest(http.MethodPost, simpleUIControlPath, bytes.NewBufferString(`{"action":"open-main"}`))
	okReq.Header.Set("Authorization", "Bearer secret")
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)

	if okRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on open-main action, got %d", okRec.Code)
	}
}

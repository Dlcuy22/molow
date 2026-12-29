package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

func writePendingFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateAssetMatcherPicksAppBinary(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "molow-windows-amd64-0.7.0-dev.9-installer.exe"},
		{Name: "molow-simple-windows-amd64-0.7.0-dev.9.exe"},
		{Name: "molow-linux-amd64-0.7.0-dev.9.AppImage"},
		{Name: "molow-linux-amd64-0.7.0-dev.9.deb"},
		{Name: "molow-0.7.0-dev.9-x86_64.rpm"},
		{Name: "SHA256SUMS"},
		{Name: "molow-windows-amd64-0.7.0-dev.9.exe"},
		{Name: "molow-linux-amd64-0.7.0-dev.9"},
	}

	win := updateAssetMatcher(updater.CheckRequest{Platform: "windows", Arch: "amd64"}, assets)
	if win < 0 || assets[win].Name != "molow-windows-amd64-0.7.0-dev.9.exe" {
		t.Fatalf("windows pick = %d, want the plain app exe", win)
	}
	lin := updateAssetMatcher(updater.CheckRequest{Platform: "linux", Arch: "amd64"}, assets)
	if lin < 0 || assets[lin].Name != "molow-linux-amd64-0.7.0-dev.9" {
		t.Fatalf("linux pick = %d, want the linux binary", lin)
	}
	if got := updateAssetMatcher(updater.CheckRequest{Platform: "darwin", Arch: "arm64"}, assets); got != -1 {
		t.Fatalf("darwin pick = %d, want -1 (no darwin asset)", got)
	}
}

func TestUpdateAssetMatcherForMethodLinuxPackages(t *testing.T) {
	assets := []github.ReleaseAsset{
		{Name: "molow-linux-amd64-0.10.0-dev.70"},
		{Name: "molow-0.10.0-dev.70-amd64.deb"},
		{Name: "molow-0.10.0-dev.70-arm64.deb"},
		{Name: "molow-0.10.0-dev.70-x86_64.rpm"},
		{Name: "molow-0.10.0-dev.70-aarch64.rpm"},
		{Name: "molow-0.10.0-dev.70-x86_64.pkg.tar.zst"},
		{Name: "molow-0.10.0-dev.70-x86_64.AppImage"},
		{Name: "SHA256SUMS"},
	}

	cases := []struct {
		method string
		arch   string
		want   string
	}{
		{method: "deb", arch: "amd64", want: "molow-0.10.0-dev.70-amd64.deb"},
		{method: "deb", arch: "arm64", want: "molow-0.10.0-dev.70-arm64.deb"},
		{method: "rpm", arch: "amd64", want: "molow-0.10.0-dev.70-x86_64.rpm"},
		{method: "rpm", arch: "arm64", want: "molow-0.10.0-dev.70-aarch64.rpm"},
		{method: "arch", arch: "amd64", want: "molow-0.10.0-dev.70-x86_64.pkg.tar.zst"},
		{method: "", arch: "amd64", want: "molow-linux-amd64-0.10.0-dev.70"},
	}

	for _, tc := range cases {
		idx := updateAssetMatcherForMethod(tc.method, updater.CheckRequest{Platform: "linux", Arch: tc.arch}, assets)
		if idx < 0 || assets[idx].Name != tc.want {
			t.Fatalf("method=%q arch=%q picked idx=%d (%v), want %q", tc.method, tc.arch, idx, assets, tc.want)
		}
	}

	if got := updateAssetMatcherForMethod("arch", updater.CheckRequest{Platform: "linux", Arch: "arm64"}, assets); got != -1 {
		t.Fatalf("missing arm64 pkg.tar.zst picked %d, want -1", got)
	}
}

func TestApplyPendingSimpleUpdateReplacesSibling(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	pending := target + ".pending"
	writePendingFile(t, pending, "new-binary")
	sum := sha256.Sum256([]byte("new-binary"))
	writePendingFile(t, pending+".sha256", hex.EncodeToString(sum[:])+"\n")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "new-binary" {
		t.Fatalf("sibling = %q, %v; want new-binary", got, err)
	}
	for _, leftover := range []string{pending, pending + ".sha256", target + ".update-tmp", target + ".old-update"} {
		if _, err := os.Stat(leftover); !os.IsNotExist(err) {
			t.Fatalf("leftover %s should be gone", leftover)
		}
	}
}

func TestApplyPendingSimpleUpdateBadDigestKeepsSibling(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	pending := target + ".pending"
	writePendingFile(t, pending, "tampered")
	writePendingFile(t, pending+".sha256", "00\n")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "old" {
		t.Fatalf("sibling = %q, %v; want untouched old", got, err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("bad pending download should be discarded")
	}
}

func TestApplyPendingSimpleUpdateNoPendingIsNoop(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "molow-simple.exe")
	writePendingFile(t, target, "old")

	applyPendingSimpleAt(target)

	got, err := os.ReadFile(target)
	if err != nil || string(got) != "old" {
		t.Fatalf("sibling = %q, %v; want untouched old", got, err)
	}
}

func TestCheckForUpdatesDefaultsOnForOldSettings(t *testing.T) {
	s := normalizeAppSettings(AppSettings{}, rawFieldPresence([]byte(`{}`)))
	if !s.General.CheckForUpdates {
		t.Fatal("missing checkForUpdates should default on")
	}
	s = normalizeAppSettings(AppSettings{}, rawFieldPresence([]byte(`{"general":{"checkForUpdates":false}}`)))
	if s.General.CheckForUpdates {
		t.Fatal("explicit false should stay off")
	}
}

func TestLinuxStagedPackageStatusAndDiscard(t *testing.T) {
	pkg := filepath.Join(t.TempDir(), "molow-update.rpm")
	writePendingFile(t, pkg, "rpm-bytes")

	s := &PlayerService{
		updater: &appUpdater{
			installMethod: "rpm",
			release:       &updater.Release{Version: "0.10.0-dev.72"},
			stagedPkgPath: pkg,
			stagedVersion: "0.10.0-dev.72",
		},
	}

	if got := s.updateStatus().State; got != string(updater.StateReady) {
		t.Fatalf("state = %q, want %q", got, updater.StateReady)
	}

	s.discardStagedPackage()
	if _, err := os.Stat(pkg); !os.IsNotExist(err) {
		t.Fatalf("expected discardStagedPackage to remove %s", pkg)
	}
	if got := s.updateStatus().State; got != "" {
		t.Fatalf("state after discard = %q, want empty", got)
	}
}

type testUpdaterHost struct {
	svc *PlayerService
}

func (h *testUpdaterHost) Emit(name string, data ...any) bool {
	if h.svc == nil || len(data) == 0 {
		return true
	}
	switch name {
	case updater.EventDownloadProgress:
		if p, ok := data[0].(updater.Progress); ok {
			h.svc.handleUpdaterProgress(p)
		}
	case updater.EventError:
		if info, ok := data[0].(updater.ErrorInfo); ok {
			h.svc.handleUpdaterError(info)
		}
	}
	return true
}

func (h *testUpdaterHost) OnEvent(string, func(any)) func() { return func() {} }
func (h *testUpdaterHost) OpenWindow(updater.WindowOptions) updater.WindowHandle {
	return nil
}
func (h *testUpdaterHost) Quit() {}

type mockAssetFault string

const (
	faultNone       mockAssetFault = ""
	faultTimeout    mockAssetFault = "timeout"
	faultDisconnect mockAssetFault = "disconnect"
)

type mockUpdateServer struct {
	srv         *httptest.Server
	version     string
	mainAsset   string
	simpleAsset string
	debAsset    string

	mu          sync.Mutex
	mainFault   mockAssetFault
	simpleFault mockAssetFault
	debFault    mockAssetFault
	mainHits    atomic.Int32
	simpleHits  atomic.Int32
}

func newMockUpdateServer(t *testing.T, version string) *mockUpdateServer {
	t.Helper()
	m := &mockUpdateServer{
		version:     version,
		simpleAsset: "molow-simple-windows-amd64-" + version + ".exe",
		debAsset:    "molow-" + version + "-" + runtime.GOARCH + ".deb",
	}
	if runtime.GOOS == "windows" {
		m.mainAsset = "molow-windows-" + runtime.GOARCH + "-" + version + ".exe"
	} else {
		m.mainAsset = "molow-linux-" + runtime.GOARCH + "-" + version
	}

	mainBytes := []byte("fake-main-binary-" + version)
	simpleBytes := []byte("fake-simple-binary-" + version)
	debBytes := []byte("fake-deb-package-" + version)
	sumHex := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	sumsBody := fmt.Sprintf(
		"%s  %s\n%s  %s\n%s  %s\n",
		sumHex(mainBytes), m.mainAsset,
		sumHex(simpleBytes), m.simpleAsset,
		sumHex(debBytes), m.debAsset,
	)

	var srvURL string
	mux := http.NewServeMux()
	writeRelease := func(w http.ResponseWriter) {
		assets := []map[string]any{
			{"name": m.mainAsset, "size": len(mainBytes), "url": srvURL + "/dl/" + m.mainAsset, "browser_download_url": srvURL + "/dl/" + m.mainAsset},
			{"name": m.simpleAsset, "size": len(simpleBytes), "url": srvURL + "/dl/" + m.simpleAsset, "browser_download_url": srvURL + "/dl/" + m.simpleAsset},
			{"name": m.debAsset, "size": len(debBytes), "url": srvURL + "/dl/" + m.debAsset, "browser_download_url": srvURL + "/dl/" + m.debAsset},
			{"name": "SHA256SUMS", "size": len(sumsBody), "url": srvURL + "/dl/SHA256SUMS", "browser_download_url": srvURL + "/dl/SHA256SUMS"},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v" + version,
			"name":     "Nightly " + version,
			"assets":   assets,
		})
	}
	mux.HandleFunc("/repos/"+updateRepo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		writeRelease(w)
	})
	mux.HandleFunc("/repos/"+updateRepo+"/releases/tags/v"+version, func(w http.ResponseWriter, r *http.Request) {
		writeRelease(w)
	})
	mux.HandleFunc("/dl/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sumsBody))
	})
	serveAsset := func(w http.ResponseWriter, r *http.Request, body []byte, fault mockAssetFault) {
		switch fault {
		case faultTimeout:
			w.Header().Set("Content-Length", strconv.Itoa(len(body)+1024))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body[:min(4, len(body))])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		case faultDisconnect:
			w.Header().Set("Content-Length", strconv.Itoa(len(body)+4096))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body[:min(4, len(body))])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body)
		}
	}
	mux.HandleFunc("/dl/"+m.mainAsset, func(w http.ResponseWriter, r *http.Request) {
		m.mainHits.Add(1)
		m.mu.Lock()
		fault := m.mainFault
		m.mu.Unlock()
		serveAsset(w, r, mainBytes, fault)
	})
	mux.HandleFunc("/dl/"+m.simpleAsset, func(w http.ResponseWriter, r *http.Request) {
		m.simpleHits.Add(1)
		m.mu.Lock()
		fault := m.simpleFault
		m.mu.Unlock()
		serveAsset(w, r, simpleBytes, fault)
	})
	mux.HandleFunc("/dl/"+m.debAsset, func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		fault := m.debFault
		m.mu.Unlock()
		serveAsset(w, r, debBytes, fault)
	})

	m.srv = httptest.NewServer(mux)
	srvURL = m.srv.URL
	t.Cleanup(m.srv.Close)
	return m
}

func newUpdateIntegrationService(t *testing.T, srvURL, installMethod string, downloadTimeout time.Duration) (*PlayerService, *updater.Updater, *[]ActivityEvent, *sync.Mutex) {
	t.Helper()
	isolateConfig(t)

	svc := newPlayerService()
	var eventsMu sync.Mutex
	var events []ActivityEvent
	svc.emitHook = func(name string, data any) {
		if name != eventActivity {
			return
		}
		if ev, ok := data.(ActivityEvent); ok {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		}
	}

	u := updater.New(&testUpdaterHost{svc: svc})
	gh, err := github.New(githubUpdateConfig(srvURL, installMethod))
	if err != nil {
		t.Fatalf("github.New: %v", err)
	}
	if err := u.Init(updater.Config{
		CurrentVersion: "0.10.0",
		Providers:      []updater.Provider{gh},
		Window:         updater.WindowNone,
	}); err != nil {
		t.Fatalf("u.Init: %v", err)
	}
	t.Cleanup(func() {
		if p := u.DownloadedPath(); p != "" {
			_ = os.Remove(p)
		}
	})

	svc.updater = &appUpdater{
		backend:          u,
		apiBaseURL:       srvURL,
		downloadTimeout:  downloadTimeout,
		simpleTargetPath: filepath.Join(t.TempDir(), "molow-simple.exe"),
		installMethod:    installMethod,
	}
	return svc, u, &events, &eventsMu
}

func hasUpdateActivityState(mu *sync.Mutex, events *[]ActivityEvent, wantState string) bool {
	mu.Lock()
	defer mu.Unlock()
	for _, ev := range *events {
		if ev.ID == updateActivityID && ev.State == wantState {
			return true
		}
	}
	return false
}

func TestIntegrationUpdateDownloadTimeout(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("platform asset matcher only targets windows/linux")
	}
	srv := newMockUpdateServer(t, "0.99.0-dev.1")
	srv.mu.Lock()
	srv.mainFault = faultTimeout
	srv.mu.Unlock()

	svc, u, events, eventsMu := newUpdateIntegrationService(t, srv.srv.URL, "", 120*time.Millisecond)
	checked := svc.CheckForUpdates()
	if checked.AvailableVersion != "0.99.0-dev.1" || checked.Error != "" {
		t.Fatalf("CheckForUpdates = %+v, want 0.99.0-dev.1 with no error", checked)
	}

	st := svc.InstallAvailableUpdate()
	if st.Error == "" {
		t.Fatalf("expected timeout error in UpdateStatus, got %+v", st)
	}
	if st.State == string(updater.StateReady) || u.State() == updater.StateReady {
		t.Fatalf("timed-out download must not enter ready state: status=%q updater=%q", st.State, u.State())
	}
	if !hasUpdateActivityState(eventsMu, events, "error") {
		t.Fatalf("expected error ActivityEvent, got %+v", *events)
	}
	if err := svc.RestartForUpdate(); err == nil {
		t.Fatal("expected RestartForUpdate to fail after timed-out download")
	}
}

func TestIntegrationUpdateDownloadDisconnectAndRetry(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("platform asset matcher only targets windows/linux")
	}
	srv := newMockUpdateServer(t, "0.99.0-dev.2")
	srv.mu.Lock()
	srv.mainFault = faultDisconnect
	srv.mu.Unlock()

	svc, u, events, eventsMu := newUpdateIntegrationService(t, srv.srv.URL, "", 5*time.Second)
	svc.CheckForUpdates()

	failed := svc.InstallAvailableUpdate()
	if failed.Error == "" {
		t.Fatalf("expected disconnect error in UpdateStatus, got %+v", failed)
	}
	if failed.State == string(updater.StateReady) || u.State() == updater.StateReady {
		t.Fatalf("disconnected download must not enter ready state: status=%q updater=%q", failed.State, u.State())
	}
	if !hasUpdateActivityState(eventsMu, events, "error") {
		t.Fatalf("expected error ActivityEvent after disconnect, got %+v", *events)
	}

	// Recover network and retry.
	srv.mu.Lock()
	srv.mainFault = faultNone
	srv.mu.Unlock()

	recovered := svc.InstallAvailableUpdate()
	if recovered.Error != "" || recovered.State != string(updater.StateReady) {
		t.Fatalf("retry status = %+v, want ready with empty Error", recovered)
	}
	if !hasUpdateActivityState(eventsMu, events, "done") {
		t.Fatalf("expected done ActivityEvent after retry, got %+v", *events)
	}
	if runtime.GOOS == "windows" {
		pending, err := svc.pendingSimpleTarget()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(pending); err != nil {
			t.Fatalf("expected staged Simple UI at %s: %v", pending, err)
		}
	}
}

func TestIntegrationUpdateSimpleUIDisconnectLeavesMainReady(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Simple UI staging runs on Windows only")
	}
	srv := newMockUpdateServer(t, "0.99.0-dev.3")
	srv.mu.Lock()
	srv.simpleFault = faultDisconnect
	srv.mu.Unlock()

	svc, u, events, eventsMu := newUpdateIntegrationService(t, srv.srv.URL, "", 5*time.Second)
	svc.CheckForUpdates()

	first := svc.InstallAvailableUpdate()
	if first.Error == "" {
		t.Fatalf("expected Simple UI disconnect error, got %+v", first)
	}
	if u.State() != updater.StateReady {
		t.Fatalf("main updater state = %q, want %q", u.State(), updater.StateReady)
	}
	if !hasUpdateActivityState(eventsMu, events, "error") {
		t.Fatalf("expected error ActivityEvent for Simple UI disconnect, got %+v", *events)
	}
	pending, _ := svc.pendingSimpleTarget()
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("partial pending file %s should not exist", pending)
	}
	if _, err := os.Stat(pending + ".download"); !os.IsNotExist(err) {
		t.Fatalf("partial download file %s.download should be cleaned up", pending)
	}

	// Retry only re-downloads Simple UI and preserves the already staged main binary.
	srv.mu.Lock()
	srv.simpleFault = faultNone
	srv.mu.Unlock()

	second := svc.InstallAvailableUpdate()
	if second.Error != "" || second.State != string(updater.StateReady) {
		t.Fatalf("second attempt = %+v, want ready without error", second)
	}
	if got := srv.mainHits.Load(); got != 1 {
		t.Fatalf("main asset downloads = %d, want 1 (already staged)", got)
	}
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("expected staged Simple UI at %s: %v", pending, err)
	}
}

func TestIntegrationLinuxPackageDownloadTimeoutAndDisconnect(t *testing.T) {
	srv := newMockUpdateServer(t, "0.99.0-dev.4")
	svc, _, events, eventsMu := newUpdateIntegrationService(t, srv.srv.URL, "deb", 120*time.Millisecond)
	svc.updater.release = &updater.Release{Version: "0.99.0-dev.4", Name: "Nightly 0.99.0-dev.4"}

	// 1. Slow CDN times out.
	srv.mu.Lock()
	srv.debFault = faultTimeout
	srv.mu.Unlock()
	if err := svc.ensureLinuxPackageDownloaded(); err == nil {
		t.Fatal("expected timeout error from ensureLinuxPackageDownloaded")
	}
	if svc.updater.stagedPkgPath != "" {
		t.Fatalf("stagedPkgPath = %q on timeout, want empty", svc.updater.stagedPkgPath)
	}

	// 2. Sudden disconnect fails cleanly.
	srv.mu.Lock()
	srv.debFault = faultDisconnect
	srv.mu.Unlock()
	svc.updater.downloadTimeout = 5 * time.Second
	st := svc.InstallAvailableUpdate()
	if st.Error == "" || st.State == string(updater.StateReady) {
		t.Fatalf("unexpected status on disconnect: %+v", st)
	}
	if !hasUpdateActivityState(eventsMu, events, "error") {
		t.Fatalf("expected error ActivityEvent, got %+v", *events)
	}

	// 3. Network recovery succeeds and stages the .deb file.
	srv.mu.Lock()
	srv.debFault = faultNone
	srv.mu.Unlock()
	okSt := svc.InstallAvailableUpdate()
	if okSt.Error != "" || okSt.State != string(updater.StateReady) {
		t.Fatalf("recovered status = %+v, want ready without error", okSt)
	}
	t.Cleanup(func() { svc.discardStagedPackage() })
	if _, err := os.Stat(svc.updater.stagedPkgPath); err != nil {
		t.Fatalf("expected staged .deb at %s: %v", svc.updater.stagedPkgPath, err)
	}
}

func TestGitHubUpdateConfigDisablesClientTimeout(t *testing.T) {
	cfg := githubUpdateConfig("https://example.invalid", "")
	if cfg.HTTPClient == nil {
		t.Fatal("githubUpdateConfig must set HTTPClient so Wails does not apply its 30s default Client.Timeout")
	}
	if cfg.HTTPClient.Timeout != 0 {
		t.Fatalf("HTTPClient.Timeout = %v, want 0 so slow downloads are bounded by context only", cfg.HTTPClient.Timeout)
	}
	tr, ok := cfg.HTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("HTTPClient.Transport = %T, want *http.Transport", cfg.HTTPClient.Transport)
	}
	if tr.ResponseHeaderTimeout <= 0 {
		t.Fatalf("ResponseHeaderTimeout = %v, want > 0", tr.ResponseHeaderTimeout)
	}
}

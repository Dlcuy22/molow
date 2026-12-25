package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

type devUpdaterHost struct {
	svc *PlayerService
}

func (h *devUpdaterHost) Emit(name string, data ...any) bool {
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

func (h *devUpdaterHost) OnEvent(string, func(any)) func() { return func() {} }
func (h *devUpdaterHost) OpenWindow(updater.WindowOptions) updater.WindowHandle {
	return nil
}
func (h *devUpdaterHost) Quit() {}

func (s *PlayerService) cleanupDevSimulation() {
	if s.updater != nil && s.updater.devCleanup != nil {
		s.updater.devCleanup()
		s.updater.devCleanup = nil
	}
}

// DevSimulateUpdate drives real local update edge cases from the Settings About
// tab during wails3 dev sessions. Production/CI builds (BuildVersion != "")
// reject every call.
func (s *PlayerService) DevSimulateUpdate(scenario string) (UpdateStatus, error) {
	if BuildVersion != "" {
		return s.updateStatus(), fmt.Errorf("dev simulation is only available in dev builds")
	}

	const version = "0.99.0-dev.1"

	switch scenario {
	case "failed-windows":
		return s.setDevFailedPreview("windows", "", version, "simulated download failure: unexpected EOF"), nil
	case "failed-ubuntu":
		return s.setDevFailedPreview("linux", "deb", version, "simulated download failure: unexpected EOF"), nil
	case "failed-fedora":
		return s.setDevFailedPreview("linux", "rpm", version, "simulated download failure: unexpected EOF"), nil
	case "failed-arch":
		return s.setDevFailedPreview("linux", "arch", version, "simulated download failure: unexpected EOF"), nil
	case "update-available", "successful-download", "failed-download", "slow-fail", "slow-timeout":
		return s.runDevDownloadSimulation(scenario, version)
	default:
		return s.updateStatus(), fmt.Errorf("unknown update simulation scenario %q", scenario)
	}
}

func (s *PlayerService) setDevFailedPreview(platform, method, version, errMsg string) UpdateStatus {
	s.cleanupDevSimulation()
	filename := manualUpdateAssetName(platform, runtime.GOARCH, method, version)
	s.updater = &appUpdater{
		platformOverride: platform,
		installMethod:    method,
		devSimulated:     true,
		release: &updater.Release{
			Version: version,
			Name:    "Nightly " + version,
			Artifact: updater.Artifact{
				Filename: filename,
				Platform: platform,
				Arch:     runtime.GOARCH,
			},
		},
		lastErr: errMsg,
	}
	s.emitUpdateProgressTerminal("error", "error", errMsg)

	return s.updateStatus()
}

func (s *PlayerService) runDevDownloadSimulation(scenario, version string) (UpdateStatus, error) {
	s.cleanupDevSimulation()

	assetName := manualUpdateAssetName(runtime.GOOS, runtime.GOARCH, "", version)
	if assetName == "" {
		assetName = "molow-windows-" + runtime.GOARCH + "-" + version + ".exe"
	}
	simpleAsset := "molow-simple-windows-amd64-" + version + ".exe"

	// Declared Content-Length is several MB so progress bars and KB readouts
	// visibly climb before completion or fault.
	mainSize := 2 * 1024 * 1024
	simpleSize := 512 * 1024
	downloadTimeout := 15 * time.Second
	switch scenario {
	case "failed-download", "slow-fail":
		mainSize = 4 * 1024 * 1024
	case "slow-timeout":
		mainSize = 8 * 1024 * 1024
		downloadTimeout = 3 * time.Second
	}

	mainPayload := bytes.Repeat([]byte("M"), mainSize)
	simplePayload := bytes.Repeat([]byte("S"), simpleSize)
	mainSum := sha256.Sum256(mainPayload)
	simpleSum := sha256.Sum256(simplePayload)
	sumsBody := fmt.Sprintf(
		"%s  %s\n%s  %s\n",
		hex.EncodeToString(mainSum[:]), assetName,
		hex.EncodeToString(simpleSum[:]), simpleAsset,
	)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return s.updateStatus(), err
	}
	baseURL := "http://" + ln.Addr().String()

	streamPayload := func(w http.ResponseWriter, r *http.Request, data []byte, chunkSize int, pause time.Duration) bool {
		flusher, _ := w.(http.Flusher)
		for off := 0; off < len(data); off += chunkSize {
			if r.Context().Err() != nil {
				return false
			}
			end := off + chunkSize
			if end > len(data) {
				end = len(data)
			}
			if _, err := w.Write(data[off:end]); err != nil {
				return false
			}
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return false
			case <-time.After(pause):
			}
		}
		return true
	}

	mux := http.NewServeMux()
	writeRelease := func(w http.ResponseWriter) {
		assets := []map[string]any{
			{"name": assetName, "size": mainSize, "url": baseURL + "/dl/" + assetName, "browser_download_url": baseURL + "/dl/" + assetName},
			{"name": simpleAsset, "size": simpleSize, "url": baseURL + "/dl/" + simpleAsset, "browser_download_url": baseURL + "/dl/" + simpleAsset},
			{"name": "SHA256SUMS", "size": len(sumsBody), "url": baseURL + "/dl/SHA256SUMS", "browser_download_url": baseURL + "/dl/SHA256SUMS"},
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
	mux.HandleFunc("/dl/"+simpleAsset, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(simpleSize))
		w.WriteHeader(http.StatusOK)
		streamPayload(w, r, simplePayload, 32*1024, 30*time.Millisecond)
	})
	mux.HandleFunc("/dl/"+assetName, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(mainSize))
		w.WriteHeader(http.StatusOK)

		switch scenario {
		case "update-available", "successful-download":
			streamPayload(w, r, mainPayload, 32*1024, 25*time.Millisecond)
			return
		case "failed-download":
			streamPayload(w, r, mainPayload[:min(len(mainPayload), 6*32*1024)], 32*1024, 40*time.Millisecond)
		case "slow-fail":
			streamPayload(w, r, mainPayload[:min(len(mainPayload), 16*24*1024)], 24*1024, 150*time.Millisecond)
		case "slow-timeout":
			if streamPayload(w, r, mainPayload[:min(len(mainPayload), 4*8*1024)], 8*1024, 350*time.Millisecond) {
				<-r.Context().Done()
			}
			return
		}

		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()

	tmpDir, err := os.MkdirTemp("", "molow-dev-update-*")
	if err != nil {
		_ = srv.Close()
		return s.updateStatus(), err
	}
	cleanup := func() {
		_ = srv.Close()
		_ = os.RemoveAll(tmpDir)
	}

	u := updater.New(&devUpdaterHost{svc: s})
	gh, err := github.New(github.Config{
		Repository:    updateRepo,
		BaseURL:       baseURL,
		ChecksumAsset: "SHA256SUMS",
		AssetMatcher: func(req updater.CheckRequest, assets []github.ReleaseAsset) int {
			return updateAssetMatcherForMethod("", req, assets)
		},
	})
	if err != nil {
		cleanup()
		return s.updateStatus(), err
	}
	if err := u.Init(updater.Config{
		CurrentVersion: EffectiveVersion(),
		Providers:      []updater.Provider{gh},
		Window:         updater.WindowNone,
	}); err != nil {
		cleanup()
		return s.updateStatus(), err
	}

	s.updater = &appUpdater{
		backend:          u,
		apiBaseURL:       baseURL,
		downloadTimeout:  downloadTimeout,
		simpleTargetPath: filepath.Join(tmpDir, "molow-simple.exe"),
		devSimulated:     true,
		devCleanup:       cleanup,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	status := s.checkForUpdate(ctx)
	cancel()

	if scenario == "update-available" {
		// Leave the local server alive so pressing "Update" on the toast or
		// "Download update" in Settings completes the simulated download.
		return status, nil
	}

	result := s.InstallAvailableUpdate()
	if scenario != "successful-download" {
		s.cleanupDevSimulation()
	}

	return result, nil
}

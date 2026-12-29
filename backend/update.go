package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

// eventUpdateAvailable carries the nightly a check found, so the shell can
// prompt without the user opening Settings first.
const eventUpdateAvailable = "molo:update-available"

// eventUpdateProgress streams download bytes, transfer rate, and terminal
// ready/error states to Settings and the floating toast.
const eventUpdateProgress = "molo:update-progress"

// updateRepo is the GitHub repository the nightly channel publishes to.
const updateRepo = "dlcuy22/molow"

const githubAPIBaseURL = "https://api.github.com"

// updateActivityID groups the download progress under one activity card.
const updateActivityID = "app-update"

// updateCheckFreshFor is how long a recorded startup check stays fresh:
// launching repeatedly inside the window does not re-hit the GitHub API.
const updateCheckFreshFor = 12 * time.Hour

// UpdateAvailableInfo is the eventUpdateAvailable payload.
type UpdateAvailableInfo struct {
	Version string `json:"version"`
	Name    string `json:"name"`
}

// UpdateProgressEvent is the eventUpdateProgress payload.
type UpdateProgressEvent struct {
	State         string  `json:"state"`
	Stage         string  `json:"stage,omitempty"`
	Written       int64   `json:"written"`
	Total         int64   `json:"total"`
	BytesPerSec   float64 `json:"bytesPerSec"`
	Version       string  `json:"version,omitempty"`
	InstallMethod string  `json:"installMethod,omitempty"`
	Error         string  `json:"error,omitempty"`
}

// VersionInfo identifies the running build for the About tab.
type VersionInfo struct {
	// Version is the effective version: the full dev version on CI builds,
	// the plain release version otherwise.
	Version string `json:"version"`
	// Commit is the full commit SHA on CI builds, empty for local builds.
	Commit string `json:"commit"`
	// CommitURL links the commit on GitHub; empty when Commit is.
	CommitURL string `json:"commitUrl"`
}

// UpdateStatus is the About tab's snapshot of the updater.
type UpdateStatus struct {
	Enabled          bool      `json:"enabled"`
	Platform         string    `json:"platform,omitempty"`
	Arch             string    `json:"arch,omitempty"`
	InstallMethod    string    `json:"installMethod,omitempty"`
	State            string    `json:"state"`
	CurrentVersion   string    `json:"currentVersion"`
	AvailableVersion string    `json:"availableVersion"`
	AvailableName    string    `json:"availableName"`
	ReleaseURL       string    `json:"releaseUrl,omitempty"`
	AssetName        string    `json:"assetName,omitempty"`
	Error            string    `json:"error,omitempty"`
	LastCheckedAt    time.Time `json:"lastCheckedAt"`
}

// appUpdater caches the check result between checking and installing.
type appUpdater struct {
	backend          *updater.Updater
	apiBaseURL       string
	downloadTimeout  time.Duration
	simpleTargetPath string
	platformOverride string
	devSimulated     bool
	devCleanup       func()
	mu               sync.Mutex
	installMethod    string
	installing       bool
	downloading      bool
	release          *updater.Release
	stagedPkgPath    string
	stagedVersion    string
	lastErr          string
	progressStart    time.Time
	lastEmitAt       time.Time
	lastSampleAt     time.Time
	lastSampleBytes  int64
	bytesPerSec      float64
	lastStage        string
}

// updateAssetMatcher picks the plain app binary out of a nightly release:
// never the installer (humans only), never the standalone Simple UI asset
// (staged separately as a pending update), never the sums file.
func updateAssetMatcher(req updater.CheckRequest, assets []github.ReleaseAsset) int {
	return updateAssetMatcherForMethod("", req, assets)
}

func updateAssetMatcherForMethod(method string, req updater.CheckRequest, assets []github.ReleaseAsset) int {
	for i, a := range assets {
		switch req.Platform {
		case "windows":
			if strings.HasPrefix(a.Name, "molow-windows-") && strings.HasSuffix(a.Name, ".exe") && !strings.Contains(a.Name, "installer") {
				return i
			}
		case "linux":
			if method != "" {
				if matchLinuxPackageAsset(a.Name, req.Arch, method) {
					return i
				}
				continue
			}
			if strings.HasPrefix(a.Name, "molow-linux-") && !isLinuxPackageAsset(a.Name) {
				return i
			}
		}
	}

	return -1
}

func linuxPkgArchLabel(arch string) string {
	switch arch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	default:
		return arch
	}
}

func matchLinuxPackageAsset(name, arch, method string) bool {
	lower := strings.ToLower(name)
	switch method {
	case "rpm":
		return strings.HasSuffix(lower, "-"+linuxPkgArchLabel(arch)+".rpm")
	case "deb":
		return strings.HasSuffix(lower, "-"+arch+".deb")
	case "arch":
		return strings.HasSuffix(lower, "-"+linuxPkgArchLabel(arch)+".pkg.tar.zst")
	default:
		return false
	}
}

func isLinuxPackageAsset(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".deb", ".rpm", ".pkg.tar.zst", ".appimage"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func (s *PlayerService) updaterBackend() *updater.Updater {
	if s.updater != nil && s.updater.backend != nil {
		return s.updater.backend
	}
	if app := application.Get(); app != nil {
		return app.Updater
	}

	return nil
}

func (s *PlayerService) updateAPIBaseURL() string {
	if s.updater != nil && s.updater.apiBaseURL != "" {
		return s.updater.apiBaseURL
	}

	return githubAPIBaseURL
}

func (s *PlayerService) updateDownloadTimeout() time.Duration {
	if s.updater != nil && s.updater.downloadTimeout > 0 {
		return s.updater.downloadTimeout
	}

	return 15 * time.Minute
}

func (s *PlayerService) updateSimpleTimeout() time.Duration {
	if s.updater != nil && s.updater.downloadTimeout > 0 && s.updater.downloadTimeout < 5*time.Minute {
		return s.updater.downloadTimeout
	}

	return 5 * time.Minute
}

func (s *PlayerService) pendingSimpleTarget() (string, error) {
	if s.updater != nil && s.updater.simpleTargetPath != "" {
		return s.updater.simpleTargetPath + ".pending", nil
	}

	return pendingSimplePath()
}

func manualUpdateAssetName(platform, arch, method, version string) string {
	ver := version
	if ver == "" {
		ver = "<version>"
	}
	rpmArch := arch
	switch arch {
	case "amd64":
		rpmArch = "x86_64"
	case "arm64":
		rpmArch = "aarch64"
	}
	switch platform {
	case "windows":
		return "molow-windows-" + arch + "-" + ver + ".exe"
	case "linux":
		switch method {
		case "deb":
			return "molow-" + ver + "-" + arch + ".deb"
		case "rpm":
			return "molow-" + ver + "-" + rpmArch + ".rpm"
		case "arch":
			return "molow-" + ver + "-" + rpmArch + ".pkg.tar.zst"
		default:
			return "molow-linux-" + arch + "-" + ver
		}
	default:
		return ""
	}
}

func (s *PlayerService) resetDownloadProgress(stage string) {
	if s.updater == nil {
		return
	}
	now := time.Now()
	s.updater.mu.Lock()
	s.updater.progressStart = now
	s.updater.lastEmitAt = time.Time{}
	s.updater.lastSampleAt = now
	s.updater.lastSampleBytes = 0
	s.updater.bytesPerSec = 0
	s.updater.lastStage = stage
	s.updater.mu.Unlock()
}

func (s *PlayerService) emitUpdateDownloadProgress(stage string, written, total int64, force bool) {
	if s.updater == nil {
		return
	}
	now := time.Now()
	s.updater.mu.Lock()
	if s.updater.progressStart.IsZero() || s.updater.lastStage != stage || written < s.updater.lastSampleBytes {
		s.updater.progressStart = now
		s.updater.lastEmitAt = time.Time{}
		s.updater.lastSampleAt = now
		s.updater.lastSampleBytes = 0
		s.updater.bytesPerSec = 0
		s.updater.lastStage = stage
	}
	if dt := now.Sub(s.updater.lastSampleAt).Seconds(); dt >= 0.15 && written >= s.updater.lastSampleBytes {
		inst := float64(written-s.updater.lastSampleBytes) / dt
		if s.updater.bytesPerSec == 0 {
			s.updater.bytesPerSec = inst
		} else {
			s.updater.bytesPerSec = 0.35*inst + 0.65*s.updater.bytesPerSec
		}
		s.updater.lastSampleAt = now
		s.updater.lastSampleBytes = written
	}
	bps := s.updater.bytesPerSec
	if bps == 0 && written > 0 {
		if elapsed := now.Sub(s.updater.progressStart).Seconds(); elapsed > 0 {
			bps = float64(written) / elapsed
		}
	}
	if !force && written > 0 && (total <= 0 || written < total) && !s.updater.lastEmitAt.IsZero() && now.Sub(s.updater.lastEmitAt) < 100*time.Millisecond {
		s.updater.mu.Unlock()
		return
	}
	s.updater.lastEmitAt = now
	var ver string
	if s.updater.release != nil {
		ver = s.updater.release.Version
	}
	method := s.updater.installMethod
	s.updater.mu.Unlock()

	s.emit(eventUpdateProgress, UpdateProgressEvent{
		State:         "running",
		Stage:         stage,
		Written:       written,
		Total:         total,
		BytesPerSec:   bps,
		Version:       ver,
		InstallMethod: method,
	})
}

func (s *PlayerService) emitUpdateProgressTerminal(state, stage, errMsg string) {
	if s.updater == nil {
		return
	}
	s.updater.mu.Lock()
	var ver string
	if s.updater.release != nil {
		ver = s.updater.release.Version
	}
	method := s.updater.installMethod
	s.updater.progressStart = time.Time{}
	s.updater.lastEmitAt = time.Time{}
	s.updater.lastSampleAt = time.Time{}
	s.updater.lastSampleBytes = 0
	s.updater.bytesPerSec = 0
	s.updater.lastStage = ""
	s.updater.mu.Unlock()

	s.emit(eventUpdateProgress, UpdateProgressEvent{
		State:         state,
		Stage:         stage,
		Version:       ver,
		InstallMethod: method,
		Error:         errMsg,
	})
}

func (s *PlayerService) handleUpdaterProgress(p updater.Progress) {
	s.emitUpdateDownloadProgress("downloading", p.Written, p.Total, false)
	s.emitActivity(ActivityEvent{
		ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
		Detail: "Downloading", Done: int(p.Written), Total: int(p.Total), State: "running",
	})
}

func (s *PlayerService) handleUpdaterError(info updater.ErrorInfo) {
	s.recordUpdateError(info.Message)
	s.emitActivity(ActivityEvent{
		ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
		Detail: info.Message, State: "error",
	})
}

// updateHTTPClient omits http.Client.Timeout so slow downloads are bounded by
// each caller's context deadline instead of the GitHub provider's 30s default.
var updateHTTPClient = newUpdateHTTPClient()

func newUpdateHTTPClient() *http.Client {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr := base.Clone()
		tr.ResponseHeaderTimeout = 30 * time.Second
		return &http.Client{Transport: tr}
	}

	return &http.Client{}
}

func githubUpdateConfig(apiBaseURL, method string) github.Config {
	return github.Config{
		Repository:    updateRepo,
		BaseURL:       apiBaseURL,
		ChecksumAsset: "SHA256SUMS",
		HTTPClient:    updateHTTPClient,
		AssetMatcher: func(req updater.CheckRequest, assets []github.ReleaseAsset) int {
			return updateAssetMatcherForMethod(method, req, assets)
		},
	}
}

// initUpdater arms app.Updater for CI nightly builds, or dev builds when
// MOLOW_UPDATE_BASE_URL points at a local test release server. Server builds
// and normal local builds stay unconfigured so update checks report unavailable.
func (s *PlayerService) initUpdater(app *application.App) {
	devBaseURL := strings.TrimSpace(os.Getenv("MOLOW_UPDATE_BASE_URL"))
	if isServerBuild || (BuildVersion == "" && devBaseURL == "") {
		return
	}
	apiBaseURL := githubAPIBaseURL
	var downloadTimeout time.Duration
	if devBaseURL != "" {
		apiBaseURL = devBaseURL
		if raw := strings.TrimSpace(os.Getenv("MOLOW_UPDATE_DOWNLOAD_TIMEOUT")); raw != "" {
			if d, err := time.ParseDuration(raw); err == nil && d > 0 {
				downloadTimeout = d
			}
		}
	}
	method := detectLinuxInstallMethod()
	gh, err := github.New(githubUpdateConfig(apiBaseURL, method))
	if err != nil {
		s.logger().Warn("update: provider", "error", err)

		return
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: EffectiveVersion(),
		Providers:      []updater.Provider{gh},
		Window:         updater.WindowNone,
	}); err != nil {
		s.logger().Warn("update: init", "error", err)

		return
	}
	s.updater = &appUpdater{
		backend:         app.Updater,
		apiBaseURL:      apiBaseURL,
		downloadTimeout: downloadTimeout,
		installMethod:   method,
	}

	app.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		if p, ok := e.Data.(updater.Progress); ok {
			s.handleUpdaterProgress(p)
		}
	})
	app.Event.On(updater.EventError, func(e *application.CustomEvent) {
		if info, ok := e.Data.(updater.ErrorInfo); ok {
			s.handleUpdaterError(info)
		}
	})
	s.logger().Info("update: enabled", "version", EffectiveVersion())
}

// scheduleStartupUpdateCheck runs one silent check shortly after launch,
// throttled by the last recorded check and the user's setting.
func (s *PlayerService) scheduleStartupUpdateCheck() {
	if s.updater == nil {
		return
	}
	s.appSettingsMu.Lock()
	enabled := s.appSettings.General.CheckForUpdates
	s.appSettingsMu.Unlock()
	if !enabled {
		return
	}
	s.stateMu.Lock()
	last := s.state.UpdateLastCheckedAt
	skipped := s.state.UpdateSkippedVersion
	s.stateMu.Unlock()
	if !last.IsZero() && time.Since(last) < updateCheckFreshFor {
		return
	}
	if u := s.updaterBackend(); u != nil && skipped != "" {
		u.SkipVersion(skipped)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
		defer cancel()
		s.checkForUpdate(ctx)
	}()
}

func (s *PlayerService) cachedRelease() *updater.Release {
	if s.updater == nil {
		return nil
	}
	s.updater.mu.Lock()
	defer s.updater.mu.Unlock()

	return s.updater.release
}

func (s *PlayerService) recordUpdateError(msg string) {
	if s.updater == nil {
		return
	}
	s.updater.mu.Lock()
	s.updater.lastErr = msg
	s.updater.mu.Unlock()
}

func (s *PlayerService) discardStagedPackage() {
	if s.updater == nil {
		return
	}
	s.updater.mu.Lock()
	path := s.updater.stagedPkgPath
	s.updater.stagedPkgPath = ""
	s.updater.stagedVersion = ""
	s.updater.mu.Unlock()
	if path != "" {
		_ = os.Remove(path)
	}
}

func (s *PlayerService) updateStatus() UpdateStatus {
	st := UpdateStatus{
		Enabled:        s.updater != nil,
		Platform:       runtime.GOOS,
		Arch:           runtime.GOARCH,
		CurrentVersion: EffectiveVersion(),
		ReleaseURL:     "https://github.com/" + updateRepo + "/releases/latest",
	}
	if s.updater == nil {
		st.AssetName = manualUpdateAssetName(st.Platform, st.Arch, "", "")
		return st
	}
	s.updater.mu.Lock()
	method := s.updater.installMethod
	downloading := s.updater.downloading
	stagedPath := s.updater.stagedPkgPath
	stagedVersion := s.updater.stagedVersion
	rel := s.updater.release
	if s.updater.platformOverride != "" {
		st.Platform = s.updater.platformOverride
	}
	st.InstallMethod = method
	st.Error = s.updater.lastErr
	if rel != nil {
		st.AvailableVersion = rel.Version
		st.AvailableName = rel.Name
		if rel.Version != "" {
			st.ReleaseURL = "https://github.com/" + updateRepo + "/releases/tag/v" + rel.Version
		}
		if rel.Artifact.Filename != "" {
			st.AssetName = rel.Artifact.Filename
		}
	}
	s.updater.mu.Unlock()
	if st.AssetName == "" {
		st.AssetName = manualUpdateAssetName(st.Platform, st.Arch, method, st.AvailableVersion)
	}

	if u := s.updaterBackend(); u != nil {
		st.State = string(u.State())
	}
	if method != "" {
		if downloading {
			st.State = string(updater.StateDownloading)
		} else if stagedPath != "" && (rel == nil || stagedVersion == rel.Version) {
			if info, err := os.Stat(stagedPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				st.State = string(updater.StateReady)
			} else {
				s.discardStagedPackage()
			}
		}
	}
	if st.State == "" && st.Error != "" {
		st.State = string(updater.StateError)
	}
	s.stateMu.Lock()
	st.LastCheckedAt = s.state.UpdateLastCheckedAt
	s.stateMu.Unlock()

	return st
}

// checkForUpdate runs one provider round-trip and caches the result. A found
// release is announced on eventUpdateAvailable; the caller decides whether
// that announcement is wanted (startup and manual checks both announce).
func (s *PlayerService) checkForUpdate(ctx context.Context) UpdateStatus {
	u := s.updaterBackend()
	if s.updater == nil || u == nil {
		return s.updateStatus()
	}
	release, err := u.Check(ctx)

	s.stateMu.Lock()
	s.state.UpdateLastCheckedAt = time.Now()
	s.stateMu.Unlock()
	s.scheduleStateSave()

	if err != nil {
		s.logger().Warn("update: check", "error", err)
		s.recordUpdateError(err.Error())

		return s.updateStatus()
	}
	var stalePkg string
	s.updater.mu.Lock()
	s.updater.lastErr = ""
	s.updater.release = release
	if s.updater.stagedPkgPath != "" && (release == nil || release.Version != s.updater.stagedVersion) {
		stalePkg = s.updater.stagedPkgPath
		s.updater.stagedPkgPath = ""
		s.updater.stagedVersion = ""
	}
	s.updater.mu.Unlock()
	if stalePkg != "" {
		_ = os.Remove(stalePkg)
	}

	if release != nil {
		s.emit(eventUpdateAvailable, UpdateAvailableInfo{Version: release.Version, Name: release.Name})
	}

	return s.updateStatus()
}

// AppVersion identifies the running build for the About tab.
func (s *PlayerService) AppVersion() VersionInfo {
	info := VersionInfo{Version: EffectiveVersion(), Commit: BuildCommit}
	if BuildCommit != "" {
		info.CommitURL = "https://github.com/dlcuy22/molow/commit/" + BuildCommit
	}

	return info
}

// OpenAppFolder opens the directory containing the running MoLow executable in
// the OS file manager so Windows users can replace the binary manually.
func (s *PlayerService) OpenAppFolder() error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("no application")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}

	return app.Env.OpenFileManager(filepath.Dir(exe), false)
}

// GetUpdateStatus snapshots the updater for the About tab.
func (s *PlayerService) GetUpdateStatus() UpdateStatus {
	return s.updateStatus()
}

// CheckForUpdates runs a manual check from the About tab. Network failures
// come back in the status, not as a rejected call, so the tab can show them
// inline where the button was pressed.
func (s *PlayerService) CheckForUpdates() UpdateStatus {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	return s.checkForUpdate(ctx)
}

// InstallAvailableUpdate downloads and stages the checked nightly. On
// Windows it also stages the matching Simple UI binary as a pending update,
// applied on the next launch; a failure there leaves the main update staged
// but reports the error so the retry only re-stages the Simple UI.
func (s *PlayerService) InstallAvailableUpdate() UpdateStatus {
	if s.updater == nil {
		return s.updateStatus()
	}
	u := s.updaterBackend()
	s.recordUpdateError("")

	s.updater.mu.Lock()
	method := s.updater.installMethod
	downloading := s.updater.downloading
	s.updater.mu.Unlock()

	if method != "" {
		if downloading {
			return s.updateStatus()
		}
		if err := s.ensureLinuxPackageDownloaded(); err != nil {
			s.recordUpdateError(err.Error())
			s.emitUpdateProgressTerminal("error", "error", err.Error())
			s.emitActivity(ActivityEvent{
				ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
				Detail: err.Error(), State: "error",
			})

			return s.updateStatus()
		}
	} else {
		if u == nil {
			return s.updateStatus()
		}
		if u.State() != updater.StateReady {
			if s.cachedRelease() == nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				s.checkForUpdate(ctx)
				cancel()
				if s.cachedRelease() == nil {
					return s.updateStatus()
				}
			}
			s.resetDownloadProgress("downloading")
			s.emitUpdateDownloadProgress("downloading", 0, 0, true)
			s.emitActivity(ActivityEvent{
				ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
				Detail: "Downloading", State: "running",
			})
			ctx, cancel := context.WithTimeout(context.Background(), s.updateDownloadTimeout())
			err := u.DownloadAndInstall(ctx)
			cancel()
			if err != nil {
				s.recordUpdateError(err.Error())
				s.emitUpdateProgressTerminal("error", "error", err.Error())
				s.emitActivity(ActivityEvent{
					ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
					Detail: err.Error(), State: "error",
				})

				return s.updateStatus()
			}
		}
	}

	if err := s.stagePendingSimpleUpdate(); err != nil {
		s.recordUpdateError(err.Error())
		s.emitUpdateProgressTerminal("error", "error", "Simple UI update failed: "+err.Error())
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "MoLow update",
			Detail: "Simple UI update failed: " + err.Error(), State: "error",
		})
		s.logger().Warn("update: staging Simple UI", "error", err)

		return s.updateStatus()
	}
	s.emitUpdateProgressTerminal("done", "ready", "")
	s.emitActivity(ActivityEvent{
		ID: updateActivityID, Kind: "update", Title: "MoLow update ready",
		Detail: "Restart to apply", State: "done",
	})

	return s.updateStatus()
}

// RestartForUpdate applies the staged update: the framework helper swaps
// the main binary while this process quits, then relaunches it. The staged
// Simple UI is applied by the relaunched process at startup.
func (s *PlayerService) RestartForUpdate() error {
	if s.updater == nil {
		return fmt.Errorf("updates are not available in this build")
	}

	s.updater.mu.Lock()
	method := s.updater.installMethod
	pkgPath := s.updater.stagedPkgPath
	if method != "" {
		if s.updater.installing {
			s.updater.mu.Unlock()
			return fmt.Errorf("package installation is already in progress")
		}
		if pkgPath == "" {
			s.updater.mu.Unlock()
			return fmt.Errorf("update package has not been downloaded yet")
		}
		info, err := os.Stat(pkgPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			s.updater.stagedPkgPath = ""
			s.updater.stagedVersion = ""
			s.updater.mu.Unlock()
			return fmt.Errorf("update package has not been downloaded yet")
		}
		s.updater.installing = true
	}
	s.updater.mu.Unlock()

	if method != "" {
		app := application.Get()
		if app == nil {
			s.updater.mu.Lock()
			s.updater.installing = false
			s.updater.mu.Unlock()
			return fmt.Errorf("application is not running")
		}
		err := installLinuxPackageAndRestart(app, method, pkgPath)
		if err != nil {
			s.updater.mu.Lock()
			s.updater.installing = false
			s.updater.mu.Unlock()
			return err
		}
		s.updater.mu.Lock()
		s.updater.stagedPkgPath = ""
		s.updater.stagedVersion = ""
		s.updater.mu.Unlock()
		return nil
	}

	if s.updater.devSimulated {
		s.logger().Info("update: simulated restart skipped in dev build")
		if s.updater.devCleanup != nil {
			s.updater.devCleanup()
			s.updater.devCleanup = nil
		}
		return nil
	}

	u := s.updaterBackend()
	if u == nil {
		return fmt.Errorf("application is not running")
	}

	if runtime.GOOS == "windows" {
		pending, err := s.pendingSimpleTarget()
		if err != nil {
			return err
		}
		if _, err := os.Stat(pending); err != nil {
			return fmt.Errorf("the Simple UI update has not been prepared yet")
		}
	}

	return u.Restart(context.Background())
}

// SkipAvailableUpdate records the checked version as skipped, in memory and
// in the state document, so later checks stop announcing it.
func (s *PlayerService) SkipAvailableUpdate() {
	if s.updater == nil {
		return
	}
	s.discardStagedPackage()
	s.updater.mu.Lock()
	release := s.updater.release
	s.updater.release = nil
	s.updater.mu.Unlock()
	if release == nil {
		return
	}
	if u := s.updaterBackend(); u != nil {
		u.SkipVersion(release.Version)
	}
	s.stateMu.Lock()
	s.state.UpdateSkippedVersion = release.Version
	s.stateMu.Unlock()
	s.scheduleStateSave()
}

// siblingSimplePath is where the Simple UI binary sits beside the main exe:
// the first place resolveSimpleUIBinary looks.
func siblingSimplePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}

	return filepath.Join(filepath.Dir(exe), simpleUIBinaryName()), nil
}

// pendingSimplePath is the staged Simple UI download beside the sibling it
// will replace on the next launch.
func pendingSimplePath() (string, error) {
	target, err := siblingSimplePath()
	if err != nil {
		return "", err
	}

	return target + ".pending", nil
}

// stagePendingSimpleUpdate downloads the Simple UI asset matching the staged
// release, verifies it against the release sums, and parks it as pending.
func (s *PlayerService) stagePendingSimpleUpdate() error {
	if runtime.GOOS != "windows" {
		return nil
	}
	release := s.cachedRelease()
	if release == nil {
		return fmt.Errorf("no update release found")
	}
	pending, err := s.pendingSimpleTarget()
	if err != nil {
		return err
	}
	if _, err := os.Stat(pending); err == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.updateSimpleTimeout())
	defer cancel()

	name := "molow-simple-windows-amd64-" + release.Version + ".exe"
	urls, sums, err := fetchNightlyAssetsAt(ctx, s.updateAPIBaseURL(), release.Version)
	if err != nil {
		return err
	}
	url, ok := urls[name]
	if !ok {
		return fmt.Errorf("release %s has no %s asset", release.Version, name)
	}
	want, ok := sums[name]
	if !ok || want == "" {
		return fmt.Errorf("SHA256SUMS has no digest for %s", name)
	}

	tmp := pending + ".download"
	s.resetDownloadProgress("simple-ui")
	s.emitUpdateDownloadProgress("simple-ui", 0, 0, true)
	got, err := downloadUpdateFileWithProgress(ctx, url, tmp, func(written, total int64) {
		s.emitUpdateDownloadProgress("simple-ui", written, total, false)
	})
	if err != nil {
		os.Remove(tmp)

		return err
	}
	if !strings.EqualFold(got, want) {
		os.Remove(tmp)

		return fmt.Errorf("digest mismatch for %s", name)
	}
	if err := os.Rename(tmp, pending); err != nil {
		os.Remove(tmp)

		return err
	}
	if err := os.WriteFile(pending+".sha256", []byte(want+"\n"), 0o644); err != nil {
		os.Remove(pending)

		return err
	}
	s.logger().Info("update: Simple UI staged for next launch", "path", pending)

	return nil
}

// ensureLinuxPackageDownloaded downloads and verifies the nightly distro
// package into os.TempDir() so package installs do not write beside /usr/bin.
func (s *PlayerService) ensureLinuxPackageDownloaded() error {
	rel := s.cachedRelease()
	if rel == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		s.checkForUpdate(ctx)
		cancel()
		rel = s.cachedRelease()
		if rel == nil {
			return fmt.Errorf("no update release found")
		}
	}

	s.updater.mu.Lock()
	method := s.updater.installMethod
	stagedPath := s.updater.stagedPkgPath
	stagedVersion := s.updater.stagedVersion
	if stagedPath != "" && stagedVersion == rel.Version {
		if info, err := os.Stat(stagedPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			s.updater.mu.Unlock()
			return nil
		}
	}
	s.updater.downloading = true
	s.updater.mu.Unlock()

	defer func() {
		s.updater.mu.Lock()
		s.updater.downloading = false
		s.updater.mu.Unlock()
	}()

	s.resetDownloadProgress("downloading")
	s.emitUpdateDownloadProgress("downloading", 0, 0, true)
	s.emitActivity(ActivityEvent{
		ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
		Detail: "Downloading", State: "running",
	})

	ctx, cancel := context.WithTimeout(context.Background(), s.updateDownloadTimeout())
	defer cancel()

	var lastEmit time.Time
	pkgPath, err := downloadLinuxPackageToTemp(ctx, s.updateAPIBaseURL(), rel.Version, runtime.GOARCH, method, func(written, total int64) {
		s.emitUpdateDownloadProgress("downloading", written, total, false)
		if time.Since(lastEmit) < 100*time.Millisecond {
			return
		}
		lastEmit = time.Now()
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
			Detail: "Downloading", Done: int(written), Total: int(total), State: "running",
		})
	})
	if err != nil {
		return err
	}

	var oldPath string
	s.updater.mu.Lock()
	if s.updater.stagedPkgPath != "" && s.updater.stagedPkgPath != pkgPath {
		oldPath = s.updater.stagedPkgPath
	}
	s.updater.stagedPkgPath = pkgPath
	s.updater.stagedVersion = rel.Version
	s.updater.mu.Unlock()
	if oldPath != "" {
		_ = os.Remove(oldPath)
	}

	s.logger().Info("update: Linux package staged", "method", method, "version", rel.Version, "path", pkgPath)
	return nil
}

func selectLinuxPackageAsset(urls map[string]string, arch, method string) (name, url string, ok bool) {
	for assetName, assetURL := range urls {
		if matchLinuxPackageAsset(assetName, arch, method) {
			return assetName, assetURL, true
		}
	}
	return "", "", false
}

func linuxPkgExtension(method string) string {
	if method == "arch" {
		return ".pkg.tar.zst"
	}
	return "." + method
}

func downloadLinuxPackageToTemp(ctx context.Context, apiBaseURL, version, arch, method string, onProgress func(written, total int64)) (string, error) {
	urls, sums, err := fetchNightlyAssetsAt(ctx, apiBaseURL, version)
	if err != nil {
		return "", err
	}
	name, url, ok := selectLinuxPackageAsset(urls, arch, method)
	if !ok {
		return "", fmt.Errorf("release %s has no %s package for %s", version, method, arch)
	}
	want, ok := sums[name]
	if !ok || want == "" {
		return "", fmt.Errorf("SHA256SUMS has no digest for %s", name)
	}

	tmp, err := os.CreateTemp("", "molow-update-*"+linuxPkgExtension(method))
	if err != nil {
		return "", fmt.Errorf("create temp package: %w", err)
	}
	dst := tmp.Name()
	_ = tmp.Close()

	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(dst)
		}
	}()

	got, err := downloadUpdateFileWithProgress(ctx, url, dst, onProgress)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(got, want) {
		return "", fmt.Errorf("digest mismatch for %s", name)
	}
	if err := os.Chmod(dst, 0o644); err != nil {
		return "", err
	}

	cleanup = false
	return dst, nil
}

// fetchNightlyAssets returns a GitHub release's asset download URLs and the
// digests from its SHA256SUMS asset, keyed by asset name.
func fetchNightlyAssets(ctx context.Context, version string) (map[string]string, map[string]string, error) {
	return fetchNightlyAssetsAt(ctx, githubAPIBaseURL, version)
}

func fetchNightlyAssetsAt(ctx context.Context, apiBaseURL, version string) (map[string]string, map[string]string, error) {
	base := strings.TrimRight(apiBaseURL, "/")
	raw, err := httpGetBytes(ctx, base+"/repos/"+updateRepo+"/releases/tags/v"+version, 1<<20)
	if err != nil {
		return nil, nil, err
	}
	var rel struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &rel); err != nil {
		return nil, nil, err
	}
	urls := make(map[string]string, len(rel.Assets))
	for _, a := range rel.Assets {
		urls[a.Name] = a.URL
	}
	sumsURL, ok := urls["SHA256SUMS"]
	if !ok {
		return nil, nil, fmt.Errorf("release %s has no SHA256SUMS asset", version)
	}
	sumsRaw, err := httpGetBytes(ctx, sumsURL, 1<<20)
	if err != nil {
		return nil, nil, err
	}
	sums := make(map[string]string)
	for _, line := range strings.Split(string(sumsRaw), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		sums[strings.TrimPrefix(fields[len(fields)-1], "*")] = strings.ToLower(fields[0])
	}

	return urls, sums, nil
}

func httpGetBytes(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "molow-updater")

	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// downloadUpdateFile streams url to dst and returns its SHA-256 hex digest.
func downloadUpdateFile(ctx context.Context, url, dst string) (string, error) {
	return downloadUpdateFileWithProgress(ctx, url, dst, nil)
}

type progressReader struct {
	r          io.Reader
	total      int64
	written    int64
	onProgress func(written, total int64)
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.written += int64(n)
		if p.onProgress != nil {
			p.onProgress(p.written, p.total)
		}
	}
	return n, err
}

func downloadUpdateFileWithProgress(ctx context.Context, url, dst string, onProgress func(written, total int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "molow-updater")

	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var body io.Reader = resp.Body
	if onProgress != nil {
		body = &progressReader{r: resp.Body, total: resp.ContentLength, onProgress: onProgress}
	}
	if _, err := io.Copy(io.MultiWriter(f, h), body); err != nil {
		f.Close()

		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// applyPendingSimpleUpdate applies a staged Simple UI update beside the
// running executable. It runs from ServiceStartup, before anything can have
// launched the Simple window, so the target file is never locked.
func applyPendingSimpleUpdate() {
	target, err := siblingSimplePath()
	if err != nil {
		slog.Default().Warn("update: cannot resolve Simple UI path", "error", err)

		return
	}
	applyPendingSimpleAt(target)
}

// applyPendingSimpleAt replaces target with its verified pending download.
// An unverifiable pending file is discarded and the existing binary kept:
// the loopback protocol is additive, so a stale Simple UI still works.
func applyPendingSimpleAt(target string) {
	pending := target + ".pending"
	sidecar := pending + ".sha256"

	wantRaw, err := os.ReadFile(sidecar)
	if err != nil {
		if _, statErr := os.Stat(pending); statErr == nil {
			slog.Default().Warn("update: discarding unverifiable staged Simple UI", "path", pending)
			os.Remove(pending)
		}

		return
	}
	got, err := sha256File(pending)
	if err != nil || !strings.EqualFold(got, strings.TrimSpace(string(wantRaw))) {
		slog.Default().Warn("update: discarding staged Simple UI (digest mismatch)", "path", pending, "error", err)
		os.Remove(pending)
		os.Remove(sidecar)

		return
	}

	tmp := target + ".update-tmp"
	if err := copyFileContents(pending, tmp); err != nil {
		slog.Default().Warn("update: could not copy staged Simple UI", "error", err)
		os.Remove(tmp)

		return
	}
	backup := target + ".old-update"
	os.Remove(backup)
	moved := false
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, backup); err != nil {
			slog.Default().Warn("update: could not move current Simple UI aside", "error", err)
			os.Remove(tmp)

			return
		}
		moved = true
	}
	if err := os.Rename(tmp, target); err != nil {
		if moved {
			os.Rename(backup, target)
		}
		os.Remove(tmp)
		slog.Default().Warn("update: could not install staged Simple UI", "error", err)

		return
	}
	if moved {
		os.Remove(backup)
	}
	os.Remove(pending)
	os.Remove(sidecar)
	slog.Default().Info("update: Simple UI updated", "path", target)
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFileContents(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()

		return err
	}

	return out.Close()
}

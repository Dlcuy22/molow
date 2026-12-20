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
	InstallMethod    string    `json:"installMethod,omitempty"`
	State            string    `json:"state"`
	CurrentVersion   string    `json:"currentVersion"`
	AvailableVersion string    `json:"availableVersion"`
	AvailableName    string    `json:"availableName"`
	Error            string    `json:"error,omitempty"`
	LastCheckedAt    time.Time `json:"lastCheckedAt"`
}

// appUpdater caches the check result between checking and installing.
type appUpdater struct {
	mu            sync.Mutex
	installMethod string
	installing    bool
	downloading   bool
	release       *updater.Release
	stagedPkgPath string
	stagedVersion string
	lastErr       string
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

func isLinuxPackageAsset(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".deb", ".rpm", ".pkg.tar.zst", ".appimage"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// initUpdater arms app.Updater for CI nightly builds. Server builds and
// local builds carry no stamped version and stay unconfigured, which every
// update entry point reads as "updates unavailable in this build".
func (s *PlayerService) initUpdater(app *application.App) {
	if isServerBuild || BuildVersion == "" {
		return
	}
	method := detectLinuxInstallMethod()
	gh, err := github.New(github.Config{
		Repository:    updateRepo,
		ChecksumAsset: "SHA256SUMS",
		AssetMatcher: func(req updater.CheckRequest, assets []github.ReleaseAsset) int {
			return updateAssetMatcherForMethod(method, req, assets)
		},
	})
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
	s.updater = &appUpdater{installMethod: method}

	app.Event.On(updater.EventDownloadProgress, func(e *application.CustomEvent) {
		p, ok := e.Data.(updater.Progress)
		if !ok {
			return
		}
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
			Detail: "Downloading", Done: int(p.Written), Total: int(p.Total), State: "running",
		})
	})
	app.Event.On(updater.EventError, func(e *application.CustomEvent) {
		info, ok := e.Data.(updater.ErrorInfo)
		if !ok {
			return
		}
		s.recordUpdateError(info.Message)
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
			Detail: info.Message, State: "error",
		})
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
	if app := application.Get(); app != nil && skipped != "" {
		app.Updater.SkipVersion(skipped)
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
	st := UpdateStatus{Enabled: s.updater != nil, CurrentVersion: EffectiveVersion()}
	if s.updater == nil {
		return st
	}
	s.updater.mu.Lock()
	method := s.updater.installMethod
	downloading := s.updater.downloading
	stagedPath := s.updater.stagedPkgPath
	stagedVersion := s.updater.stagedVersion
	rel := s.updater.release
	st.InstallMethod = method
	st.Error = s.updater.lastErr
	if rel != nil {
		st.AvailableVersion = rel.Version
		st.AvailableName = rel.Name
	}
	s.updater.mu.Unlock()

	if app := application.Get(); app != nil {
		st.State = string(app.Updater.State())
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
	s.stateMu.Lock()
	st.LastCheckedAt = s.state.UpdateLastCheckedAt
	s.stateMu.Unlock()

	return st
}

// checkForUpdate runs one provider round-trip and caches the result. A found
// release is announced on eventUpdateAvailable; the caller decides whether
// that announcement is wanted (startup and manual checks both announce).
func (s *PlayerService) checkForUpdate(ctx context.Context) UpdateStatus {
	if s.updater == nil {
		return s.updateStatus()
	}
	release, err := application.Get().Updater.Check(ctx)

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
	app := application.Get()
	if app == nil {
		return s.updateStatus()
	}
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
			s.emitActivity(ActivityEvent{
				ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
				Detail: err.Error(), State: "error",
			})

			return s.updateStatus()
		}
	} else if app.Updater.State() != updater.StateReady {
		if s.cachedRelease() == nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			s.checkForUpdate(ctx)
			cancel()
			if s.cachedRelease() == nil {
				return s.updateStatus()
			}
		}
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
			Detail: "Downloading", State: "running",
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		err := app.Updater.DownloadAndInstall(ctx)
		cancel()
		if err != nil {
			s.recordUpdateError(err.Error())
			s.emitActivity(ActivityEvent{
				ID: updateActivityID, Kind: "update", Title: "MoLow update failed",
				Detail: err.Error(), State: "error",
			})

			return s.updateStatus()
		}
	}

	if err := s.stagePendingSimpleUpdate(); err != nil {
		s.recordUpdateError(err.Error())
		s.emitActivity(ActivityEvent{
			ID: updateActivityID, Kind: "update", Title: "MoLow update",
			Detail: "Simple UI update failed: " + err.Error(), State: "error",
		})
		s.logger().Warn("update: staging Simple UI", "error", err)

		return s.updateStatus()
	}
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
	app := application.Get()
	if app == nil {
		return fmt.Errorf("application is not running")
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

	if runtime.GOOS == "windows" {
		pending, err := pendingSimplePath()
		if err != nil {
			return err
		}
		if _, err := os.Stat(pending); err != nil {
			return fmt.Errorf("the Simple UI update has not been prepared yet")
		}
	}

	return app.Updater.Restart(context.Background())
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
	if app := application.Get(); app != nil {
		app.Updater.SkipVersion(release.Version)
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
	pending, err := pendingSimplePath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(pending); err == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	name := "molow-simple-windows-amd64-" + release.Version + ".exe"
	urls, sums, err := fetchNightlyAssets(ctx, release.Version)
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
	got, err := downloadUpdateFile(ctx, url, tmp)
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

	s.emitActivity(ActivityEvent{
		ID: updateActivityID, Kind: "update", Title: "Downloading MoLow update",
		Detail: "Downloading", State: "running",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var lastEmit time.Time
	pkgPath, err := downloadLinuxPackageToTemp(ctx, githubAPIBaseURL, rel.Version, runtime.GOARCH, method, func(written, total int64) {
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

	client := &http.Client{}
	resp, err := client.Do(req)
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

	client := &http.Client{}
	resp, err := client.Do(req)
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

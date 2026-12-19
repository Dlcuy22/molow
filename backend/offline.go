package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dlcuy22/molo/decode"
	"github.com/dlcuy22/molow/internal/downloadtrack"
	"github.com/dlcuy22/molow/internal/library"
)

const (
	eventDownload        = "molo:download"
	downloadProgressTick = 100 * time.Millisecond
	downloadTrackTimeout = 10 * time.Minute
)

// DownloadEvent reports live batch and byte progress for manual track downloads.
type DownloadEvent struct {
	ID         string `json:"id"`
	LibraryID  string `json:"libraryId"`
	Action     string `json:"action"`
	State      string `json:"state"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"totalBytes"`
	TrackTitle string `json:"trackTitle,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

func (s *PlayerService) emitDownload(ev DownloadEvent) {
	s.emit(eventDownload, ev)
}

// DownloadedTrackRefs returns the subset of refs currently downloaded on disk
// in any folder.
func (s *PlayerService) DownloadedTrackRefs(refs []string) []string {
	return s.filterDownloadedRefs(refs, "")
}

// DownloadedTrackRefsInFolder returns the subset of refs currently downloaded
// inside folder (or any folder when folder is blank).
func (s *PlayerService) DownloadedTrackRefsInFolder(refs []string, folder string) []string {
	return s.filterDownloadedRefs(refs, strings.TrimSpace(folder))
}

func (s *PlayerService) filterDownloadedRefs(refs []string, folder string) []string {
	if s == nil || s.downloads == nil {
		return nil
	}
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		key := downloadKeyFor(ref)
		if key == "" {
			continue
		}
		var has bool
		if folder != "" {
			has = s.downloads.HasInFolder(key, folder)
		} else {
			has = s.downloads.Has(key)
		}
		if has {
			out = append(out, ref)
		}
	}

	return out
}

// DownloadTracks saves remote tracks to Music/MoLow (or Music/MoLow/<folder> for
// an album or playlist) with embedded tags and cover art.
func (s *PlayerService) DownloadTracks(refs []string, folder string) error {
	return s.changeDownloads(refs, folder, false)
}

// RemoveDownloadedTracks deletes downloaded files across all folders unless
// open for playback.
func (s *PlayerService) RemoveDownloadedTracks(refs []string) error {
	return s.changeDownloads(refs, "", true)
}

// RemoveDownloadedTracksFromFolder deletes downloaded copies inside folder
// (or all folders when folder is blank) unless open for playback.
func (s *PlayerService) RemoveDownloadedTracksFromFolder(refs []string, folder string) error {
	return s.changeDownloads(refs, strings.TrimSpace(folder), true)
}

func (s *PlayerService) changeDownloads(refs []string, folder string, remove bool) error {
	if s.downloads == nil {
		return errors.New("downloads folder unavailable")
	}
	seen := make(map[string]bool)
	var pending []string
	for _, ref := range refs {
		key := downloadKeyFor(ref)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		pending = append(pending, ref)
	}
	if len(pending) == 0 {
		return errors.New("no remote tracks")
	}

	// Capture the open library before waiting on offlineMu so switching
	// libraries mid-download never leaks unscoped tracks to another library.
	sessionLibID := s.activeLibraryIDValue()

	_, id, _, _ := library.ParseRemoteRef(pending[0])
	if id == "" {
		id = sessionLibID
	}

	action := "download"
	title := "Downloading tracks"
	if remove {
		action = "remove"
		title = "Removing downloads"
	}
	activity := ActivityEvent{
		ID: "cache:" + id, LibraryID: id, Kind: "cache", Title: title,
		State: "running", Total: len(pending),
	}

	s.offlineMu.Lock()
	defer s.offlineMu.Unlock()

	baseCtx := s.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	folder = strings.TrimSpace(folder)
	s.logger().Info("downloadtrack: started", "action", action, "count", len(pending), "folder", folder)

	var failures []error
	for i, ref := range pending {
		activity.Done = i
		s.emitActivity(activity)

		dlEv := DownloadEvent{
			ID: "download:" + id, LibraryID: id, Action: action,
			State: "running", Done: i, Total: len(pending),
			TrackTitle: s.downloadDisplayTitle(ref),
		}
		s.emitDownload(dlEv)

		var err error
		if remove {
			key := downloadKeyFor(ref)
			if folder != "" {
				err = s.downloads.RemoveFromFolder(key, folder)
			} else {
				err = s.downloads.Remove(key)
			}
			if err == nil {
				s.logger().Info("downloadtrack: removed", "ref", ref, "folder", folder)
			}
		} else {
			err = s.downloadOne(baseCtx, ref, sessionLibID, folder, i, len(pending), dlEv)
			if err == nil {
				s.logger().Info("downloadtrack: saved", "ref", ref, "folder", folder)
			}
		}
		if errors.Is(err, downloadtrack.ErrInUse) {
			s.logger().Warn("downloadtrack: failed", "ref", ref, "action", action, "error", err)
			failures = append(failures, errors.New("Cannot remove while track is playing"))
		} else if err != nil {
			s.logger().Warn("downloadtrack: failed", "ref", ref, "action", action, "error", err)
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
		}
	}

	activity.Done = len(pending)
	activity.State = "done"
	detail := "Downloads saved"
	if remove {
		detail = "Download removed"
	} else if len(pending) == 1 {
		detail = "Download saved"
	} else {
		detail = fmt.Sprintf("Downloaded %d tracks", len(pending))
	}
	activity.Detail = detail

	finalDl := DownloadEvent{
		ID: "download:" + id, LibraryID: id, Action: action,
		State: "done", Done: len(pending), Total: len(pending), Detail: detail,
	}

	err := errors.Join(failures...)
	if err != nil {
		errDetail := fmt.Sprintf("%d of %d failed: %s", len(failures), len(pending), failures[0])
		activity.State = "error"
		activity.Detail = errDetail
		finalDl.State = "error"
		finalDl.Detail = errDetail
	}
	s.logger().Info("downloadtrack: complete", "action", action, "total", len(pending), "failed", len(failures))
	s.emitActivity(activity)
	s.emitDownload(finalDl)

	return err
}

func (s *PlayerService) downloadOne(
	baseCtx context.Context,
	ref, sessionLibID, folder string,
	index, total int,
	base DownloadEvent,
) error {
	key := downloadKeyFor(ref)
	if s.downloads.HasInFolder(key, folder) {
		return nil
	}

	ctx, cancel := context.WithTimeout(baseCtx, downloadTrackTimeout)
	defer cancel()

	var emitMu sync.Mutex
	var lastEmit time.Time
	report := func(title string, downloaded, totalBytes int64) {
		emitMu.Lock()
		now := time.Now()
		if !lastEmit.IsZero() && now.Sub(lastEmit) < downloadProgressTick {
			emitMu.Unlock()
			return
		}
		lastEmit = now
		emitMu.Unlock()

		ev := base
		ev.Done = index
		ev.Total = total
		ev.Bytes = downloaded
		ev.TotalBytes = totalBytes
		if title != "" {
			ev.TrackTitle = title
		}
		s.emitDownload(ev)
	}

	if srcEnt, ok := s.downloads.Entry(key); ok {
		if err := s.copyExistingDownload(ctx, ref, key, sessionLibID, folder, srcEnt, report); err == nil {
			s.logger().Info("downloadtrack: copied from existing", "ref", ref, "fromFolder", srcEnt.Folder, "folder", folder)
			return nil
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			s.logger().Debug("downloadtrack: existing copy failed, falling back", "ref", ref, "error", err)
		}
	}

	if s.sources == nil {
		return errors.New("source unavailable")
	}

	return s.sources.DownloadTrack(ctx, TrackDownloadRequest{
		Ref:        ref,
		LibraryID:  sessionLibID,
		Dst:        s.downloads,
		Folder:     folder,
		OnProgress: report,
	})
}

func (s *PlayerService) copyExistingDownload(
	ctx context.Context,
	ref, key, sessionLibID, folder string,
	srcEnt downloadtrack.Entry,
	onProgress func(title string, downloaded, total int64),
) error {
	tags := downloadtrack.ReadFileTags(srcEnt.Path)
	dmeta := downloadtrack.TrackMeta{
		Title:       tags.Title,
		Artist:      tags.Artist,
		Album:       tags.Album,
		AlbumArtist: tags.AlbumArtist,
		Genre:       tags.Genre,
		Year:        tags.Year,
		TrackNo:     tags.TrackNo,
		DiscNo:      tags.DiscNo,
		DurationMs:  tags.DurationMs,
		Cover:       tags.Cover,
		CoverMIME:   tags.CoverMIME,
	}
	s.fillDownloadIdentity(ref, &dmeta)

	f, err := os.Open(srcEnt.Path)
	if err != nil {
		return err
	}
	tmpPath, err := copyReaderToTemp(ctx, f, srcEnt.Size, 0, s.downloads.Dir(), ".molow-dlcopy-*", dmeta.Title, onProgress)
	_ = f.Close()
	if err != nil {
		return err
	}
	cleanup := tmpPath
	defer func() {
		if cleanup != "" {
			_ = os.Remove(cleanup)
		}
	}()

	_, libID, _, _ := library.ParseRemoteRef(ref)
	libID = firstNonEmpty(libID, sessionLibID, srcEnt.LibraryID)
	ext := detectCachedAudioExt(tmpPath, filepath.Ext(srcEnt.Path))
	if ext == "" {
		ext = filepath.Ext(srcEnt.Path)
	}
	if _, err := s.downloads.Commit(key, ref, libID, folder, ext, tmpPath, dmeta); err != nil {
		return err
	}
	cleanup = ""

	return nil
}

func (s *PlayerService) fillDownloadIdentity(ref string, dmeta *downloadtrack.TrackMeta) {
	if s == nil || dmeta == nil || (dmeta.Title != "" && dmeta.Artist != "") {
		return
	}
	if store, ok := s.libraryStore(); ok {
		if tr, found, err := store.TrackByRef(ref); err == nil && found {
			dmeta.Title = firstNonEmpty(dmeta.Title, tr.Title)
			dmeta.Artist = firstNonEmpty(dmeta.Artist, tr.Artist)
			dmeta.Album = firstNonEmpty(dmeta.Album, tr.Album)
		}
	}
	if (dmeta.Title == "" || dmeta.Artist == "") && s.ytm != nil && isYTMRef(ref) {
		if t, ok := s.ytm.lookup(ref); ok {
			dmeta.Title = firstNonEmpty(dmeta.Title, t.Title)
			dmeta.Artist = firstNonEmpty(dmeta.Artist, t.Artist)
			dmeta.Album = firstNonEmpty(dmeta.Album, t.Album)
		}
	}
}

func (s *PlayerService) downloadDisplayTitle(ref string) string {
	if s == nil {
		return ""
	}
	if store, ok := s.libraryStore(); ok {
		if tr, found, err := store.TrackByRef(ref); err == nil && found && tr.Title != "" {
			return tr.Title
		}
	}
	if s.ytm != nil && isYTMRef(ref) {
		if t, ok := s.ytm.lookup(ref); ok && t.Title != "" {
			return t.Title
		}
	}

	return ""
}

func cachedReaderExt(rc any, fallbackExt string) string {
	if named, ok := rc.(interface{ Name() string }); ok {
		if ext := filepath.Ext(named.Name()); ext != "" {
			return ext
		}
	}

	return fallbackExt
}

func detectCachedAudioExt(path, fallbackExt string) string {
	f, err := os.Open(path)
	if err == nil {
		var hdr [16]byte
		n, _ := io.ReadFull(f, hdr[:])
		_ = f.Close()
		b := hdr[:n]
		switch {
		case len(b) >= 8 && string(b[4:8]) == "ftyp":
			return ".m4a"
		case len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3:
			return ".webm"
		case len(b) >= 4 && string(b[:4]) == "fLaC":
			return ".flac"
		case len(b) >= 4 && string(b[:4]) == "OggS":
			if ext := strings.ToLower(strings.TrimSpace(fallbackExt)); ext == ".ogg" || ext == ".oga" {
				return ext
			}
			return ".opus"
		case len(b) >= 3 && string(b[:3]) == "ID3":
			return ".mp3"
		}
	}
	ext := strings.ToLower(strings.TrimSpace(fallbackExt))
	if ext != "" {
		if !strings.HasPrefix(ext, ".") {
			return "." + ext
		}
		return ext
	}

	return ".opus"
}

func copyReaderToTemp(
	ctx context.Context,
	r io.Reader,
	totalBytes, maxBytes int64,
	dir, pattern, title string,
	onProgress func(title string, downloaded, total int64),
) (string, error) {
	if onProgress != nil {
		onProgress(title, 0, totalBytes)
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := tmpPath
	defer func() {
		if cleanup != "" {
			_ = os.Remove(cleanup)
		}
	}()

	chunk := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			_ = tmp.Close()
			return "", err
		}
		n, rerr := r.Read(chunk)
		if n > 0 {
			written += int64(n)
			if maxBytes > 0 && written > maxBytes {
				_ = tmp.Close()
				return "", fmt.Errorf("downloadtrack: stream exceeds %d bytes", maxBytes)
			}
			if _, werr := tmp.Write(chunk[:n]); werr != nil {
				_ = tmp.Close()
				return "", werr
			}
			if onProgress != nil {
				onProgress(title, written, totalBytes)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = tmp.Close()
			return "", rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	cleanup = ""

	return tmpPath, nil
}

func finalizeDownloadedTrack(
	ref, libID, folder, rawExt, tmpPath string,
	dmeta downloadtrack.TrackMeta,
	dst *downloadtrack.Store,
) error {
	cleanupPath := tmpPath
	defer func() {
		if cleanupPath != "" {
			_ = os.Remove(cleanupPath)
		}
	}()

	taggedPath, finalExt, err := downloadtrack.PrepareTaggedFile(tmpPath, rawExt, dst.Dir(), dmeta)
	if err != nil {
		return err
	}
	cleanupPath = taggedPath

	dec, err := decode.Default.Open(taggedPath)
	if err != nil {
		return err
	}
	_ = dec.Close()

	if _, err := dst.Commit(downloadKeyFor(ref), ref, libID, folder, finalExt, taggedPath, dmeta); err != nil {
		return err
	}
	cleanupPath = ""

	return nil
}

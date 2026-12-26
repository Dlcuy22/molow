package backend

import (
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// stateVersion is the schema version of the state document, the same role
// settings.json's version tag plays.
const stateVersion = 1

// AppliedPreset is the preset selection last applied to one stage. It is
// persisted beside the effect chain so the label survives a restart even
// though the curve already does.
type AppliedPreset struct {
	Source string `json:"source"`
	Name   string `json:"name"`
}

// Pin is one catalogue row the library grid keeps in front. Kind is
// "album" or "playlist" and ID is the row's stable key inside its library.
type Pin struct {
	LibraryID string `json:"libraryId"`
	Kind      string `json:"kind"`
	ID        string `json:"id"`
}

// SessionState is the state document: values the machine writes while the user
// works, unlike the settings document, which only changes when the user edits
// a preference. Volume is the master gain the engine last held, stored as the
// last audible level so a restart after a muted quit lands on sound rather
// than silence. SidebarWidth is the navigation rail's width in pixels. Both
// change often, so the document is written on a debounce, not on every step.
type SessionState struct {
	Version         int                 `json:"version"`
	Volume          float64             `json:"volume"`
	SidebarWidth    int                 `json:"sidebarWidth"`
	Pins            []Pin               `json:"pins"`
	SearchHistory   map[string][]string `json:"searchHistory,omitempty"`
	DefaultLibrary  string              `json:"defaultLibraryId"`
	TranslateLyrics bool                `json:"translateLyrics"`
	AutoMixDisabled bool                `json:"autoMixDisabled"`
	Preview         *PreviewConfig      `json:"preview,omitempty"`
	// Decode effect stages separately so an incompatible plugin cannot reset other preferences.
	Effects json.RawMessage `json:"effects,omitempty"`
	// AppliedPresets joins each stage ID to the preset last applied to it.
	AppliedPresets map[string]AppliedPreset `json:"appliedPresets,omitempty"`
	// UpdateSkippedVersion is the nightly version the user chose to skip,
	// and UpdateLastCheckedAt throttles the startup update check.
	UpdateSkippedVersion string    `json:"updateSkippedVersion"`
	UpdateLastCheckedAt  time.Time `json:"updateLastCheckedAt"`
}

// statePath resolves where the state document lives: beside the settings
// document in the config folder.
func statePath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(base, "molow", "state.json"), nil
}

// defaultSessionState is a fresh install's state: full volume, the rail at the
// shipped width.
func defaultSessionState() SessionState {
	preview := defaultPreviewConfig()

	return SessionState{
		Version:      stateVersion,
		Volume:       1,
		SidebarWidth: defaultSidebarWidth,
		Preview:      &preview,
	}
}

// loadSessionState reads the persisted state, falling back to the defaults for
// a missing, unreadable, or malformed file. It never returns an error: the
// state document is a convenience, and a bad one must not stop the app.
func loadSessionState(log *slog.Logger) SessionState {
	def := defaultSessionState()

	p, err := statePath()
	if err != nil {
		return def
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return def
	}

	var s SessionState
	if err := json.Unmarshal(raw, &s); err != nil {
		log.Warn("state: unreadable, using defaults", "path", p, "error", err)

		return def
	}
	log.Info("state: loaded", "path", p)

	return normalizeSessionState(s)
}

// normalizePins drops malformed rows and duplicates, keeping the first
// occurrence so pin order is stable.
func normalizePins(pins []Pin) []Pin {
	seen := make(map[string]struct{}, len(pins))
	out := make([]Pin, 0, len(pins))
	for _, p := range pins {
		if p.LibraryID == "" || p.ID == "" {
			continue
		}
		if p.Kind != "album" && p.Kind != "playlist" {
			continue
		}
		key := p.LibraryID + "\x00" + p.Kind + "\x00" + p.ID
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, p)
	}
	return out
}

// normalizeSessionState bounds both values to what the controls can produce,
// so a hand-edit or a corrupted write cannot wedge the UI. A volume outside
// [0, 1] clamps to the nearest bound; one that is not a number at all lands at
// zero, and a zero restores as silence.
func normalizeSessionState(s SessionState) SessionState {
	s.Version = stateVersion

	if math.IsNaN(s.Volume) || math.IsInf(s.Volume, 0) {
		s.Volume = 0
	} else {
		s.Volume = clamp01(s.Volume)
	}
	s.SidebarWidth = clampSidebarWidth(s.SidebarWidth)
	s.Pins = normalizePins(s.Pins)
	s.SearchHistory = normalizeSearchHistoryMap(s.SearchHistory)
	if len(s.AppliedPresets) > 0 {
		clean := make(map[string]AppliedPreset, len(s.AppliedPresets))
		for id, ap := range s.AppliedPresets {
			if id == "" || ap.Name == "" || (ap.Source != presetSourceBuiltin && ap.Source != presetSourceUser) {
				continue
			}
			clean[id] = ap
		}
		if len(clean) == 0 {
			s.AppliedPresets = nil
		} else {
			s.AppliedPresets = clean
		}
	}

	if s.Preview == nil {
		def := defaultPreviewConfig()
		s.Preview = &def
	} else {
		norm := normalizePreviewConfig(*s.Preview)
		s.Preview = &norm
	}

	// A check timestamp far in the future (hand edit, clock skew) would
	// throttle checks indefinitely; treat it as never checked.
	if s.UpdateLastCheckedAt.After(time.Now().Add(time.Hour)) {
		s.UpdateLastCheckedAt = time.Time{}
	}

	return s
}

// saveSessionState writes the state document with the same temp-sync-rename
// dance the settings document uses, so a crash mid-write cannot publish a
// torn file.
func saveSessionState(s SessionState) error {
	s.Version = stateVersion

	p, err := statePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(name)

		return err
	}
	// Flush to disk before the rename, so the rename cannot publish a file
	// whose contents are still only in the page cache.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)

		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)

		return err
	}
	// A state file is readable by the user, not secret, and CreateTemp makes
	// 0600, so the mode is set explicitly.
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)

		return err
	}

	// Retry briefly on Windows where antivirus or indexers can hold a
	// transient lock on the temp file or target during atomic replace.
	var renameErr error
	for attempt := range 4 {
		if renameErr = os.Rename(name, p); renameErr == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 15 * time.Millisecond)
	}
	os.Remove(name)

	return renameErr
}

// Sidebar width bounds are the resize handle's own range in the frontend, so a
// width the drag cannot produce cannot persist either.
const (
	minSidebarWidth     = 56
	maxSidebarWidth     = 280
	defaultSidebarWidth = 200
)

// searchHistoryMax bounds stored recent queries per library so state.json stays small.
const searchHistoryMax = 20

// normalizeSearchHistory trims whitespace, drops empties and case-insensitive
// duplicates, and caps the list to searchHistoryMax entries.
func normalizeSearchHistory(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, min(len(entries), searchHistoryMax))
	for _, raw := range entries {
		q := strings.TrimSpace(raw)
		if q == "" {
			continue
		}
		key := strings.ToLower(q)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
		if len(out) >= searchHistoryMax {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeSearchHistoryMap(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string][]string, len(src))
	for libID, entries := range src {
		id := strings.TrimSpace(libID)
		if id == "" {
			continue
		}
		clean := normalizeSearchHistory(entries)
		if len(clean) == 0 {
			continue
		}
		out[id] = clean
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// clampSidebarWidth bounds the persisted sidebar width to the handle's range.
func clampSidebarWidth(px int) int {
	if px < minSidebarWidth {
		return minSidebarWidth
	}
	if px > maxSidebarWidth {
		return maxSidebarWidth
	}

	return px
}

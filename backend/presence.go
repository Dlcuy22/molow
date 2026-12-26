// Discord Rich Presence bridge between player snapshot and discordrpc.

package backend

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/dlcuy22/molo"
	"github.com/dlcuy22/molo/meta"
	"github.com/dlcuy22/molow/internal/discordrpc"
)

// Discord application identity. The id is OngoPlayer's registered application
// for now; moving to a dedicated molo application is a change to these
// constants and the asset uploads, nothing else.
const (
	discordAppID = "1498082439925334108"

	// Registered asset keys, shown when a track has no cover or avatar of its
	// own. Reusing the Android client's asset names keeps the presence
	// recognisable across platforms.
	discordLargeAssetKey  = "ongoplayer"
	discordLargeAssetText = "molo"
	discordSmallAssetKey  = "ongoplayer_small"
	discordSmallAssetText = "molo"

	ytmWatchURL = "https://music.youtube.com/watch?v="
	projectURL  = "https://github.com/dlcuy22/molow"

	// discordIdleTimeout tears down the RPC session after five minutes away from playing.
	discordIdleTimeout = 5 * time.Minute
)

// DiscordStatus reports whether Discord presence is enabled and connected.
type DiscordStatus struct {
	Enabled   bool `json:"enabled"`
	Connected bool `json:"connected"`
}

type presenceManager interface {
	Start()
	Stop()
	Connected() bool
	Update(discordrpc.TrackInfo)
	Clear()
}

type imageUploader interface {
	GetImageURL(ctx context.Context, raw []byte) (string, error)
	GetImageURLByID(ctx context.Context, id string) (string, error)
}

// presenceState is the mutable half of the integration. It is kept in one
// struct so the guard covers the manager, the uploader and the track the last
// activity described.
type presenceState struct {
	mu       sync.Mutex
	enabled  bool
	manager  presenceManager
	uploader imageUploader

	// opMu serializes Start and Stop calls on manager so an async idle
	// disconnect cannot overlap a reconnect, disable, or shutdown.
	opMu sync.Mutex

	// lastPath is the reference of the track the current activity describes, so
	// a 4 Hz tick that changes nothing does no work.
	lastPath string

	idleSince        time.Time
	idleDisconnected bool
	now              func() time.Time
	resolveMeta      func(context.Context, string) (*meta.Meta, error)

	// wg tracks background art-resolution and connection-transition goroutines,
	// so shutdown waits for them instead of letting one touch a torn-down
	// engine. An Add is only ever made while manager is non-nil, and
	// stopDiscord clears manager and enabled under mu before waiting, so no Add
	// can race the Wait.
	wg sync.WaitGroup
}

func (p *presenceState) clockNow() time.Time {
	if p.now != nil {
		return p.now()
	}

	return time.Now()
}

func (p *presenceState) resolveTrackMeta(ctx context.Context, path string) (*meta.Meta, error) {
	if p.resolveMeta != nil {
		return p.resolveMeta(ctx, path)
	}

	return meta.Resolve(ctx, path)
}

func (s *PlayerService) syncPresenceConnection(mgr presenceManager) {
	s.presence.opMu.Lock()
	defer s.presence.opMu.Unlock()

	s.presence.mu.Lock()
	wantRunning := s.presence.enabled && s.presence.manager == mgr && !s.presence.idleDisconnected
	s.presence.mu.Unlock()

	if wantRunning {
		mgr.Start()
	} else {
		mgr.Stop()
	}
}

// initDiscord restores the remembered choice at startup. The toggle lives in
// the settings document, so the read is the document the service already
// holds. It runs after the engine exists, so turning presence on can
// immediately describe what is already playing.
func (s *PlayerService) initDiscord() {
	s.appSettingsMu.Lock()
	on := s.appSettings.Discord.Enabled
	s.appSettingsMu.Unlock()

	if on {
		if err := s.SetDiscordEnabled(true); err != nil {
			s.log.Warn("discord: could not restore enabled state", "error", err)
		}
	}
}

// persistDiscordEnabled records the choice in the settings document, so the
// toggle survives a restart like every other panel setting. It returns the
// write error so the caller can warn in its own words.
func (s *PlayerService) persistDiscordEnabled(on bool) error {
	s.appSettingsMu.Lock()
	s.appSettings.Discord.Enabled = on
	doc := s.appSettings
	s.appSettingsMu.Unlock()

	return saveAppSettings(s.log, doc)
}

// SetDiscordEnabled turns the integration on or off and remembers the choice.
func (s *PlayerService) SetDiscordEnabled(on bool) error {
	s.presence.mu.Lock()
	if on == s.presence.enabled {
		s.presence.mu.Unlock()

		return nil
	}

	if !on {
		mgr := s.clearPresenceLocked()
		s.presence.mu.Unlock()
		if mgr != nil {
			s.presence.opMu.Lock()
			mgr.Stop()
			s.presence.opMu.Unlock()
		}
		if err := s.persistDiscordEnabled(false); err != nil {
			s.log.Warn("discord: could not persist disabled state", "error", err)
		}
		s.log.Info("discord: presence disabled")

		return nil
	}

	mgr := discordrpc.New(discordrpc.Config{
		AppID:          discordAppID,
		LargeAssetKey:  discordLargeAssetKey,
		LargeAssetText: discordLargeAssetText,
		SmallAssetKey:  discordSmallAssetKey,
		SmallAssetText: discordSmallAssetText,
	}, s.log)
	// The live position and pause state are polled on every send, so a seek or
	// a pause is reflected without a fresh Update. The snapshot is the engine's
	// own view, so this stays correct across a decoder swap or a track change.
	mgr.GetPosition = func() int64 { return s.player.Snapshot().Position.Milliseconds() }
	mgr.GetDuration = func() int64 { return s.player.Snapshot().Duration.Milliseconds() }
	mgr.IsPaused = func() bool { return s.player.Snapshot().State == molo.Paused }

	if s.presence.uploader == nil {
		s.presence.uploader = discordrpc.NewImageUploader(s.art, s.log)
	}
	s.presence.manager = mgr
	s.presence.enabled = true
	s.presence.lastPath = ""
	s.presence.idleSince = time.Time{}
	s.presence.idleDisconnected = false
	s.presence.mu.Unlock()

	s.syncPresenceConnection(mgr)
	if err := s.persistDiscordEnabled(true); err != nil {
		s.log.Warn("discord: could not persist enabled state", "error", err)
	}
	s.log.Info("discord: presence enabled")

	// Describe whatever is already loaded, so enabling mid-track does not wait
	// for the next change.
	s.syncPresence(s.Snapshot())

	return nil
}

// DiscordStatus reports the integration's state for the settings UI.
func (s *PlayerService) DiscordStatus() DiscordStatus {
	s.presence.mu.Lock()
	mgr := s.presence.manager
	enabled := s.presence.enabled
	s.presence.mu.Unlock()

	return DiscordStatus{Enabled: enabled, Connected: mgr != nil && mgr.Connected()}
}

func (s *PlayerService) clearPresenceLocked() presenceManager {
	mgr := s.presence.manager
	s.presence.manager = nil
	s.presence.enabled = false
	s.presence.lastPath = ""
	s.presence.idleSince = time.Time{}
	s.presence.idleDisconnected = false
	return mgr
}

// stopDiscord tears the integration down at shutdown. It clears the enabled
// flag first, so no new art-resolution goroutine starts, then waits for the
// ones already running before stopping the manager.
func (s *PlayerService) stopDiscord() {
	s.presence.mu.Lock()
	mgr := s.clearPresenceLocked()
	s.presence.mu.Unlock()
	s.presence.wg.Wait()
	if mgr != nil {
		s.presence.opMu.Lock()
		mgr.Stop()
		s.presence.opMu.Unlock()
	}
}

// syncPresence pushes the current track to Discord when it changed. It is cheap
// on an unchanged tick: one comparison against the track the activity already
// describes. Artwork that needs the network is resolved on its own goroutine,
// so this never blocks the snapshot pump.
func (s *PlayerService) syncPresence(snap Snapshot) {
	s.presence.mu.Lock()
	mgr := s.presence.manager
	if mgr == nil {
		s.presence.mu.Unlock()

		return
	}

	playing := snap.State == "playing"
	reconnect := false

	if !playing {
		if s.presence.idleDisconnected {
			s.presence.mu.Unlock()

			return
		}
		now := s.presence.clockNow()
		if s.presence.idleSince.IsZero() {
			s.presence.idleSince = now
		} else if now.Sub(s.presence.idleSince) >= discordIdleTimeout {
			s.presence.idleDisconnected = true
			s.presence.lastPath = ""
			// Clear the cached track under mu so a reconnect for another track
			// cannot flash the previous one before async art resolves.
			mgr.Clear()
			s.presence.wg.Add(1)
			s.presence.mu.Unlock()

			s.logger().Info("discord: presence disconnected after idle timeout")
			go func() {
				defer s.presence.wg.Done()
				s.syncPresenceConnection(mgr)
			}()

			return
		}
	} else {
		s.presence.idleSince = time.Time{}
		if s.presence.idleDisconnected {
			s.presence.idleDisconnected = false
			reconnect = true
			s.presence.wg.Add(1)
		}
	}

	if reconnect {
		defer func() {
			s.logger().Info("discord: presence reconnecting on playback")
			go func() {
				defer s.presence.wg.Done()
				s.syncPresenceConnection(mgr)
			}()
		}()
	}

	// Nothing sounding is an empty presence, not a stale one.
	if snap.Path == "" || snap.Title == "" || snap.State == "stopped" {
		changed := s.presence.lastPath != ""
		s.presence.lastPath = ""
		s.presence.mu.Unlock()
		if changed {
			mgr.Clear()
		}

		return
	}

	if snap.Path == s.presence.lastPath {
		s.presence.mu.Unlock()

		return
	}
	s.presence.lastPath = snap.Path

	if isYTMRef(snap.Path) {
		large, small, album, smallReady, albumLoaded := s.immediateYTMArt(snap.Path)
		if snap.Album == "" && album != "" {
			snap.Album = album
		}
		// Publish immediately once cover and artist art are known locally so
		// streamed tracks never flash default application assets.
		ready := large != "" && smallReady
		needsThumbUpgrade := s.ytmProv != nil && s.ytmProv.http != nil && isYTMVideoThumb(large) && !isUpgradedYTMVideoThumb(large)
		needAsync := !ready || (snap.Album == "" && !albumLoaded) || needsThumbUpgrade
		if needAsync {
			// The Add is made under the same lock stopDiscord takes to clear the
			// manager, and stopDiscord clears it before waiting, so no Add can
			// race the Wait.
			s.presence.wg.Add(1)
		}
		s.presence.mu.Unlock()

		if ready {
			mgr.Update(presenceTrack(snap, large, small))
		}
		if needAsync {
			go func() {
				defer s.presence.wg.Done()
				s.resolvePresenceArt(snap)
			}()
		}

		return
	}

	// The Add is made under the same lock stopDiscord takes to clear the
	// manager, and stopDiscord clears it before waiting, so no Add can race the
	// Wait.
	s.presence.wg.Add(1)
	s.presence.mu.Unlock()

	// Local files upload embedded artwork to a temporary host, so publish text
	// immediately and attach the uploaded cover when the upload completes.
	mgr.Update(presenceTrack(snap, "", ""))

	go func() {
		defer s.presence.wg.Done()
		s.resolvePresenceArt(snap)
	}()
}

// topicSuffix is the tag YouTube's auto-generated artist channels carry. yt-dlp copies the
// channel name verbatim into the artist tag, so it is trimmed once at snapshot assembly.
const topicSuffix = " - Topic"

// trimArtistTopic drops a trailing " - Topic" from an artist credit. The match
// is case-insensitive and only the exact suffix is removed, so a real artist
// whose name merely contains the word is untouched. A name that would become
// empty is left as it was.
func trimArtistTopic(name string) string {
	trimmed := strings.TrimSpace(name)
	if len(trimmed) > len(topicSuffix) &&
		strings.EqualFold(trimmed[len(trimmed)-len(topicSuffix):], topicSuffix) {
		if base := strings.TrimSpace(trimmed[:len(trimmed)-len(topicSuffix)]); base != "" {
			return base
		}
	}

	return trimmed
}

// presenceTrack builds the activity from the snapshot, with the image fields
// supplied by the caller. Duration is carried as a fallback only: the manager
// prefers the live engine value, because the probe may not have answered when
// this snapshot was taken. It is a free function so the mapping is testable
// without a service.
func presenceTrack(snap Snapshot, largeImage, smallImage string) discordrpc.TrackInfo {
	artist := snap.Artist
	info := discordrpc.TrackInfo{
		Title:        snap.Title,
		Artist:       artist,
		LargeImage:   largeImage,
		LargeText:    snap.Album,
		SmallImage:   smallImage,
		SmallText:    artist,
		DurationMs:   snap.Duration,
		ActivityType: 2, // Listening
	}

	if isYTMRef(snap.Path) {
		id := ytmID(snap.Path)
		info.Buttons = []discordrpc.Button{
			{Label: "Listen on YouTube Music", URL: ytmWatchURL + id},
			{Label: "Visit molow", URL: projectURL},
		}
	} else {
		info.Buttons = []discordrpc.Button{
			{Label: "Visit molow", URL: projectURL},
		}
	}

	return info
}

// immediateYTMArt reads already-cached cover, artist avatar, and album metadata
// for a YouTube Music track without making network calls.
func (s *PlayerService) immediateYTMArt(ref string) (large, small, album string, smallReady, albumLoaded bool) {
	var (
		t  ytmTrack
		ok bool
	)
	if s.ytm != nil {
		t, ok = s.ytm.lookup(ref)
	}
	if !ok || t.ThumbnailURL == "" || t.ArtistID == "" {
		if cat, found := s.catalogYTMTrack(ref); found {
			if s.ytm != nil {
				s.ytm.put(cat)
				t, _ = s.ytm.lookup(ref)
			} else {
				t = cat
			}
		}
	}

	large = t.ThumbnailURL
	album = t.Album
	albumLoaded = t.AlbumLoaded

	switch {
	case t.ArtistThumbURL != "":
		small = t.ArtistThumbURL
		smallReady = true
	case t.ArtistID != "" && s.ytmProv != nil:
		if url, known := s.ytmProv.cachedArtistArt(t.ArtistID); known {
			small = url
			smallReady = true
			if url != "" && s.ytm != nil {
				s.ytm.setArtist(ref, t.ArtistID, url)
			}
		}
	case t.AlbumLoaded && t.ArtistID == "":
		smallReady = true
	}

	return large, small, album, smallReady, albumLoaded
}

// ytmFallbackThumbURL returns the deterministic YouTube still URL for ref when
// neither the catalogue index nor loadSong supplied a cover URL.
func ytmFallbackThumbURL(ref string) string {
	id := ytmID(ref)
	if id == "" {
		return ""
	}

	return "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
}

// resolvePresenceArt resolves the cover, avatar and album for a track, then
// re-sends the activity. It runs off the pump; a failure leaves the existing
// presence in place rather than clearing it.
func (s *PlayerService) resolvePresenceArt(snap Snapshot) {
	parent := s.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	var large, small string
	if isYTMRef(snap.Path) {
		if s.ytmProv != nil {
			t := s.ytmProv.hydrateSongMeta(ctx, snap.Path)
			large = t.ThumbnailURL
			if snap.Album == "" && t.Album != "" {
				snap.Album = t.Album
			}
			small = s.ytmProv.artistArtFor(ctx, snap.Path)
		}
		if large == "" {
			large = ytmFallbackThumbURL(snap.Path)
		}
		if s.ytmProv != nil && isYTMVideoThumb(large) {
			if upgraded := s.ytmProv.resolveBestThumbURL(ctx, large); upgraded != "" && upgraded != large {
				large = upgraded
				if s.ytm != nil {
					s.ytm.put(ytmTrack{ID: ytmID(snap.Path), ThumbnailURL: upgraded})
				}
			}
		}
	} else {
		large = s.coverURL(ctx, snap)
	}

	s.presence.mu.Lock()
	mgr := s.presence.manager
	// A track change or idle disconnect while this was in flight makes the
	// result stale; the newer syncPresence already owns the activity.
	stale := s.presence.lastPath != snap.Path || s.presence.idleDisconnected
	s.presence.mu.Unlock()
	if mgr == nil || stale {
		return
	}

	mgr.Update(presenceTrack(snap, large, small))
}

// coverURL returns the large image Discord should draw. A remote track uses its
// catalogue cover URL directly; a local file's embedded cover is uploaded to a
// temporary host, because Discord will not fetch a local path.
func (s *PlayerService) coverURL(ctx context.Context, snap Snapshot) string {
	if isYTMRef(snap.Path) {
		if t, ok := s.ytm.lookup(snap.Path); ok {
			return t.ThumbnailURL
		}

		return ""
	}

	s.presence.mu.Lock()
	up := s.presence.uploader
	s.presence.mu.Unlock()
	if up == nil {
		return ""
	}

	var raw []byte
	if s.player != nil {
		// Read the live engine snapshot and confirm it is still the same track, so
		// a change mid-resolution cannot attach the next track's cover to this one.
		live := s.player.Snapshot()
		if live.Path != snap.Path {
			return ""
		}
		raw = live.Meta.Tags.Cover
	}

	if snap.CoverID != "" && s.art != nil {
		url, err := up.GetImageURLByID(ctx, snap.CoverID)
		if err != nil {
			s.logger().Debug("discord: cover upload failed", "error", err)

			return ""
		}
		if url != "" {
			return url
		}
	}

	// The engine emits TrackChanged before its async tag resolver finishes, so
	// read the local file's tags directly when the snapshot has no cover yet.
	if len(raw) == 0 && snap.Path != "" && !isNavidromeRef(snap.Path) {
		if m, err := s.presence.resolveTrackMeta(ctx, snap.Path); err == nil && m != nil {
			raw = m.Tags.Cover
		}
		if s.player != nil && s.player.Snapshot().Path != snap.Path {
			return ""
		}
	}
	if len(raw) == 0 {
		return ""
	}

	// The uploader hashes these bytes, so the same album cover across many
	// tracks is uploaded once and reused while its link stays alive.
	url, err := up.GetImageURL(ctx, raw)
	if err != nil {
		s.logger().Debug("discord: cover upload failed", "error", err)

		return ""
	}

	return url
}

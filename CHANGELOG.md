# Changelog

All notable changes to MoLow are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
While the major version stays at 0, a minor release may break the settings file
without a deprecation cycle.

## [Unreleased]

### Added

- Seek buffer on progress bar.
- Audio format & quality in Fullscreen player.
- Visit multi artist (comma separated) support.
- Multiple app open guard.

### Changed

- Better loading handling for YouTube Music and Navidrome.

### Fixed

- Fix flaky Recently played.
- Fix and standardized spacing in Fullscreen player.
- Fix mismatched artist on YouTube Music.
- Fix overlay missing next track cover for unviewed queue and Up Next tracks.

## [0.11.0] - 2026-12-30

### Added

- Personalized Home shelves across YouTube Music, Navidrome, and local
  libraries based on listening history, likes, and skips.
- Navidrome Up Next (Radio) suggestions blending similar server tracks with
  personal taste and offline cache support.
- Up Next reordering (single and multi-select drag), drag-into-queue, and
  play transition animations.
- New dedicated Search Page (sidebar item).
- New redesigned Settings modal.
- [EXPERIMENTAL] Immersive theater MV: uses a blurred copy of the video stream
  as the background and blends the main player into the view.
- [EXPERIMENTAL] Search MV for a YouTube Music track.
- YouTube Music guest account type.
- Per-tab search and sort controls across library tabs.
- `Copy link` action in the track context menu, including queue and Up Next
  tracks.
- Stock and random cached backdrop images for the Settings previews.
- `CTRL + P` track preview support for YouTube Music tracks.
- In-app update progress UI and toast actions.
- Linux self-update support and nightly Linux packaging.
- Simple UI support for Linux (GTK4 purego).

### Changed

- Home `Most played` grid expands vertically up to 4 rows on overflow.
- Up Next loading indicator uses a centered inline spinner.
- Moved detailed Acknowledgements out of [README.md](README.md) into
  [NOTICE](NOTICE), adding credit for Mochy Desktop.
- Standardized colors, hover states, shadows, and animations across the UI.
- Removed the cookie header paste field from the create library modal.
- Removed duplicate tracks between Home Speed Dial and Recently Played.
- Reduced wasted redraws while smooth-scrolling long track lists.
- Tinted debug log lines blue.
- Centered loading spinners on the Search page.
- Significantly reduced memory usage across the app by fixing player memory
  leaks, loading Library grids on demand, freeing unused background views and
  visual effects while in the full-screen player or minimized, trimming video
  pre-buffering, and using lighter cover art scaling.

### Fixed

- Navidrome playlist creation now sets the signed-in owner and private
  visibility.
- Window resize cursors no longer stick across drags on Windows.
- Inline video fullscreen button in Album Player now hides when the cursor
  goes idle.
- Plain-clicking anywhere on a track row plays the track; selection now
  requires `Shift`, `Ctrl`, or `Meta` (click or drag).
- Search page keeps its state on return and displays saved thumbnails for
  recent results.
- Prevented edge shelf cards in Home from clipping when zoomed on hover.
- Video thumbnails now request higher-resolution artwork, and failed artwork
  fetches stop retrying after a fixed limit.
- Trimmed the ` - Topic` suffix from Up Next artist names in Automix.
- In immersive theater mode: zoomed past baked letterbox bars, kept the
  layout active when lyrics are hidden, cleared space when the queue is open,
  and removed the buffering backdrop.
- Persisted the applied EQ preset and fixed the presets folder path on Windows.
- Paced YouTube Music stream refusal retries before rotating the session.
- Fixed the Linux updater to ignore package archives when matching release
  assets.
- Fixed the GTK program name in Simple UI on Linux.
- Terminated idle WebKit processes when closing the window on Linux.
- Kept playback controls and track metadata above the video in immersive
  theater mode so the like button is no longer clipped.
- Right-clicking an unselected track row opens its context menu without
  selecting the row.
- Added `Clear queue` to each queued track's context menu.
- Moved the scrollbar in the `Add to playlist` submenu into its own space so
  it no longer overlaps playlist counts.
- Virtualized rows in the docked Queue window to match the Album Player queue.
- Smoothed the transition between cover art and immersive theater video mode
  and removed the thin vertical seam along the blended video edge.
- Reduced memory spikes during YouTube Music search and library sync by
  requesting matching thumbnail sizes directly from YouTube's CDN (skipping
  double decoding and resizing) and limiting how many artwork resizes run at
  once.

## [0.10.0] - 2026-12-20

### Added

- Windows-only always-on-top now-playing overlay: a click-through HUD in the
  top-right corner of the active monitor with the current track, cover art,
  six-band visualizer, and up-next row. Toggle it from Settings, the tray menu,
  or `Ctrl+Alt+O`; card background opacity is a 0 to 100% setting that updates
  the live overlay without respawning.
- Play history: plays are recorded locally once 30 seconds have been listened,
  with a paginated History tab per library for playing, deleting, and
  context-menu actions on entries. YouTube Music history imports automatically
  when signed in, sharing plays to YouTube Music reports tracks to the
  signed-in account, and new Pause listening history and Share plays with
  YouTube Music settings control both.
- Multi-track selection across libraries and playlists: select rows in display
  order to play, queue, add to a playlist, batch like/unlike (paced up to 50
  changes per action with rollback on failure), or download/remove downloads.
- Queue multi-select and group drag-to-reorder across both the Album Player
  queue and docked Queue window: select queue rows with `Shift+drag` (or
  `Shift`/`Ctrl+click`), hold and drag any selected row after releasing
  `Shift` to merge selected tracks into one animated tile and drop them
  together, remove selected tracks via the selection bar, right-click menu, or
  `Delete`/`Backspace`, and execute batch moves and removals atomically via
  `MoveQueueIndices` and `RemoveQueueIndices`.
- Persistent offline downloads and a per-library Downloaded auto playlist:
  download single remote tracks to `Music/MoLow` or albums and playlists to
  `Music/MoLow/<name>` with embedded metadata and cover art via the new
  `dlcuy22/tag` module (including WebM-to-Ogg Opus remuxing, audio duration
  probing, cached/single-copy reuse, and live download progress toasts).
- Catalogue Tracks tab sorting and filtering before pagination: sort by title,
  artist, album, duration, year, added, liked, or cached state, and filter by
  search text, liked tracks, or offline availability.

### Changed

- Library Albums tab now pages and virtualizes its grid, loading 60 albums at a
  time as it scrolls.
- Album and playlist cards resolve missing covers when they scroll into view,
  letting the backend download and record the artwork on demand.
- Card interactions were reworked: tiles lift and press, cover frames zoom on
  hover, card play buttons slide in, and album and video artist credits open
  the artist view.
- Starting playback mid-list in playlists and YouTube Music artist views now
  preserves the full surrounding list in the queue while single clicks in
  History and the Tracks tab still queue only the chosen track.
- The library refresh button now displays live sync progress, completion
  status, and retry feedback on scan or sync failures.
- Track row hover uses the shared `row-hover` token across Home, Library,
  playlists, and YouTube Music artist views.
- Artist " - Topic" suffix trimming moved from individual surfaces to snapshot
  and queue row assembly, so every surface receives the trimmed name.
- Automatic playback cache now defaults to 1 GB (moved `Unlimited` after
  `4 GB` in Settings) and is tracked separately from persistent Downloaded
  files.
- Plain left-click drag anywhere on a queue row reorders tracks again, while
  `Shift+drag` selects a range across both queues and Up Next.
- Multi-track selection bar now pops in and slides out with toast-style motion.
- Dependencies: `molo` v1.6.0, `dlcuy22/tag` v0.1.0, and `ytm-go` v1.13.0.

### Fixed

- Album and playlist cover lookups cache only successful results, so a miss
  retries on the next request instead of staying blank for the session.
- YouTube Music queue rows without cached metadata hydrate in the background
  once per ref, filling in title, artist, and cover after the queue appears.
- Linux purego builds now set the GTK4 window icon name under Wayland.
- Audio effect pipeline stages and parameters now persist in session state and
  restore across restarts, skipping unavailable stages cleanly.
- Batch playlist additions filter out tracks already in the playlist first so
  all-duplicate requests report the existing playlist instead of a false
  success toast.
- YouTube Music play-history reporting resolves `signatureTimestamp` and falls
  back when `/player` omits a playback tracking URL instead of failing with
  `invalid playback tracking URL: `.
- Play-history recording no longer stores unscoped remote tracks under a
  mismatched remote library, and remote sync prunes any existing cross-kind
  rows.

## [0.9.0] - 2026-12-16

Note: The YouTube Music home overhaul lands in this release. Navidrome and
local libraries still build their home from the catalogue for now; the
direct treatment follows.

### Added

- HomePage overhaul for YouTube Music: the home feed is fetched directly
  from YTM and laid out by the backend into shelves (hero mix, Speed dial,
  Albums for you, Music videos for you, and Forgotten favorites when
  present), cached per session and library with an explicit refresh and a
  dismissible fallback banner when the fetch fails.
- Split Play all button with queue actions (Play, Add to next, Add to
  Queue, Clear current queue and play) on Home shelves and in the
  playlist view.
- Smooth wheel scrolling: spring-based smoothing unified on Home and
  Library, extended to the playlist track list and the YTM artist view.
- First-open loading gate and centered empty states on Home, plus a
  dedicated fresh-install welcome view when there are no libraries yet.
- Filled sidebar icons for the active page, sized by one shared constant
  that holds at minimum sidebar width.

### Changed

- Scrollbars unified on the shared ScrollBar component on every vertical
  scroller: it appears on hover, lingers 4s after leaving, fades when the
  mouse is idle, and only goes wide when hovering the scrollbar itself.
  The lyrics column intentionally keeps no visible scrollbar.
- UI sans-serif typeface changed from Inter to Figtree (400/500/600/700);
  DESIGN.md updated to match.
- Card play buttons on albums and videos now use PlayButton's rounded
  play glyph.
- Dependencies: ytm-go v1.11.0 (speed-dial lockup parsing and home feed
  shelf metadata).

### Fixed

- Queue rows built from Home now carry title, artist, and cover
  immediately instead of staying blank until the track plays.
- YTM artist names no longer show the "- Topic" suffix in the dock,
  queue, and home tiles; the trim happens in the backend so existing
  catalogue rows heal without a migration.
- Hero shelf drags no longer snap backwards at the ends.
- Playlist track list scrollbar no longer overlays the duration column.

## [0.8.0] - 2026-12-15

Note: Welp, definitely not too many features since 0.7... (I can't help myself). I have this habit of holding version number.

### Added

- Cached Tracks auto playlist per library, with a metadata pair stored per cached track.
- Accelerated volume stepping while volume keys are held, with volume step, acceleration toggle, and ramp settings.
- Automatic retry with backoff when YouTube Music cannot be reached, plus a centered modal explaining the failure.
- Up Next queue UI with auto mix controls, context menus, and fullscreen video. Album player video streams over an HTTP range proxy, with an error modal when YouTube flags the IP address.
- Lyrics switcher and provider presets.
- Virtualized tracks view with adaptive grid and overlay scroll, YouTube Music artist avatars in the Artists tab, and scroll position remembered per library and tab.
- Anonymous YouTube Music search setting.
- Playlist creation from the sidebar.
- Seek buffering spinner and download progress, and a copyable track title in the player and dock.
- Shortcuts modal on Ctrl+/ with expanded shortcuts, unified repeat shortcut, and toasts for repeat and shuffle toggles.
- Tray mode that destroys the main window, and a setting to minimize to tray or exit on close.
- Settings About tab with nightly update controls, a staged Simple UI updater, and the Windows Simple UI subprocess bundled in the NSIS installer and nightly zip.
- Watch-mem timeline tool, and nightly builds published as per-build dev releases.

### Changed

- Hydration and sync cost: stage 1 tick TTL gate, stored cover reuse with lazy Liked Music cover resolution, batched catalogue reads and writes, an index on playlist entries by track, orphan pruning once per pass instead of per playlist, and one ready event per batch pass instead of per playlist.
- Spectrum frames now stream over a binary loopback websocket.
- Playback and playlist caches bounded with LRU eviction, cover URLs deduplicated across path queries, playback and queue snapshots split so UI ticks stay inline, video chunks no longer cached, and hidden video pipelines released when not shown.
- Dependencies: Wails v3.1.0, molo v1.5.0, and ytm-go v1.9.2.
- CI: one combined test and build job per platform, Linux image and build artifact caching, and nightly version minting with binary stamping.

### Fixed

- Lyrics queue prefetch anchored to the next three tracks instead of walking the whole queue, cancelled lyric chains fenced, and empty-title lookups guarded.
- Queue drag initiation, arrow keys reordering the queue, drag scroll anchoring and post-open autoscroll, row key stability, and the queue toggle staying clickable while the queue is open.
- Navidrome sync progress ordering and redundant cover downloads.
- Catalogue order preserved across syncs.
- Discord Rich Presence race on presence and cover upload.
- Context menu submenu clicks and translucent styles.
- Seekbar focus no longer steals volume key input, and the video fullscreen toggle is guarded against key repeat.
- Linux WebKitGTK video proxy and sync workarounds.
- Stale tray icons left by killed instances swept on startup.
- Cached track download timestamps strictly increasing, and missing album covers downloaded for cached tracks.

## [0.7.0] 2026-12-1

Note: Well, I've done it again. I shipped too many features in one release. Nevertheless, the project has become more usable than before. Thanks a lot to all of my beta testers and contributors for the feedback and contributions, I really appreciate it.

### Added

- Multi-source remote libraries with per-library authentication, manual refresh, watched source sync, and a header sync activity popover.
- Encrypted YouTube Music sign-in with two-way playlist import/sync, plus Navidrome library support.
- Lyric translation and Unison lyrics provider, with background prefetching for upcoming queue tracks and persistent translation settings.
- Dedicated artist views (local and YouTube Music) with redesigned headers, album years, and drag-scroll shelves.
- Album player tools pill and virtualized queue pane with cover bars, playlist submenu, and context menu actions.
- Top sidebar library switcher, pin and make-default library actions, card hover play buttons, dock cover expand overlay, and `F11` fullscreen shortcut.
- Settings to center the fullscreen player when no lyrics exist, toggle player tools, and disable level meters in the effects window.
- Discord Rich Presence 5-minute idle disconnect and automated CI/nightly builds for Windows and Linux.

### Changed

- Switched license to `GPL-3.0-only`.
- Improved playback and lyric smoothness with progressive stream decoding, monotonic lyric timing, karaoke sweep, and unified repeat persistence.
- Optimized rendering and caching with bucketed DPR-snapped thumbnails, blurred cover backdrops, batched spectrum canvas bars, and compositor-driven level meters.
- Scoped sign-in/out menus and banners to YouTube Music libraries.

### Fixed

- Hardened session state persistence, Navidrome URL validation/credential locking, and Windows SMTC pointer cleanup.
- Fixed YouTube Music stream container probing, duration preservation, queued track cover materialization, and dock like syncing.
- Fixed lyric hold timing, italic romaji rendering, tab focus locking, and sidebar icon alignment.

## [0.6.0] - 2026-11-23

Note: There are still some features, such as YouTube Music integration and login, that are still WIP in this version. Because there are already too many features I shipped and I care about the project's hygiene, I'm releasing this version with some features still WIP. This is one of the reasons why I don't want to release an executable or setup before the project reaches a stable version. I just don't want to bear the responsibility toward users for breaking changes I introduce.
I make this software purely as a hobby and passion; I am not getting paid, nor am I obligated to.

### Added

- Virtual libraries: create and edit libraries with a name and optional description without tying them to a folder, import local folders or YouTube Music tracks and playlists into any library, and keep likes synced across libraries.
- Dedicated playlist view with artwork, track count, total duration, sorting options, and live play/pause toggle.
- Right-click context menus for tracks, albums, playlists, and libraries, sidebar library cards with 2x2 cover mosaics, and an Effects shortcut in the sidebar.
- Local track cache for streamed YouTube Music songs with instant replays and seeking, plus cache size limit (Off to 4 GB) and Clear cache controls in Settings ▸ Stream.
- YouTube Music radio mix queueing alongside playlists and tracks.
- Japanese lyric romanization (Hepburn romaji) with optional word spacing and word-by-word karaoke sweep in Settings ▸ Playback ▸ Lyrics, a PetitLyrics timing offset, and a lyrics loading indicator in the album player.
- Log file settings to write logs to disk, pick a log folder, switch log levels, and clear the log file.

### Changed

- Artwork now loads over local HTTP instead of base64 copies, search thumbnails stay in memory only, unused artwork is cleaned up on startup, and Windows caches now live under local AppData.
- Library scans skip re-reading tags for unchanged files and keep numbered tracks in folder order.
- Lyric sweeps run on an interpolated clock with isolated repaints, album backdrops reuse cached colors, and the settings panel fades while adjusting live sliders.
- Config files moved to the `molow` folder, remembering the Discord Rich Presence toggle, volume, and sidebar width across restarts.

### Fixed

- Discord Rich Presence shows real album covers and artist avatars for streamed tracks immediately instead of flashing default icons, drops stale connections cleanly, and prints console updates without delay.
- Independent per-library file ownership prevents removing one library from emptying playlists in another, and rapidly created playlists no longer collide on Windows.
- Catalogued YouTube Music tracks reuse their cached cover art across restarts.
- Settings row spacing and optical centering of the playlist play button.

## [0.5.0] - 2026-11-14

### Added

- A frame-rate dial for the visualizer: 30, 60, 120 or 180 frames a second,
  drawn as a slider over its stops. Changing the rate reschedules the analysis
  pump without rebuilding the transform, so the display keeps its live window,
  and the pause and scale motion stay the same in wall time at any rate.
- A visualizer delay setting: the strip renders ahead of what the speakers
  output by the analysis window's lead, so a small delay (25 ms by default)
  lines the bars up with the sound.
- Arrow keybinds: Right and Left nudge the seek position, Up and Down step the
  volume.
- A one-shot action reports itself through a toast: saving an effect preset,
  clearing the fetched lyric cache, and the like confirm what they did.
- A way to clear the fetched lyric cache from the Lyrics group, so sheets
  gathered from a provider can be fetched again from scratch.
- The debug console tints its levels, collapses repeated lines and matches the
  Wails CLI's timestamp style, so a `MOLOW_DEBUG` run reads like the rest of
  the toolchain.

### Changed

- The pumps idle when nothing is drawing: a minimised main window or a closed
  album player stops the spectrum pump, a closed effects window stops the
  effect meters, and an unmounted display no longer costs the transform, the
  bridge and the repaint. Measured on Windows, an idle tree drops from about
  11 % CPU to about 3 %.
- The seek bar's fill glides as a compositor transform instead of a width
  transition, so playing no longer re-runs layout for every animation frame.
- The settings panel groups its controls into section-labelled groups.
- The toast cards were reworked: each message is its own card, stacked with
  its own id and lifetime.
- The packaging metadata is rebranded to molow.
- The thin scrollbar takes its colour through `scrollbar-color` instead of a
  custom-painted thumb.
- The sliders no longer paint their focus ring; a control's own state carries
  the feedback.
- The main window opens 100 px wider.
- Icons import from their deep paths, which trims the bundle the webview has
  to load.

### Fixed

- A YouTube Music stream refusal rotates the stored session instead of failing
  the track, so an expired cookie set recovers on the next play.
- A shared artist tail no longer matches every track in the folder: lyric
  sidecars resolve against the track's own stem first.

## [0.4.0] - 2026-11-11

### Added

- A lyric provider chain in `internal/lyrics`: PetitLyrics, BetterLyrics,
  LyricsPlus, Kugou and LRCLIB, all on by default and each toggled in a new
  Lyrics group under Playback. The first provider that answers with a sheet
  wins, and the sheet is written as a sidecar, so the next play reads it from
  disk.
- Word-synced lyrics: a sheet that carries per-word marks is drawn word by word,
  and a sheet with only line timing still plays line by line.
- A save location for the sheets a provider returns: a `lyrics/` folder beside
  the track or the `.lrc` next to the file, with the YouTube Music cache in a
  folder of its own.
- Two visualizer layouts: Full draws 256 points across the whole album sheet,
  Minimal keeps the 72 px strip at 150. The layout is stored apart from the
  on/off switch, so turning the visualizer back on restores the chosen one.
- `MOLOW_DEBUG` raises the log level to debug for a run, so the lines below INFO
  reach the log.

### Changed

- Artwork thumbnails decode at 512 px on the longest side instead of 320, which
  keeps the now-playing tile crisp above 1x display scaling.
- A YouTube Music thumbnail takes the largest still the video offers instead of
  a fixed size.
- The browser focus outline no longer draws, since it appeared around the whole
  settings dialog as soon as Ctrl+I focused the panel; a control's own state
  carries the feedback.

### Fixed

- Escape closes only the topmost surface. The settings panel and the command
  palette take the press first, so the album player no longer minimizes under an
  open dialog.

## [0.3.0] - 2026-11-10

### Added

- YouTube Music lyrics: lyrics resolve for streamed tracks, fetched from the
  stream through a new `ytm_lyrics` module.
- A visualizer on the album player: the app's spectrum pump draws a 72 px strip
  in the foreground colour at half opacity over the artwork gradient, hidden
  when the visualizer switch is off.
- A vertical slide for the album player: the sheet glides up when opened and
  back down when minimized (340 ms ease, disabled under reduced motion).
- Clickable lyrics: every timed line is a seek control that jumps the track to
  that second, and the lyric column scrolls freely, gliding back to the sung
  line two seconds after the browsing stops.
- The pointer fades out over the album player when the mouse rests for two
  seconds; any input brings it back.
- A playback setting "Play/Pause control style": the dock's inverted disc
  (Default) or the album player's bare glyph (Simple), persisted in the
  settings file.

### Changed

- Lyrics without timestamps are rejected on load instead of rendering unplayed
  lines.
- The album player matches the design: a bare 32 px play glyph, dock-style
  hover tiles, a marquee title, and the seek rail and artist name dimmed to the
  frame's 27 % and 56 % opacities.
- The sidebar's Home, Search, Library and Settings rows take the same hover
  tint as the rest of the app.
- The album player's seek bar caps are flattened and shaped by a single clip
  edge, so filling and track never mismatch at high zoom.
- The app identity is MoLow, "music player and library manager", in the
  window, the about box and the bundle metadata; dependencies upgraded (ytm-go
  1.6.0).

### Fixed

- The dock's seek hover no longer fires from the rest of the dock: the thickened
  progress line now reacts only to the bar's own hit field, not to the cover
  thumb or title.
- The README carries current screenshots of the library and now playing views.

## [0.2.0] - 2026-11-10

### Added

- The library overhaul: a SQLite catalogue at `<config>/molo/library.db`, a
  folder scanner with file identity, full-text search, likes and playlist rows,
  and the `Libraries`, `LibraryFeed`, `LibrarySearch`, `SetLiked` and playlist
  bindings from `docs/plan/library-overhaul.md`.
- A rebuilt interface that follows `DESIGN.md`: sidebar, content and dock, with
  Home, Library and the full album player. Work Sans, Inter, Noto Sans and Noto
  Sans JP ship with the frontend.
- The queue window: opened from the dock, unpinned or pinned, with drag
  reordering that keeps the playing track by identity (`MoveQueue` in the
  engine) and a vertical ease-in-out open.
- Lyrics: sidecar `.lrc` beside the track or in a `lyrics/` folder, matched with
  a leading track index removed, with bilingual pairs and translation files.
- Cover-derived album player gradients, ported from
  `tools/dominant_color/dominant_color.py` into `internal/color`.
- A draggable progress bar in the dock, the floating bar and the album player,
  with a hover-revealed thumb; docked bars put it on the edge facing the content.
- A marquee dock title, shown only when the name does not fit before the
  transport.

### Changed

- The window plane is `bg-dark` (`#131315`); the dock and sidebar are `bg` and
  panels are `surface`, in the order `DESIGN.md` defines.
- `app.css` keeps every colour in HSL and adds the four bundled faces, the
  radius scale (4/6/8/16) and the panel shadows.
- Dock controls have hit areas larger than their glyphs, scale on hover, and the
  toggles and icon buttons take the same rounded tile as the like button.
- The volume rail reveals its thumb only on hover or keyboard focus, like the
  progress bar.

## [0.1.0] - 2026-11-06

First release.

### Added

- Playback of MP3, FLAC, WAV, Opus (`.opus`, `.ogg`), AAC (`.aac`), M4A/MP4, and
  Ogg Opus in WebM/Matroska. Every format is resampled to 48 kHz stereo float32
  before the audio device, so one stream serves every track.
- Local playback from a single file, a whole folder, or files dropped on the
  window, with a persistent queue and a hover-revealed seek bar.
- YouTube Music streaming with cookie-based sign-in, session restore across
  launches, account and channel switching, and playlist import.
- Equalizer built on RBJ biquads, with presets, a fader panel, ballistic level
  meters, and on-demand bands.
- A Lua effects API, with bundled Go and Lua effects.
- Spectrum visualizer, shuffle and repeat modes, and space as a play/pause key.
- System media integration through MPRIS2 on Linux and SMTC on Windows.
- Builds for Linux, Windows, and macOS, plus a server build that runs the same
  backend as an HTTP server.

[Unreleased]: https://github.com/Dlcuy22/molow/compare/v0.11.0...HEAD
[0.11.0]: https://github.com/Dlcuy22/molow/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/Dlcuy22/molow/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.9.0
[0.6.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.6.0
[0.5.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.5.0
[0.4.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.4.0
[0.3.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.3.0
[0.2.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.2.0
[0.1.0]: https://github.com/Dlcuy22/molow/releases/tag/v0.1.0

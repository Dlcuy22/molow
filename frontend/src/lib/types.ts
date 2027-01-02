// Types shared by the library pages. They mirror the Go library contract in
// docs/plan/library-overhaul.md. The store maps bindings into these shapes, so
// a component never imports a generated model directly.

export interface ArtistRef {
  name: string;
  id?: string;
}

export interface Track {
  cached?: boolean;
  ref: string;
  libraryId: string;
  nativeId: string;
  title: string;
  artist: string;
  artists?: ArtistRef[];
  album: string;
  albumArtist?: string;
  durationMs: number;
  coverId: string;
  imageUrl?: string;
  liked: boolean;
  flags: number;
  /** Track number in its album, when the tags carry one. */
  trackNo: number;
  /** Release year when the library source or file tags carry one. */
  year?: number;
}

export interface HistoryEntry {
  id: number;
  ref: string;
  libraryId: string;
  title: string;
  artist: string;
  album: string;
  coverId: string;
  imageUrl?: string;
  durationMs: number;
  /** Play time as unix seconds. Imported upstream rows carry their bucket start. */
  playedAt: number;
  playedMs: number;
  completed: boolean;
  origin: string;
  /** Upstream shelf label for imported rows, such as "Today". */
  remoteLabel?: string;
}

export interface HistoryResult {
  entries: HistoryEntry[];
  total: number;
}

export interface Album {
  /** Stable grouping key: library id plus album name plus album artist. */
  id: string;
  libraryId: string;
  name: string;
  artist: string;
  artists?: ArtistRef[];
  coverId: string;
  imageUrl?: string;
  songCount: number;
  durationMs: number;
  year: number;
}

export interface Artist {
  id: string;
  libraryId: string;
  name: string;
  coverId: string;
  imageUrl?: string;
  subtitle?: string;
  songCount: number;
  albumCount: number;
  /** Remote browse id for a real profile picture; empty for local artists. */
  browseId?: string;
}

export interface YtmVideo {
  id: string;
  title: string;
  subtitle?: string;
  durationMs?: number;
  coverId?: string;
  thumbnailUrl?: string;
  track?: Track;
}

export interface YtmArtist {
  id: string;
  name: string;
  description?: string;
  bannerUrl?: string;
  coverId?: string;
  subscriberText?: string;
  subscribed?: boolean;
  topSongs: Track[];
  albums: Album[];
  singles: Album[];
  videos: YtmVideo[];
  relatedArtists: Artist[];
}

export interface Playlist {
  id: string;
  libraryId: string;
  name: string;
  description: string;
  remoteId?: string;
  sourcePath?: string;
  watched?: boolean;
  owned?: boolean;
  virtual?: boolean;
  trackCount: number;
  coverIds?: string[];
  creator?: string;
  coverId?: string;
  imageUrl?: string;
  customCover?: boolean;
  album?: Album;
  artist?: Artist;
}

export type ShelfLayout = "list" | "grid" | "hero" | "grid2" | "row" | "speeddial";
export type ShelfKind = "tracks" | "albums" | "artists" | "playlists" | "videos" | "speeddial";

export interface SpeedItem {
  title: string;
  imageUrl?: string;
  track?: Track;
  playlist?: Playlist;
  album?: Album;
}

export interface Shelf {
  id: string;
  title: string;
  subtitle: string;
  layout: ShelfLayout;
  kind: ShelfKind;
  playAll?: boolean;
  ranked?: boolean;
  items: Track[];
  albums: Album[];
  artists: Artist[];
  playlists: Playlist[];
  videos: YtmVideo[];
  speedItems: SpeedItem[];
  cursor?: string;
  total?: number;
}

export interface Page {
  shelves: Shelf[];
  cursor: string;
  directFailed?: boolean;
}

export interface LibraryInfo {
  id: string;
  kind: string;
  name: string;
  description: string;
  root: string;
  roots: string[];
  coverId: string;
  customCover?: boolean;
  logoCovers: string[];
  status: string;
  message: string;
  capabilities: string[];
  trackCount: number;
}

/** LyricWord is one sung segment of a word-synced line, in milliseconds.
 *  romanized is the same word in Hepburn romaji, a slice of the line's
 *  romanized text, and is absent when the sheet has not been romanized. */
export interface LyricWord {
  text: string;
  romanized?: string;
  startMs: number;
  endMs: number;
}

export interface LyricBackground {
  text: string;
  words?: LyricWord[];
}

export interface UnisonCredit {
  videoId?: string;
  submitter?: string;
  submitterKey?: string;
}

export interface LyricLine {
  timeMs: number;
  text: string;
  translation: string;
  translationLang?: string;
  romanized?: string;
  words?: LyricWord[];
  agent?: string;
  background?: LyricBackground;
}

export interface Lyrics {
  lines: LyricLine[];
  synced: boolean;
  source: string;
  provider?: string;
  language?: string;
  unison?: UnisonCredit;
}

/** Accent is one ranked colour from the cover, as the album player needs it. */
export interface Accent {
  hex: string;
  fraction: number;
  luma: number;
}

export const FLAG_PLAYABLE = 1 << 0;
export const FLAG_LIKEABLE = 1 << 1;
export const MAX_BATCH_LIKES = 50;
export const FLAG_PLAYLIST_ADDABLE = 1 << 2;
export const FLAG_SAVED = 1 << 3;

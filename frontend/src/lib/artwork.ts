export type ArtBucket = 64 | 128 | 256 | 512;

const ART_BUCKETS: readonly ArtBucket[] = [64, 128, 256, 512];
const GOOGLE_ART_HOST = /(?:^|\.)(?:googleusercontent\.com|ggpht\.com)$/i;
const GOOGLE_SIZE_SUFFIX = /=(?:w\d+-h\d+|s\d+)([^/?#]*)(?=[?#]|$)/;
const YTIMG_STILL_URL =
  /^(https?:\/\/(?:[^/]+\.)?ytimg\.com)\/vi\/([^/?#]+)\/(?:maxresdefault|sddefault|hq720|hqdefault)\.(?:jpg|webp)(?:[?#].*)?$/i;

export function deviceDpr(): number {
  if (typeof window === "undefined") {
    return 1;
  }
  const dpr = window.devicePixelRatio;
  return Number.isFinite(dpr) && dpr > 0 ? dpr : 1;
}

// Quantize physical pixels to the four Go-cached buckets so WebKitGTK stays within ~1x-2x.
export function snapArtSize(cssPx: number, dpr = deviceDpr()): ArtBucket {
  const target = Math.ceil(Math.max(1, cssPx) * Math.max(1, dpr));
  for (const bucket of ART_BUCKETS) {
    if (target <= bucket) {
      return bucket;
    }
  }
  return 512;
}

export function artUrl(
  id: string,
  cssPx: number,
  dpr = deviceDpr(),
): string {
  if (id === "") {
    return "";
  }
  return `/art/${encodeURIComponent(id)}?s=${snapArtSize(cssPx, dpr)}`;
}

export function ytmSearchArtUrl(
  videoId: string,
  cssPx: number,
  dpr = deviceDpr(),
): string {
  if (videoId === "") {
    return "";
  }
  return `/art/ytm-search/${encodeURIComponent(videoId)}?s=${snapArtSize(cssPx, dpr)}`;
}

export function avatarArtUrl(
  artistId: string,
  cssPx: number,
  dpr = deviceDpr(),
): string {
  if (artistId === "") {
    return "";
  }
  return `/art/avatar/${encodeURIComponent(artistId)}?s=${snapArtSize(cssPx, dpr)}`;
}

export const ART_RETRY_DELAYS_MS: readonly number[] = [400, 1200];

// Same-origin /art/ endpoints get a cache-busting query param on retry so the
// webview does not replay a cached 404. External URLs stay verbatim so signed
// query tokens (such as YouTube's ?sqp=) remain valid on remount.
export function artRetrySrc(url: string, attempt: number): string {
  if (url === "" || attempt <= 0) {
    return url;
  }
  if (!url.startsWith("/art/")) {
    return url;
  }
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}_r=${attempt}`;
}

export function resizeRemoteArtUrl(
  url: string,
  cssPx: number,
  dpr = deviceDpr(),
): string {
  if (url === "") {
    return "";
  }
  const edge = snapArtSize(cssPx, dpr);
  const ytimg = YTIMG_STILL_URL.exec(url);
  if (ytimg) {
    return edge <= 256 ? `${ytimg[1]}/vi/${ytimg[2]}/mqdefault.jpg` : url;
  }
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return url;
  }
  if (!GOOGLE_ART_HOST.test(parsed.hostname)) {
    return url;
  }
  return url.replace(
    GOOGLE_SIZE_SUFFIX,
    (_m, tail: string) => `=w${edge}-h${edge}${tail}`,
  );
}

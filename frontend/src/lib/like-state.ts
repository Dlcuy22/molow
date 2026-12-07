export interface LikeToggleResult {
  ok: boolean;
  liked: boolean;
}

export interface LikedControllerDeps {
  isLiked: (path: string) => Promise<boolean>;
  toggleLike: (path: string) => Promise<LikeToggleResult>;
  onChange: (liked: boolean) => void;
}

export interface LikedController {
  sync: (libraryId: string, path: string, syncRev: number) => void;
  toggle: (libraryId: string, path: string) => void;
  syncExternal: (
    libraryId: string,
    playingPath: string,
    matchesPlaying: boolean,
    nextLiked: boolean,
    pendingWrite: Promise<boolean>,
  ) => void;
}

/**
 * createLikedController keeps Dock and AlbumPlayer heart state optimistic
 * across slow backend round-trips and ignores stale isLiked reads while a
 * like mutation for the active track is still in flight.
 */
export function createLikedController(deps: LikedControllerDeps): LikedController {
  let currentKey = "";
  let lastSyncRev = -1;
  let liked = false;
  let querySeq = 0;

  const pendingByKey = new Map<string, number>();
  const desiredByKey = new Map<string, boolean>();
  const queueByKey = new Map<string, Promise<void>>();

  function setLiked(next: boolean): void {
    liked = next;
    deps.onChange(next);
  }

  function hasPending(key: string): boolean {
    return (pendingByKey.get(key) ?? 0) > 0;
  }

  function incPending(key: string, target: boolean): void {
    pendingByKey.set(key, (pendingByKey.get(key) ?? 0) + 1);
    desiredByKey.set(key, target);
  }

  function decPending(key: string): boolean {
    const next = (pendingByKey.get(key) ?? 1) - 1;
    if (next <= 0) {
      pendingByKey.delete(key);
      desiredByKey.delete(key);
      return true;
    }
    pendingByKey.set(key, next);
    return false;
  }

  function sync(libraryId: string, path: string, syncRev: number): void {
    const key = `${libraryId}|${path}`;
    if (key === currentKey && syncRev === lastSyncRev) {
      return;
    }
    const keyChanged = key !== currentKey;
    currentKey = key;
    lastSyncRev = syncRev;

    if (keyChanged) {
      setLiked(hasPending(key) ? (desiredByKey.get(key) ?? false) : false);
    }

    const seq = ++querySeq;
    if (path === "" || hasPending(key)) {
      return;
    }

    void deps.isLiked(path).then((on) => {
      if (seq !== querySeq || currentKey !== key || hasPending(key)) {
        return;
      }
      setLiked(on);
    });
  }

  function toggle(libraryId: string, path: string): void {
    if (path === "") {
      return;
    }
    const key = `${libraryId}|${path}`;
    const base = hasPending(key) ? (desiredByKey.get(key) ?? liked) : liked;
    const next = !base;

    incPending(key, next);
    ++querySeq;
    if (currentKey === key) {
      setLiked(next);
    }

    // Serialize per track so rapid double-clicks execute in order after SQLite updates.
    const step = async (): Promise<void> => {
      try {
        const res = await deps.toggleLike(path);
        const settled = decPending(key);
        if (settled && currentKey === key) {
          setLiked(res.ok ? res.liked : base);
        }
      } catch {
        const settled = decPending(key);
        if (settled && currentKey === key) {
          setLiked(base);
        }
      }
    };
    const prevChain = queueByKey.get(key);
    const nextChain = prevChain ? prevChain.then(step) : step();
    const run = nextChain.finally(() => {
      if (queueByKey.get(key) === run) {
        queueByKey.delete(key);
      }
    });

    queueByKey.set(key, run);
  }

  function syncExternal(
    libraryId: string,
    playingPath: string,
    matchesPlaying: boolean,
    nextLiked: boolean,
    pendingWrite: Promise<boolean>,
  ): void {
    if (!matchesPlaying || playingPath === "") {
      void pendingWrite;
      return;
    }
    const key = `${libraryId}|${playingPath}`;
    const prev = hasPending(key) ? (desiredByKey.get(key) ?? liked) : liked;

    incPending(key, nextLiked);
    ++querySeq;
    if (currentKey === key) {
      setLiked(nextLiked);
    }

    void pendingWrite
      .then((ok) => {
        const settled = decPending(key);
        if (settled && currentKey === key && !ok) {
          setLiked(prev);
        }
      })
      .catch(() => {
        const settled = decPending(key);
        if (settled && currentKey === key) {
          setLiked(prev);
        }
      });
  }

  return { sync, toggle, syncExternal };
}

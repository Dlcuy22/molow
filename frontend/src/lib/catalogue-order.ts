/**
 * Keeps the previous catalogue entry order across a sync update when no entries
 * were added or removed, while adopting the freshly synced item objects.
 */
export function stabilizeSyncedOrder<T>(
  prevOrder: readonly string[],
  nextItems: readonly T[],
  keyOf: (item: T) => string,
  preserveOrder: boolean,
): { items: T[]; keys: string[] } {
  const nextKeys = nextItems.map(keyOf);
  if (!preserveOrder || prevOrder.length === 0 || prevOrder.length !== nextItems.length) {
    return { items: [...nextItems], keys: nextKeys };
  }

  const byKey = new Map<string, T>();
  for (let i = 0; i < nextItems.length; i++) {
    const key = nextKeys[i];
    if (byKey.has(key)) {
      return { items: [...nextItems], keys: nextKeys };
    }
    byKey.set(key, nextItems[i]);
  }

  const ordered: T[] = [];
  for (const key of prevOrder) {
    const item = byKey.get(key);
    if (item === undefined) {
      return { items: [...nextItems], keys: nextKeys };
    }
    ordered.push(item);
  }

  return { items: ordered, keys: [...prevOrder] };
}

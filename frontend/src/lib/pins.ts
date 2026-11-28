export type PinKind = "album" | "playlist";

export interface Pin {
  libraryId: string;
  kind: PinKind;
  id: string;
}

function pinKey(p: Pin): string {
  return `${p.libraryId}\x00${p.kind}\x00${p.id}`;
}

export function isPinned(pins: Pin[], libraryId: string, kind: PinKind, id: string): boolean {
  if (libraryId === "" || id === "") {
    return false;
  }
  const key = `${libraryId}\x00${kind}\x00${id}`;
  return pins.some((p) => pinKey(p) === key);
}

export function togglePin(pins: Pin[], target: Pin): Pin[] {
  if (target.libraryId === "" || target.id === "") {
    return pins;
  }
  if (target.kind !== "album" && target.kind !== "playlist") {
    return pins;
  }
  const key = pinKey(target);
  const at = pins.findIndex((p) => pinKey(p) === key);
  if (at >= 0) {
    return pins.filter((_, i) => i !== at);
  }
  return [...pins, target];
}

// orderPinned returns items with pinned rows first, keeping pin order stable.
// Items after the pins keep their current order.
export function orderPinned<T>(
  items: T[],
  pins: Pin[],
  libraryId: string,
  keyOf: (item: T) => { kind: PinKind; id: string } | null,
): T[] {
  if (libraryId === "" || pins.length === 0 || items.length === 0) {
    return items;
  }
  const order = new Map<string, number>();
  let idx = 0;
  for (const p of pins) {
    if (p.libraryId !== libraryId) {
      continue;
    }
    const k = `${p.kind}\x00${p.id}`;
    if (!order.has(k)) {
      order.set(k, idx++);
    }
  }
  if (order.size === 0) {
    return items;
  }
  const pinned: Array<{ item: T; at: number }> = [];
  const rest: T[] = [];
  for (const item of items) {
    const info = keyOf(item);
    if (info === null) {
      rest.push(item);
      continue;
    }
    const at = order.get(`${info.kind}\x00${info.id}`);
    if (at !== undefined) {
      pinned.push({ item, at });
    } else {
      rest.push(item);
    }
  }
  pinned.sort((a, b) => a.at - b.at);
  return [...pinned.map((p) => p.item), ...rest];
}

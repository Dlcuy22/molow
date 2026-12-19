import type { Track } from "./types";
import { get, writable } from "svelte/store";
import { FLAG_PLAYABLE } from "./types";
import { openContextMenu } from "./ui/context-menu.svelte";
import { PlayerService } from "../../bindings/github.com/dlcuy22/molow/backend";
import WarningCircle from "phosphor-svelte/lib/WarningCircle";
import { showToast } from "./toast";

export class TrackSelection {
  selected = new Set<number>();
  anchor = -1;
  revision = 0;

  pick(index: number, toggle = false, extend = false) {
    this.revision++;
    if (!toggle) this.selected.clear();
    if (extend && this.anchor >= 0) {
      for (let i = Math.min(index, this.anchor); i <= Math.max(index, this.anchor); i++) {
        this.selected.add(i);
      }
    } else {
      this.anchor = index;
      if (this.selected.has(index)) this.selected.delete(index);
      else this.selected.add(index);
    }
  }

  context(index: number) {
    if (!this.selected.has(index)) this.pick(index);
    return [...this.selected].sort((a, b) => a - b);
  }

  clear() {
    this.revision++;
    this.selected.clear();
    this.anchor = -1;
  }

  key(key: string, ctrl: boolean, count: number, editing = false) {
    if (editing) return false;
    if (key === "Enter") return this.selected.size > 1 ? "group" : "row";
    if ((key === "Delete" || key === "Backspace") && this.selected.size > 0) return "delete";
    if (ctrl && key.toLowerCase() === "a") {
      this.revision++;
      this.selected = new Set(Array.from({length: count}, (_, i) => i));
      this.anchor = 0;
    } else if (key === "Escape" && this.selected.size) {
      this.clear();
    } else return false;
    return true;
  }
}

type Row = Track | {path: string};
const ref = (r: Row) => "ref" in r ? r.ref : r.path;
const playable = (r: Row) => !!ref(r) && (!("flags" in r) || !!(r.flags & FLAG_PLAYABLE));

interface TrackSelectionApi {
  selectedIndices(): number[];
  clear(): void;
  setDraggingGroup(active: boolean, draggedKey?: string | null): void;
  commitGroupReorder(nextPaths: readonly string[], nextIndices: readonly number[]): void;
}

export class TrackSelectionHandle {
  private api: TrackSelectionApi | null = null;
  attach(api: TrackSelectionApi | null) { this.api = api; }
  selectedIndices(): number[] { return this.api?.selectedIndices() ?? []; }
  clear() { this.api?.clear(); }
  setDraggingGroup(active: boolean, draggedKey: string | null = null) {
    this.api?.setDraggingGroup(active, draggedKey);
  }
  commitGroupReorder(nextPaths: readonly string[], nextIndices: readonly number[]) {
    this.api?.commitGroupReorder(nextPaths, nextIndices);
  }
}

interface List {
  scope: string;
  rows: Row[];
  total?: number;
  all?: () => Promise<Track[]>;
  play: (index: number) => void;
  playGroup?: (rows: Track[]) => void;
  removeFromQueue?: (indices: number[]) => void | Promise<void>;
  shiftDrag?: boolean;
  shouldIgnoreClick?: () => boolean;
  menuVariant?: "solid" | "translucent";
  handle?: TrackSelectionHandle;
  scroller?: HTMLElement | null;
}

function report(error: unknown) {
  showToast({key:"selection", kind:"message", label:String(error), icon:WarningCircle});
}

export function selectedTracks(state: TrackSelection, list: List, clear: () => void) {
  // Loading the remaining pages or choosing a playlist may outlive this selection.
  const revision = state.revision;
  const current = () => revision === state.revision;
  const finish = () => { if (current()) clear(); };
  function hasPlayableRow() {
    for (const index of state.selected) {
      const row = list.rows[index];
      if (row ? playable(row) : list.all) return true;
    }
    return false;
  }
  async function run(action: (refs: string[], tracks: Track[]) => void | Promise<void>, menu = false) {
    if (!current()) return;
    const indices = [...state.selected].sort((a,b) => a-b);
    const rows = list.all && indices.some(i => !list.rows[i]) ? await list.all() : list.rows;
    if (!current()) return;
    const selection = indices.map(i => rows[i]);
    if (selection.some(r => !r)) throw new Error("The list changed. Select the tracks again.");
    const usable = selection.filter(playable);
    if (!usable.length) throw new Error("No playable tracks selected.");
    await action(usable.map(ref), usable.filter((r): r is Track => "ref" in r));
    if (!menu) finish();
  }
  return {
    count: state.selected.size,
    enabled: hasPlayableRow(),
    clear: finish,
    play: () => run(async (refs, tracks) => {
      if (list.playGroup) list.playGroup(tracks);
      else await PlayerService.PlayRefs(refs);
    }).catch(report),
    queue: (append: (refs: string[]) => void) => run(append).catch(report),
    remove: list.removeFromQueue
      ? () => {
          if (!current()) return;
          const indices = [...state.selected].sort((a, b) => a - b);
          if (!indices.length) return;
          return Promise.resolve(list.removeFromQueue!(indices)).then(finish, report);
        }
      : undefined,
    menu: (event: MouseEvent, moreOnly = false) => {
      const anchor = event.currentTarget as HTMLElement;
      const anchorTop = moreOnly ? anchor.getBoundingClientRect().top : undefined;
      const indices = list.removeFromQueue ? [...state.selected].sort((a, b) => a - b) : undefined;
      return run((refs, tracks) => {
        openContextMenu(event, {
          kind:"track", id:refs[0], libraryId:tracks[0]?.libraryId ?? "",
          label:`${state.selected.size} tracks`, selection:tracks, selectedRefs:refs,
          queueIndices:indices, variant:list.menuVariant,
          moreOnly, onAction:finish, placement:moreOnly ? "above" : "cursor", anchorTop,
        }, anchor);
      }, true).catch(report);
    },
  };
}

export const activeSelection = writable<ReturnType<typeof selectedTracks> | null>(null);

// Delegate to the scroller so rows can be recycled during a drag.
export function trackList(node: HTMLElement, list: List) {
  const state = new TrackSelection();
  let actions: ReturnType<typeof selectedTracks> | null = null;
  let frame = 0;
  let dragged = false;
  let draggingGroup = false;
  let draggedGroupKey: string | null = null;
  let expectedPaths: string[] | null = null;
  const events = new AbortController();
  const options = { capture: true, signal: events.signal };
  const row = (target: EventTarget | null) =>
    target instanceof Element ? target.closest<HTMLElement>("[data-track-index]") : null;
  const index = (el: HTMLElement) => Number(el.dataset.trackIndex);

  function paint() {
    node.querySelectorAll<HTMLElement>("[data-track-index]").forEach(el => {
      // While collapsed into a single dragged card, unselected rows slide into the
      // freed indices; only the dragged group card itself should stay highlighted.
      const selected = draggingGroup
        ? draggedGroupKey !== null && el.dataset.dragKey === draggedGroupKey
        : state.selected.has(index(el));
      el.toggleAttribute("data-picked", selected);
      const button = el.matches("[data-pick]") ? el : el.querySelector("[data-pick]");
      button?.setAttribute("aria-pressed", String(selected));
    });
  }
  const observer = new MutationObserver(paint);
  observer.observe(node, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ["data-track-index", "data-drag-key"],
  });

  function clear() {
    draggingGroup = false;
    draggedGroupKey = null;
    expectedPaths = null;
    state.clear();
    if (actions && get(activeSelection) === actions) activeSelection.set(null);
    actions = null;
    paint();
  }

  function publish() {
    const previous = get(activeSelection);
    if (previous && previous !== actions) previous.clear();
    actions = state.selected.size ? selectedTracks(state, list, clear) : null;
    activeSelection.set(actions);
    paint();
  }

  function attachHandle(target: List) {
    target.handle?.attach({
      selectedIndices: () => [...state.selected].sort((a, b) => a - b),
      clear,
      setDraggingGroup: (active: boolean, draggedKey: string | null = null) => {
        draggingGroup = active;
        draggedGroupKey = active ? draggedKey : null;
        paint();
      },
      commitGroupReorder: (nextPaths: readonly string[], nextIndices: readonly number[]) => {
        draggingGroup = false;
        draggedGroupKey = null;
        expectedPaths = [...nextPaths];
        state.revision++;
        state.selected = new Set(nextIndices);
        state.anchor = nextIndices[0] ?? -1;
        publish();
      },
    });
  }
  attachHandle(list);

  function playRow(i: number) {
    list.play(i);
    clear();
  }

  node.addEventListener("contextmenu", e => {
    const el = row(e.target);
    if (!el) return;
    expectedPaths = null;
    const indices = state.context(index(el));
    publish();
    if (indices.length < 2) return;
    e.preventDefault();
    e.stopPropagation();
    void actions?.menu(e);
  }, options);

  function pickTarget(e: Event) {
    if (!(e.target instanceof Element) || e.target.closest('[role="link"],a,input,textarea,select,[contenteditable]')) return;
    if (e.target.closest("[data-pick]")) return row(e.target);
  }
  node.addEventListener("keydown", e => {
    const el = row(e.target);
    if (!el) return;
    const action = state.key(e.key, e.ctrlKey || e.metaKey, list.total ?? list.rows.length, !pickTarget(e));
    if (!action) return;
    if (action === "delete") {
      if (!list.removeFromQueue) return;
      e.preventDefault();
      e.stopPropagation();
      expectedPaths = null;
      void actions?.remove?.();
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    if (action === "group") {
      if (list.removeFromQueue) playRow(index(el));
      else void actions?.play();
    } else if (action === "row") playRow(index(el));
    else {
      expectedPaths = null;
      publish();
    }
  }, options);
  node.addEventListener("click", e => {
    if (list.shouldIgnoreClick?.()) return;
    const el = pickTarget(e);
    if (dragged && e.detail !== 0) return;
    if (!el) {
      // Inline actions (like, dislike, queue cover) have their own click handlers.
      if (e.target instanceof Element && e.target.closest("[data-picked] button:not([data-pick])")) clear();
      return;
    }
    if (e.target instanceof Element && e.target.closest("[data-play]") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      if (e.detail <= 1) playRow(index(el));
      return;
    }
    expectedPaths = null;
    state.pick(index(el), e.ctrlKey || e.metaKey, e.shiftKey);
    publish();
  }, options);
  node.addEventListener("dblclick", e => {
    const el = pickTarget(e);
    if (el && e.target instanceof Element && !e.target.closest("[data-play]")) playRow(index(el));
  }, options);

  let drag: AbortController | undefined;
  function stop() {
    drag?.abort();
    cancelAnimationFrame(frame);
  }
  node.addEventListener("pointerdown", e => {
    dragged = false;
    if (list.shiftDrag && !e.shiftKey) return;
    const el = pickTarget(e);
    if (!el || e.button !== 0 || e.pointerType === "touch") return;
    stop();
    drag = new AbortController();
    const opts = {signal:drag.signal};
    const start = index(el);
    let y = e.clientY;
    let last = -1;
    function extend() {
      const scroller = list.scroller ?? node;
      const rect = scroller.getBoundingClientRect();
      const step = y < rect.top + 24 ? -12 : y > rect.bottom - 24 ? 12 : 0;
      scroller.scrollTop += step;
      const edge = Math.max(rect.top + 4, Math.min(rect.bottom - 4, y));
      const hit = row(document.elementFromPoint(e.clientX, edge));
      if (hit && node.contains(hit) && index(hit) !== last) {
        last = index(hit);
        const button = hit.matches("[data-pick]") ? hit : hit.querySelector<HTMLElement>("[data-pick]");
        button?.focus({preventScroll:true});
        expectedPaths = null;
        state.anchor = start;
        state.pick(last, false, true);
        publish();
      }
      if (step) frame = requestAnimationFrame(extend);
    }
    window.addEventListener("pointermove", move => {
      y = move.clientY;
      if (Math.abs(y - e.clientY) < 5 && !dragged) return;
      dragged = true;
      cancelAnimationFrame(frame);
      extend();
    }, opts);
    window.addEventListener("pointerup", stop, opts);
    window.addEventListener("pointercancel", stop, opts);
    window.addEventListener("blur", stop, opts);
  }, options);

  return {
    update(next: List) {
      if (next.handle !== list.handle) {
        list.handle?.attach(null);
        attachHandle(next);
      }
      const sameAsExpected =
        expectedPaths !== null &&
        list.scope === next.scope &&
        next.rows.length === expectedPaths.length &&
        expectedPaths.every((p, i) => p === ref(next.rows[i]));
      if (draggingGroup || sameAsExpected) {
        list = next;
        paint();
        return;
      }
      expectedPaths = null;
      if (list.scope !== next.scope || next.rows.length < list.rows.length ||
          list.rows.some((r, i) => ref(r) !== ref(next.rows[i]))) {
        stop();
        clear();
      }
      list = next;
      paint();
    },
    destroy() {
      list.handle?.attach(null);
      clear();
      stop();
      events.abort();
      observer.disconnect();
    },
  };
}

import type { Track } from "./types";
import { FLAG_PLAYABLE } from "./types";
import { openContextMenu } from "./ui/context-menu.svelte";
import { PlayerService } from "../../bindings/github.com/dlcuy22/molow/backend";
import WarningCircle from "phosphor-svelte/lib/WarningCircle";
import { showToast } from "./toast";

export class TrackSelection {
  selected = new Set<number>();
  anchor = -1;

  pick(index: number, toggle = false, extend = false) {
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

  key(key: string, ctrl: boolean, count: number, editing = false) {
    if (editing) return false;
    if (key === "Enter") return this.selected.size > 1 ? "group" : "row";
    if (ctrl && key.toLowerCase() === "a") {
      this.selected = new Set(Array.from({length: count}, (_, i) => i));
      this.anchor = 0;
    } else if (key === "Escape" && this.selected.size) {
      this.selected.clear();
      this.anchor = -1;
    } else return false;
    return true;
  }
}

type Row = Track | {path: string};
interface List {
  scope: string;
  rows: Row[];
  total?: number;
  all?: () => Promise<Track[]>;
  play: (index: number) => void;
  playGroup?: (rows: Track[]) => void;
  scroller?: HTMLElement | null;
}

function report(error: unknown) {
  showToast({key:"selection", kind:"message", label:String(error), icon:WarningCircle});
}

// Delegate to the scroller so rows can be recycled during a drag.
export function trackList(node: HTMLElement, list: List) {
  let state = new TrackSelection();
  let frame = 0;
  let dragged = false;
  const events = new AbortController();
  const options = { capture: true, signal: events.signal };
  const row = (target: EventTarget | null) =>
    target instanceof Element ? target.closest<HTMLElement>("[data-track-index]") : null;
  const index = (el: HTMLElement) => Number(el.dataset.trackIndex);
  const ref = (r: Row) => "ref" in r ? r.ref : r.path;

  function paint() {
    node.querySelectorAll<HTMLElement>("[data-track-index]").forEach(el => {
      const selected = state.selected.has(index(el));
      el.toggleAttribute("data-picked", selected);
      const button = el.matches("[data-pick]") ? el : el.querySelector("[data-pick]");
      button?.setAttribute("aria-pressed", String(selected));
    });
  }
  const observer = new MutationObserver(paint);
  observer.observe(node, {childList:true, subtree:true, attributes:true, attributeFilter:["data-track-index"]});

  async function group(indices: number[], event?: MouseEvent) {
    const current = state;
    const rows = list.all && indices.some(i => !list.rows[i]) ? await list.all() : list.rows;
    if (current !== state || !rows.length) return;
    const selection = indices.map(i => rows[i]);
    if (selection.some(r => !r)) throw new Error("The list changed. Select the tracks again.");
    const tracks = selection.filter((r): r is Track => "ref" in r);
    const refs = selection.filter(r => !("flags" in r) || (r.flags & FLAG_PLAYABLE)).map(ref).filter(Boolean);
    if (event) {
      openContextMenu(event, {
        kind:"track", id:refs[0] ?? "", libraryId:tracks[0]?.libraryId ?? "",
        label:`${indices.length} tracks`, selection:tracks, selectedRefs:refs,
      });
    } else if (!refs.length) return;
    else if (list.playGroup) list.playGroup(tracks.filter(t => t.ref && (t.flags & FLAG_PLAYABLE)));
    else if (refs.length) await PlayerService.PlayRefsAt(refs, 0);
  }

  node.addEventListener("contextmenu", e => {
    const el = row(e.target);
    if (!el) return;
    const indices = state.context(index(el));
    paint();
    if (indices.length < 2) return;
    e.preventDefault();
    e.stopPropagation();
    void group(indices, e).catch(report);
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
    e.preventDefault();
    e.stopPropagation();
    if (action === "group") void group([...state.selected].sort((a,b) => a-b)).catch(report);
    else if (action === "row") list.play(index(el));
    paint();
  }, options);
  node.addEventListener("click", e => {
    const el = pickTarget(e);
    if (!el || (dragged && e.detail !== 0)) return;
    if (e.target instanceof Element && e.target.closest("[data-play]") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      if (e.detail <= 1) list.play(index(el));
      return;
    }
    state.pick(index(el), e.ctrlKey || e.metaKey, e.shiftKey);
    paint();
  }, options);
  node.addEventListener("dblclick", e => {
    const el = pickTarget(e);
    if (el && e.target instanceof Element && !e.target.closest("[data-play]")) list.play(index(el));
  }, options);

  let drag: AbortController | undefined;
  function stop() {
    drag?.abort();
    cancelAnimationFrame(frame);
  }
  node.addEventListener("pointerdown", e => {
    dragged = false;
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
        state.anchor = start;
        state.pick(last, false, true);
        paint();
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
      if (list.scope !== next.scope || next.rows.length < list.rows.length ||
          list.rows.some((r, i) => ref(r) !== ref(next.rows[i]))) {
        stop();
        state = new TrackSelection();
      }
      list = next;
      paint();
    },
    destroy() {
      state = new TrackSelection();
      stop();
      events.abort();
      observer.disconnect();
    },
  };
}

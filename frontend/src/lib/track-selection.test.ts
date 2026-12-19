import { expect, it } from "vitest";
import { TrackSelection, selectedTracks } from "./track-selection";
import { FLAG_PLAYABLE, type Track } from "./types";

it("queues playable selections in display order and clears the highlight after dispatch", async () => {
  const state = new TrackSelection();
  state.pick(3);
  state.pick(0, true);
  state.pick(1, true);
  const rows = ["a","b","c","d"].map((ref, i) => ({ref, flags:i === 1 ? 0 : FLAG_PLAYABLE} as Track));
  const queued: string[] = [];
  const actions = selectedTracks(state, {
    scope:"test", rows:rows.slice(0, 2), all:async () => rows, play:() => {},
  }, () => state.selected.clear());
  expect(actions.count).toBe(3);
  await actions.queue(refs => queued.push(...refs));
  expect(queued).toEqual(["a","d"]);
  expect(state.selected.size).toBe(0);
});

it("keeps duplicate tracks and leaves a newer selection intact during paging", async () => {
  const state = new TrackSelection();
  state.pick(0);
  state.pick(1, true);
  const played: string[] = [];
  const rows = ["a","a"].map(ref => ({ref, flags:FLAG_PLAYABLE} as Track));
  const list = {
    scope:"test", rows:[], all:async () => rows, play:() => {},
    playGroup:(tracks: Track[]) => played.push(...tracks.map(t => t.ref)),
  };
  const pending = selectedTracks(state, list, () => state.selected.clear()).play();
  state.pick(1);
  await pending;
  expect(played).toEqual([]);
  expect([...state.selected]).toEqual([1]);
  state.pick(0, true);
  await selectedTracks(state, list, () => state.selected.clear()).play();
  expect(played).toEqual(["a","a"]);
  expect(state.selected.size).toBe(0);
});

it("disables playback for unavailable tracks and clears the range anchor on dismissal", () => {
  const state = new TrackSelection();
  state.pick(0);
  state.pick(1, true);
  const rows = ["a","b"].map(ref => ({ref, flags:0} as Track));
  const actions = selectedTracks(state, {scope:"test", rows, play:() => {}}, () => state.clear());
  expect(actions.enabled).toBe(false);
  actions.clear();
  state.pick(4, false, true);
  expect([...state.selected]).toEqual([4]);
});

it("keeps the anchor across virtual windows and targets occurrences in display order", () => {
  const s = new TrackSelection();
  s.pick(210);
  s.pick(1, true);
  s.pick(4, true, true);
  s.pick(3, true);
  expect(s.context(2)).toEqual([1, 2, 4, 210]);
  expect(s.context(0)).toEqual([0]);
  expect(s.context(1)).toEqual([1]);
});

it("keeps text editing separate, plays duplicate rows and clears on Escape", () => {
  const s = new TrackSelection();
  expect(s.key("a", true, 3, true)).toBe(false);
  expect(s.selected.size).toBe(0);
  s.key("a", true, 3);
  expect(s.context(2).map(i => ["a","b","a"][i])).toEqual(["a","b","a"]);
  expect(s.key("Enter", false, 3)).toBe("group");
  s.key("Escape", false, 3);
  expect(s.selected.size).toBe(0);
  expect(s.key("Enter", false, 3)).toBe("row");
  s.pick(0);
  expect(s.key("Delete", false, 3)).toBe("delete");
  expect(s.key("Backspace", false, 3)).toBe("delete");
  expect(s.key("Delete", false, 3, true)).toBe(false);
});

it("exposes queue batch remove across all selected indices", async () => {
  const state = new TrackSelection();
  state.pick(2);
  state.pick(0, true);
  const removed: number[][] = [];
  const rows = [
    { path: "/m/a.flac" },
    { path: "/m/b.flac" },
    { path: "" },
  ];
  const actions = selectedTracks(
    state,
    {
      scope: "queue",
      rows,
      play: () => {},
      removeFromQueue: (indices) => {
        removed.push(indices);
      },
    },
    () => state.clear(),
  );

  expect(typeof actions.remove).toBe("function");
  await actions.remove?.();
  expect(removed).toEqual([[0, 2]]);
  expect(state.selected.size).toBe(0);
});

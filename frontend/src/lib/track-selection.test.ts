import { expect, it } from "vitest";
import { TrackSelection } from "./track-selection";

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
});

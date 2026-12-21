import { describe, expect, it } from "vitest";
import { matchesSearchQuery } from "./search-query";

describe("matchesSearchQuery", () => {
  it("matches everything for an empty query", () => {
    expect(matchesSearchQuery("Pink Floyd", "")).toBe(true);
    expect(matchesSearchQuery("Pink Floyd", "   ")).toBe(true);
  });

  it("matches case-insensitively on substrings", () => {
    expect(matchesSearchQuery("Pink Floyd", "pink")).toBe(true);
    expect(matchesSearchQuery("Pink Floyd", "FLO")).toBe(true);
    expect(matchesSearchQuery("Pink Floyd", "zappa")).toBe(false);
  });

  it("requires every word to appear, in any order", () => {
    expect(matchesSearchQuery("The Wall Pink Floyd", "pink wall")).toBe(true);
    expect(matchesSearchQuery("The Wall Pink Floyd", "wall floyd pink")).toBe(true);
    expect(matchesSearchQuery("The Wall Pink Floyd", "pink zappa")).toBe(false);
  });

  it("matches contractions typed without the apostrophe", () => {
    expect(matchesSearchQuery("I Didn't Care", "didnt")).toBe(true);
    expect(matchesSearchQuery("Can't Stop Me", "cant stop")).toBe(true);
    expect(matchesSearchQuery("Let's Dance", "lets")).toBe(true);
    expect(matchesSearchQuery("I Didn’t Care", "didnt")).toBe(true);
    expect(matchesSearchQuery("I Didn't Care", "DIDNT")).toBe(true);
  });

  it("still matches the uncorrected spelling", () => {
    expect(matchesSearchQuery("its own way", "its")).toBe(true);
    expect(matchesSearchQuery("It's My Life", "its")).toBe(true);
    expect(matchesSearchQuery("teh world", "teh")).toBe(true);
    expect(matchesSearchQuery("the world", "teh")).toBe(true);
  });

  it("never rewrites a word that only starts with a misspelling", () => {
    expect(matchesSearchQuery("it's raining", "itsu")).toBe(false);
    expect(matchesSearchQuery("itsu wareta", "itsu")).toBe(true);
    expect(matchesSearchQuery("canteen days", "canteen")).toBe(true);
    expect(matchesSearchQuery("can't stop", "canteen")).toBe(false);
  });

  it("corrects each word of a multi-word query independently", () => {
    expect(matchesSearchQuery("I didn't care at all", "didnt care")).toBe(true);
    expect(matchesSearchQuery("I didn't care at all", "didnt love")).toBe(false);
  });
});
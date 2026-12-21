/**
 * Word-wise substring match shared by the library tab search boxes. A query
 * matches when every word in it appears in the haystack, so "pink floyd"
 * finds an album by a two-word artist name. An empty query matches all.
 */
export function matchesSearchQuery(haystack: string, query: string): boolean {
  const words = query
    .toLowerCase()
    .replaceAll("’", "'")
    .split(/\s+/)
    .filter(Boolean);
  if (words.length === 0) {
    return true;
  }
  const text = haystack.toLowerCase().replaceAll("’", "'");
  return words.every((word) => wordAlternatives(word).some((alt) => text.includes(alt)));
}

/**
 * Common one-word misspellings typed instead of a contraction. The lookup is
 * by exact token only, so a word that merely starts with a misspelling, like
 * "itsu", is never rewritten. A corrected word also matches its original
 * spelling, so "its" still finds possessives and now finds "it's" too.
 */
const CORRECTIONS: Record<string, string> = {
  cant: "can't",
  wont: "won't",
  dont: "don't",
  doesnt: "doesn't",
  didnt: "didn't",
  isnt: "isn't",
  arent: "aren't",
  wasnt: "wasn't",
  werent: "weren't",
  havent: "haven't",
  hasnt: "hasn't",
  hadnt: "hadn't",
  couldnt: "couldn't",
  shouldnt: "shouldn't",
  wouldnt: "wouldn't",
  lets: "let's",
  its: "it's",
  thats: "that's",
  whats: "what's",
  heres: "here's",
  theres: "there's",
  im: "i'm",
  ive: "i've",
  youre: "you're",
  theyre: "they're",
  weve: "we've",
  aint: "ain't",
  teh: "the",
  thier: "their",
  freind: "friend",
  recieve: "receive",
  seperate: "separate",
  adress: "address",
  libary: "library",
  tommorow: "tomorrow",
};

function wordAlternatives(word: string): string[] {
  const corrected = CORRECTIONS[word];
  return corrected ? [word, corrected] : [word];
}
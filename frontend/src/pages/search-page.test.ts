import { beforeEach, describe, expect, it } from "vitest";
import { render } from "svelte/server";
import SearchPage from "./SearchPage.svelte";
import { resetSearchView, searchViewState } from "../lib/search-page";
import { searchPage } from "../lib/library";
import { sessionState } from "../lib/store";
import { FLAG_PLAYABLE, type LibraryInfo } from "../lib/types";

const ytmLib: LibraryInfo = {
  id: "ytm:1",
  kind: "ytm",
  name: "YouTube Music",
  description: "",
  root: "",
  roots: [],
  coverId: "",
  logoCovers: [],
  status: "ready",
  message: "",
  capabilities: [],
  trackCount: 42,
};

const localLib: LibraryInfo = {
  id: "local:1",
  kind: "local",
  name: "Local FLAC",
  description: "",
  root: "/music",
  roots: ["/music"],
  coverId: "",
  logoCovers: [],
  status: "ready",
  message: "",
  capabilities: [],
  trackCount: 100,
};

beforeEach(() => {
  resetSearchView("");
  searchPage.set({ shelves: [], cursor: "" });
  sessionState.update((s) => ({
    ...s,
    searchHistory: {
      "ytm:1": ["tuyu", "Stress reli"],
      "local:1": ["nujabes"],
    },
  }));
});

describe("SearchPage", () => {
  it("renders empty state with per-library Recent Searches chips and Clear action", () => {
    resetSearchView("ytm:1");
    const { body } = render(SearchPage, { props: { library: ytmLib } });
    expect(body).toContain("Recent Searches");
    expect(body).toContain("Clear");
    expect(body).toContain("Songs, artists, albums, playlists, or a YouTube link");
    expect(body).toContain("tuyu");
    expect(body).toContain("Stress reli");
    expect(body).not.toContain("nujabes");
    expect(body).not.toContain("Moods");
  });

  it("renders YTM filters, From your library, external results, and no horizontal suggestion chips", () => {
    searchViewState.set({
      libraryId: "ytm:1",
      query: "tuyu",
      filter: "songs",
      ytmLoading: false,
      ytmLoadingMore: false,
      ytmError: "",
      suggestions: ["tuyu compared child"],
      libraryLoading: false,
      ytmResult: {
        topResult: null,
        sections: [],
        items: [
          {
            kind: "Song",
            id: "ext1",
            ref: "ytm:ytm:1:ext1",
            title: "Compared Child",
            artist: "TUYU",
            album: "It's Raining After All",
            durationMs: 214000,
            playable: true,
          },
        ],
        continuation: "next-tok",
        suggestedCorrection: "",
        directUrl: false,
      },
    });
    searchPage.set({
      cursor: "",
      shelves: [
        {
          id: "search-tracks",
          title: "Songs",
          subtitle: "",
          layout: "list",
          kind: "tracks",
          items: [
            {
              ref: "ytm:ytm:1:lib1",
              libraryId: "ytm:1",
              nativeId: "lib1",
              title: "Hide and Seek Alone",
              artist: "TUYU",
              album: "I'll put you in misery",
              durationMs: 192000,
              coverId: "",
              liked: true,
              flags: FLAG_PLAYABLE,
              trackNo: 1,
            },
          ],
          albums: [],
          artists: [],
          playlists: [],
          videos: [],
          speedItems: [],
        },
      ],
    });

    const { body } = render(SearchPage, { props: { library: ytmLib } });
    expect(body).toContain("Videos");
    expect(body).toContain("From your library");
    expect(body).toContain("Hide and Seek Alone");
    expect(body).toContain("Compared Child");
    expect(body).toContain("Load more");
    expect(body).not.toContain('role="listbox"');
    expect(body).not.toContain("Stress reli");
  });

  it("hides Videos filter and external search chrome for local libraries", () => {
    searchViewState.set({
      libraryId: "local:1",
      query: "nujabes",
      filter: "all",
      ytmLoading: false,
      ytmLoadingMore: false,
      ytmError: "",
      suggestions: [],
      libraryLoading: false,
      ytmResult: null,
    });
    const { body } = render(SearchPage, { props: { library: localLib } });
    expect(body).toContain("Search songs, albums, artists, and playlists");
    expect(body).not.toContain(">Videos<");
    expect(body).toContain("No matches in Local FLAC");
    expect(body).not.toContain("tuyu");
  });

  it("renders direct YouTube link result without filter tabs", () => {
    searchViewState.set({
      libraryId: "ytm:1",
      query: "https://music.youtube.com/watch?v=J7p4bzqLvCw",
      filter: "all",
      ytmLoading: false,
      ytmLoadingMore: false,
      ytmError: "",
      suggestions: [],
      libraryLoading: false,
      ytmResult: {
        topResult: {
          kind: "Song",
          id: "J7p4bzqLvCw",
          ref: "ytm:ytm:1:J7p4bzqLvCw",
          title: "Direct Track",
          artist: "Direct Artist",
          subtitle: "Direct Artist",
          durationMs: 200000,
          playable: true,
        },
        sections: [],
        items: [],
        continuation: "",
        suggestedCorrection: "",
        directUrl: true,
      },
    });
    const { body } = render(SearchPage, { props: { library: ytmLib } });
    expect(body).toContain("Direct link");
    expect(body).toContain("Direct Track");
    expect(body).not.toContain('role="tablist"');
  });
});

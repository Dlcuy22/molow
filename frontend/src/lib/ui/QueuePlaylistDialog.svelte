<script lang="ts">
  import { onMount, tick } from "svelte";
  import CaretDown from "phosphor-svelte/lib/CaretDown";
  import Check from "phosphor-svelte/lib/Check";
  import MagnifyingGlassIcon from "phosphor-svelte/lib/MagnifyingGlassIcon";
  import { dialogOut, scrimOut } from "../motion";
  import type { Playlist } from "../types";
  import ScrollBar from "./ScrollBar.svelte";

  let {
    playlists = [],
    trackCount = 0,
    privacyOptions = [],
    initialPrivacy = "private",
    onappend,
    oncreate,
    oncancel,
  }: {
    playlists?: Playlist[];
    trackCount?: number;
    privacyOptions?: ReadonlyArray<{ value: string; label: string }>;
    initialPrivacy?: string;
    onappend: (playlistId: string) => void;
    oncreate: (name: string, privacy: string) => void;
    oncancel: () => void;
  } = $props();

  let mode = $state<"append" | "create">("append");
  let selectedId = $state("");
  let query = $state("");
  let name = $state("");
  let privacy = $state("private");
  let nameInput = $state<HTMLInputElement | null>(null);
  let searchInput = $state<HTMLInputElement | null>(null);
  let scrollEl = $state<HTMLDivElement | null>(null);

  onMount(() => {
    privacy = initialPrivacy;
    if (playlists.length > 0) {
      mode = "append";
      selectedId = playlists[0].id;
      void tick().then(() => searchInput?.focus());
    } else {
      mode = "create";
      void tick().then(() => nameInput?.focus());
    }
  });

  const filteredPlaylists = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (q === "") {
      return playlists;
    }
    return playlists.filter((p) => p.name.toLowerCase().includes(q));
  });

  const trimmedName = $derived(name.trim());
  const canSubmit = $derived(
    mode === "append" ? selectedId !== "" : trimmedName !== "",
  );

  function switchMode(next: "append" | "create") {
    mode = next;
    void tick().then(() => {
      if (next === "create") {
        nameInput?.focus();
      } else {
        searchInput?.focus();
      }
    });
  }

  function submit() {
    if (!canSubmit) {
      return;
    }
    if (mode === "append") {
      onappend(selectedId);
    } else {
      oncreate(trimmedName, privacy);
    }
  }

  function key(e: KeyboardEvent) {
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      oncancel();
    } else if (e.key === "Enter" && canSubmit) {
      e.preventDefault();
      submit();
    }
  }
</script>

<div
  out:scrimOut
  class="motion-scrim fixed inset-0 z-50 grid place-items-center bg-black/40 p-4"
  role="presentation"
  onpointerdown={(e) => {
    if (e.target === e.currentTarget) {
      oncancel();
    }
  }}
>
  <div
    out:dialogOut
    class="motion-dialog w-[min(390px,calc(100vw-32px))] rounded-lg border border-line bg-bg p-4 shadow-menu"
    role="dialog"
    aria-modal="true"
    aria-label="Save queue to playlist"
    tabindex="-1"
    onkeydown={key}
  >
    <div class="flex items-baseline justify-between gap-2">
      <h2 class="text-sm font-medium text-fg">Save queue</h2>
      {#if trackCount > 0}
        <span class="text-[11px] tabular-nums text-muted">
          {trackCount} {trackCount === 1 ? "song" : "songs"}
        </span>
      {/if}
    </div>

    <div class="mt-3 grid grid-cols-2 gap-2" role="radiogroup" aria-label="Playlist action">
      <button
        type="button"
        role="radio"
        aria-checked={mode === "append"}
        class="flex h-8 cursor-pointer items-center justify-center rounded-[6px] border px-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {mode === 'append'
          ? 'border-fg/40 bg-selected text-fg'
          : 'border-line bg-surface text-muted hover:bg-hover hover:text-fg'}"
        onclick={() => switchMode("append")}
      >
        Add to playlist
      </button>

      <button
        type="button"
        role="radio"
        aria-checked={mode === "create"}
        class="flex h-8 cursor-pointer items-center justify-center rounded-[6px] border px-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus {mode === 'create'
          ? 'border-fg/40 bg-selected text-fg'
          : 'border-line bg-surface text-muted hover:bg-hover hover:text-fg'}"
        onclick={() => switchMode("create")}
      >
        Create new playlist
      </button>
    </div>

    {#if mode === "append"}
      <div class="mt-3">
        {#if playlists.length === 0}
          <p class="rounded-[6px] border border-line bg-bg-dark/60 px-3 py-4 text-center text-xs text-muted">
            No editable playlists yet — select Create new playlist.
          </p>
        {:else}
          <div class="mb-2 flex h-8 items-center gap-2 rounded-[4px] border border-line bg-bg-dark px-2.5 focus-within:border-muted">
            <MagnifyingGlassIcon size={14} class="shrink-0 text-muted" aria-hidden="true" />
            <input
              bind:this={searchInput}
              bind:value={query}
              type="text"
              placeholder="Find a playlist"
              aria-label="Find a playlist"
              autocomplete="off"
              spellcheck="false"
              class="min-w-0 flex-1 bg-transparent text-xs text-fg placeholder:text-muted focus:outline-none"
            />
          </div>

          <div class="relative">
          <div
            id="queue-playlist-scroll"
            bind:this={scrollEl}
            class="scroll-none max-h-48 space-y-0.5 overflow-y-auto rounded-[6px] border border-line bg-bg-dark/60 p-1"
          >
            {#if filteredPlaylists.length === 0}
              <p class="px-2 py-3 text-center text-xs text-muted">No playlists found</p>
            {:else}
              {#each filteredPlaylists as list (list.id)}
                {@const chosen = selectedId === list.id}
                <button
                  type="button"
                  class="flex h-[30px] w-full items-center gap-2 rounded-[4px] px-2 text-left text-xs transition-colors {chosen
                    ? 'bg-selected text-fg'
                    : 'text-fg hover:bg-hover'}"
                  aria-pressed={chosen}
                  onclick={() => (selectedId = list.id)}
                  ondblclick={() => {
                    selectedId = list.id;
                    onappend(list.id);
                  }}
                >
                  <span class="min-w-0 flex-1 truncate">{list.name}</span>
                  <span class="shrink-0 text-[11px] tabular-nums text-muted">{list.trackCount}</span>
                  {#if chosen}
                    <Check size={13} class="shrink-0 text-fg" aria-hidden="true" />
                  {/if}
                </button>
              {/each}
            {/if}
          </div>
          <ScrollBar
            target={scrollEl ?? undefined}
            controlsId="queue-playlist-scroll"
            label="Playlists scroll"
            contentKey={playlists.length + ":" + query}
          />
          </div>
        {/if}
      </div>
    {:else}
      <div class="mt-3 space-y-3">
        <label class="flex flex-col gap-1 text-xs text-muted">
          Playlist name
          <input
            bind:this={nameInput}
            bind:value={name}
            class="rounded-[4px] border border-line bg-bg-dark px-2.5 py-1.5 text-xs text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
            type="text"
            autocomplete="off"
            spellcheck="false"
            maxlength="120"
          />
        </label>

        {#if privacyOptions.length > 0}
          <label class="flex flex-col gap-1 text-xs text-muted">
            Visibility
            <span class="relative">
              <select
                bind:value={privacy}
                class="h-8 w-full appearance-none rounded-[4px] border border-line bg-surface pl-2.5 pr-8 text-xs text-fg transition-colors hover:bg-hover focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
              >
                {#each privacyOptions as option (option.value)}
                  <option value={option.value} class="bg-surface text-fg">
                    {option.label}
                  </option>
                {/each}
              </select>
              <CaretDown
                size="12"
                class="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-muted"
                aria-hidden="true"
              />
            </span>
          </label>
        {/if}
      </div>
    {/if}

    <div class="mt-4 flex justify-end gap-2">
      <button
        type="button"
        class="h-7 rounded-md px-3 text-[12px] text-muted transition-colors hover:bg-hover hover:text-fg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus"
        onclick={oncancel}
      >
        Cancel
      </button>
      <button
        type="button"
        class="h-7 rounded-md bg-fg px-3 text-[12px] font-medium text-bg-dark transition-opacity focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:opacity-40"
        disabled={!canSubmit}
        onclick={submit}
      >
        {mode === "append" ? "Add" : "Create"}
      </button>
    </div>
  </div>
</div>

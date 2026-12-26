<script lang="ts">
  import type { Snippet } from "svelte";
  import { ART_RETRY_DELAYS_MS, artRetrySrc } from "../artwork";

  let {
    src,
    alt = "",
    loading = "lazy",
    decoding = "async",
    draggable = false,
    class: cls = "",
    style = undefined,
    fallback,
  }: {
    src: string;
    alt?: string;
    loading?: "lazy" | "eager";
    decoding?: "async" | "sync" | "auto";
    draggable?: boolean;
    class?: string;
    style?: string;
    fallback?: Snippet;
  } = $props();

  let attempt = $state(0);
  let retrying = $state(false);
  let exhausted = $state(false);
  let retryTimer: ReturnType<typeof setTimeout> | undefined;

  function clearRetryTimer() {
    if (retryTimer !== undefined) {
      clearTimeout(retryTimer);
      retryTimer = undefined;
    }
  }

  $effect(() => {
    void src;
    clearRetryTimer();
    attempt = 0;
    retrying = false;
    exhausted = false;
    return () => {
      clearRetryTimer();
    };
  });

  function handleError() {
    if (attempt >= ART_RETRY_DELAYS_MS.length) {
      exhausted = true;
      return;
    }
    const delay = ART_RETRY_DELAYS_MS[attempt];
    clearRetryTimer();
    retrying = true;
    retryTimer = setTimeout(() => {
      retryTimer = undefined;
      retrying = false;
      attempt += 1;
    }, delay);
  }
</script>

{#if src && !exhausted && !retrying}
  {#key attempt}
    <img
      src={artRetrySrc(src, attempt)}
      {alt}
      {loading}
      {decoding}
      draggable={draggable ? "true" : "false"}
      class={cls}
      {style}
      onerror={handleError}
    />
  {/key}
{:else if fallback}
  {@render fallback()}
{/if}

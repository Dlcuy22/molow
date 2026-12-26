<script lang="ts">
  import MusicNotes from "phosphor-svelte/lib/MusicNotes";
  import { artUrl, resizeRemoteArtUrl } from "../artwork";
  import RetryImg from "./RetryImg.svelte";

  // Source by provenance: id = recorded art-cache cover, src = ephemeral remote thumbnail,
  // path = queue rows the art endpoint materializes on first request.
  let {
    id = "",
    path = "",
    src: srcOverride = "",
    alt = "",
    size = 40,
    radius = 8,
    fill = false,
    class: cls = "",
  }: {
    id?: string;
    path?: string;
    src?: string;
    alt?: string;
    size?: number;
    radius?: number;
    fill?: boolean;
    class?: string;
  } = $props();

  const src = $derived(
    srcOverride ? resizeRemoteArtUrl(srcOverride, size) : artUrl(id, size),
  );
  const style = $derived(
    fill
      ? `width:100%;height:auto;aspect-ratio:1;border-radius:${radius}px`
      : `width:${size}px;height:${size}px;border-radius:${radius}px`,
  );
</script>

<RetryImg {src} {alt} class="{cls} object-cover" {style}>
  {#snippet fallback()}
    <div
      class="{cls} grid place-items-center bg-surface text-muted"
      style={style}
      aria-hidden="true"
    >
      <MusicNotes size={Math.max(12, Math.round(size * 0.42))} />
    </div>
  {/snippet}
</RetryImg>

<script lang="ts">
  // A single-line label that only scrolls when it does not fit. Two copies of
  // the text are laid side by side; the animation moves exactly one copy, so the
  // wrap is invisible. The duration follows the distance, so a short overflow
  // does not crawl and a long one does not race.
  let {
    text,
    class: cls = "",
  }: { text: string; class?: string } = $props();

  const GAP = 32;

  let box: HTMLDivElement | undefined = $state();
  let first: HTMLSpanElement | undefined = $state();
  let overflow = $state(false);
  let shift = $state(0);

  let boxWidth = 0;
  let firstWidth = 0;

  $effect(() => {
    if (!box || !first || typeof ResizeObserver === "undefined") {
      return;
    }
    const container = box;
    const label = first;
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.target === container) {
          boxWidth = entry.contentRect.width;
        } else if (entry.target === label) {
          firstWidth = entry.contentRect.width;
        }
      }
      shift = firstWidth + GAP;
      overflow = boxWidth > 0 && firstWidth > boxWidth + 1;
    });
    ro.observe(container);
    ro.observe(label);

    return () => ro.disconnect();
  });
</script>

<div bind:this={box} class="overflow-hidden {cls}" title={text}>
  <div
    class="flex w-max items-center"
    class:marquee={overflow}
    style="--marquee-shift: {shift}px; --marquee-duration: {Math.max(7, shift / 30)}s; gap: {GAP}px"
  >
    <span bind:this={first} class="block whitespace-nowrap">{text}</span>
    {#if overflow}
      <span class="whitespace-nowrap" aria-hidden="true">{text}</span>
    {/if}
  </div>
</div>

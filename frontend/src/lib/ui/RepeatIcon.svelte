<script lang="ts">
  import Repeat from "phosphor-svelte/lib/Repeat";
  import RepeatOnceIcon from "phosphor-svelte/lib/RepeatOnceIcon";

  let { mode = "off", size = "1em" }: { mode?: string; size?: string } = $props();
</script>

{#if mode === "one"}
  <RepeatOnceIcon {size} weight="regular" />
{:else}
  <Repeat {size} weight="regular">
    <circle
      cx="128"
      cy="128"
      r="16"
      class="toggle-glyph"
      class:active={mode === "all"}
    />
  </Repeat>
{/if}

<style>
  .toggle-glyph {
    opacity: 0;
    /*transition: opacity 160ms ease-in-out;*/
  }
  .toggle-glyph.active {
    opacity: 1;
  }
  @media (prefers-reduced-motion: reduce) {
    .toggle-glyph {
      transition: none;
    }
  }
</style>

<script lang="ts">
  import Shuffle from "phosphor-svelte/lib/Shuffle";

  let { active = false, size = "1em" }: { active?: boolean; size?: string } = $props();
</script>

<Shuffle {size} weight="regular">
  <circle cx="48" cy="128" r="16" class="toggle-glyph" class:active />
</Shuffle>

<style>
  .toggle-glyph {
    opacity: 0;
    transition: opacity 160ms ease-in-out;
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

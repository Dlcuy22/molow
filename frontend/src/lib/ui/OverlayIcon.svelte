<script lang="ts">
  import CardsIcon from "phosphor-svelte/lib/CardsIcon";

  let { active = false, size = "1em" }: { active?: boolean; size?: string | number } = $props();
</script>

<span class="relative inline-grid shrink-0 place-items-center" aria-hidden="true">
  <CardsIcon {size} weight="regular" />
  {#if !active}
    <span
      class="absolute left-1/2 top-1/2 h-[2px] w-[88%] -translate-x-1/2 -translate-y-1/2 rotate-45 rounded-full bg-current"
    ></span>
  {/if}
</span>

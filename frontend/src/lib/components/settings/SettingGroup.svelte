<script lang="ts">
  import type { Component, Snippet } from "svelte";

  // SettingGroup renders a section heading above a raised card container so
  // related controls read as one visual unit on the settings canvas.
  let {
    id,
    label,
    description = null,
    icon: Icon,
    children,
  }: {
    id?: string;
    label: string;
    description?: string | null;
    icon?: Component<{ size?: string | number; class?: string; "aria-hidden"?: boolean | "true" | "false" }>;
    children: Snippet;
  } = $props();
</script>

<section {id} class="scrub-group flex flex-col gap-2">
  <div class="scrub-group-head flex items-center gap-1.5 px-1">
    {#if Icon}
      <Icon size="13" class="shrink-0 text-muted" aria-hidden="true" />
    {/if}
    <h3 class="text-[12px] font-semibold tracking-tight text-muted">{label}</h3>
  </div>
  {#if description}
    <p class="px-1 text-[11px] leading-relaxed text-muted">{description}</p>
  {/if}
  <div class="scrub-card overflow-hidden rounded-xl border border-line/50 bg-bg">
    <div class="scrub-rows divide-y divide-line/40">
      {@render children()}
    </div>
  </div>
</section>

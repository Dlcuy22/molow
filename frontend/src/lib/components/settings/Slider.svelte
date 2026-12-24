<script lang="ts">
  import { fillFrac } from "../../format";

  // Slider: a range input with the shared `.range` styling. The caller supplies
  // the bounds, the step and the unit label, so the same control serves a
  // seconds setting and any future numeric one. It reads the value it is given
  // rather than holding its own, so the panel's store stays the single source.
  // `range-hover` gives it the seek bar's mouse: the thumb appears when the
  // pointer or keyboard reaches the track, and the track is a grab handle.
  // The label is optional: a slider inside a SettingRow already has the row's
  // label, so it passes null and names the range through ariaLabel instead.
  let {
    value,
    min,
    max,
    step,
    label = null,
    ariaLabel,
    unit = "",
    disabled = false,
    format,
    onchange,
    onscrubstart,
    onscrubend,
  }: {
    value: number;
    min: number;
    max: number;
    step: number;
    label?: string | null;
    ariaLabel?: string;
    unit?: string;
    disabled?: boolean;
    format?: (value: number) => string;
    onchange: (value: number) => void;
    onscrubstart?: () => void;
    onscrubend?: () => void;
  } = $props();

  const shown = $derived(format ? format(value) : `${value}${unit}`);

  // Track pointer drags on window so releasing outside the slider or losing
  // focus always ends the scrub state cleanly.
  let scrubbing = false;

  function finishScrub() {
    if (!scrubbing) return;
    scrubbing = false;
    window.removeEventListener("pointerup", finishScrub);
    window.removeEventListener("pointercancel", finishScrub);
    window.removeEventListener("blur", finishScrub);
    onscrubend?.();
  }

  function onPointerDown(e: PointerEvent) {
    if (disabled || (!onscrubstart && !onscrubend)) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    if (scrubbing) return;
    scrubbing = true;
    window.addEventListener("pointerup", finishScrub);
    window.addEventListener("pointercancel", finishScrub);
    window.addEventListener("blur", finishScrub);
    onscrubstart?.();
  }

  $effect(() => {
    if (disabled) {
      finishScrub();
    }

    return finishScrub;
  });
</script>

<label class="flex w-full flex-col gap-1 text-xs text-muted">
  <span class="flex items-center justify-between gap-2">
    {#if label}
      <span class="truncate">{label}</span>
    {/if}
    <span class="ml-auto tabular-nums text-fg">{shown}</span>
  </span>
  <input
    class="range range-hover disabled:opacity-40"
    type="range"
    {min}
    {max}
    {step}
    {disabled}
    {value}
    style="--fill-frac: {fillFrac(value, min, max)}"
    aria-label={label ?? ariaLabel}
    aria-valuetext={shown}
    onpointerdown={onPointerDown}
    oninput={(e) => onchange(Number(e.currentTarget.value))}
  />
</label>

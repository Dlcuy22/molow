<script lang="ts">
  // Live blurred copy of the playing MV, sampled into a small canvas. The
  // canvas element itself is displayed (never read back), so this also works
  // where the video source is cross-origin and would taint pixel reads.
  // Inspired by Mochy-Desktop's dynamic canvas backdrop:
  // https://github.com/ryukeicii/Mochy-Desktop
  let {
    video,
    active = false,
    blurStyle = "normal",
    resolution = "64",
    frameRate = "30",
  }: {
    video: HTMLVideoElement | null;
    active?: boolean;
    blurStyle?: "normal" | "glass";
    resolution?: string;
    frameRate?: string;
  } = $props();


  let host: HTMLDivElement | undefined = $state();
  let canvas: HTMLCanvasElement | undefined = $state();
  let hasFrame = $state(false);
  const glass = $derived(blurStyle === "glass");

  function ensureCanvasSize(size: number): boolean {
    if (!host || !canvas) return false;
    const rect = host.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return false;
    if (canvas.width !== size || canvas.height !== size) {
      canvas.width = size;
      canvas.height = size;
    }
    return true;
  }

  function sampleSize(sourceSide: number): number {
    if (resolution === "source") return sourceSide;
    const parsed = Number.parseInt(resolution, 10);
    return [16, 32, 64, 128, 256].includes(parsed) ? parsed : 64;
  }

  function frameIntervalMs(): number {
    if (frameRate === "source") return 0;
    const parsed = Number.parseInt(frameRate, 10);
    return [4, 8, 16, 30].includes(parsed) ? 1000 / parsed : 1000 / 30;
  }

  function draw(el: HTMLVideoElement) {
    if (!canvas || el.videoWidth <= 0 || el.videoHeight <= 0) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    // The square crop matches the static backdrop source shape, so the copy
    // reads as a wash instead of a second, smaller video.
    const srcSide = Math.min(el.videoWidth, el.videoHeight);
    if (!ensureCanvasSize(sampleSize(srcSide))) return;
    const sx = (el.videoWidth - srcSide) / 2;
    const sy = (el.videoHeight - srcSide) / 2;
    ctx.drawImage(el, sx, sy, srcSide, srcSide, 0, 0, canvas.width, canvas.height);
    hasFrame = true;
  }

  $effect(() => {
    const el = video;
    if (!active || !el) {
      hasFrame = false;
      return;
    }
    let cancelled = false;
    let rafId = 0;
    let lastDrawAt = 0;
    let lastTime = -1;
    const tick = (now: number) => {
      if (cancelled) return;
      rafId = requestAnimationFrame(tick);
      if (now - lastDrawAt < frameIntervalMs()) return;
      if (el.readyState < 2 || el.videoWidth <= 0) return;
      if (el.paused && el.currentTime === lastTime) return;
      lastDrawAt = now;
      lastTime = el.currentTime;
      draw(el);
    };
    rafId = requestAnimationFrame(tick);
    return () => {
      cancelled = true;
      cancelAnimationFrame(rafId);
      hasFrame = false;
      if (canvas) {
        canvas.width = 0;
        canvas.height = 0;
      }
    };
  });
</script>

<div bind:this={host} class="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
  <canvas
    bind:this={canvas}
    class={`block h-full w-full transition-opacity duration-500 ${glass ? "ambient-canvas" : ""}`}
    style={glass
      ? `opacity: ${hasFrame ? 1 : 0};`
      : `object-fit: cover; filter: blur(24px) saturate(1.35) brightness(0.62); transform: scale(1.22); opacity: ${hasFrame ? 1 : 0};`}
  ></canvas>
  {#if glass}
    <div class="ambient-glass absolute inset-0"></div>
  {/if}
</div>

<style>
  .ambient-canvas {
    object-fit: cover;
    transform: scale(1.22);
    filter: blur(28px) saturate(1.35) contrast(1.06) brightness(0.88);
    will-change: opacity, filter;
  }

  .ambient-glass {
    background: linear-gradient(180deg, rgba(255, 255, 255, 0.06), rgba(0, 0, 0, 0.18));
    backdrop-filter: blur(12px) saturate(1.2);
    -webkit-backdrop-filter: blur(12px) saturate(1.2);
  }
</style>

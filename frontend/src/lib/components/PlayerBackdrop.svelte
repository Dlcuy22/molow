<script lang="ts">
  // Drives the WebGL2 animated backdrop (backdrop-gl.ts) and crossfade loop
  // used in AlbumPlayer.svelte, ported from ytm-rs's cover backdrop pipeline
  // (https://github.com/grapedjuice/ytm-rs, GPL-3.0-only).
  import { untrack } from "svelte";
  import { clampBackdropSize, createBackdropGL, type BackdropGL } from "../backdrop-gl";
  import { commands } from "../store";

  let {
    src,
    active = false,
    useShader = false,
    dim = 0.85,
  }: {
    src: string;
    active?: boolean;
    useShader?: boolean;
    dim?: number;
  } = $props();

  const FRAME_MS = 1000 / 30;
  const CROSSFADE_MS = 1400;

  let host: HTMLDivElement | undefined = $state();
  let canvas: HTMLCanvasElement | undefined = $state();
  let glFailed = $state(false);
  let displaySrc = $state("");
  let glPainted = $state(false);
  let canvasSettled = $state(false);

  const renderStatic = $derived(!useShader || glFailed);

  let gl: BackdropGL | null = null;
  let curSlot: 0 | 1 = 0;
  let hasTexture = false;
  let lastLoadedImg: HTMLImageElement | null = null;
  let blend = 1;
  let fadeStart = 0;
  let animTime = 0;
  let lastTick = 0;
  let accum = 0;
  let rafId: number | undefined;
  let resizeTimer: ReturnType<typeof setTimeout> | undefined;
  let restoreAttempts = 0;
  let loadSeq = 0;
  let prefersReducedMotion = false;

  function stopLoop() {
    if (rafId !== undefined) {
      cancelAnimationFrame(rafId);
      rafId = undefined;
    }
    lastTick = 0;
    accum = 0;
  }

  function paintNow(now: number) {
    if (!gl || !hasTexture) return;
    if (blend < 1) {
      blend = prefersReducedMotion ? 1 : Math.min(1, (now - fadeStart) / CROSSFADE_MS);
    }
    gl.draw({ time: animTime, blend, curSlot, dim });
    glPainted = true;
  }

  function shouldAnimate(): boolean {
    if (!gl || !hasTexture || document.hidden || prefersReducedMotion) return false;
    return active || blend < 1;
  }

  function syncLoop() {
    if (!shouldAnimate()) {
      stopLoop();
      return;
    }
    if (rafId !== undefined) return;
    lastTick = performance.now();
    accum = 0;

    const tick = (now: number) => {
      rafId = undefined;
      if (!shouldAnimate()) {
        stopLoop();
        return;
      }
      const dt = Math.min(100, Math.max(0, now - lastTick));
      lastTick = now;
      accum += dt;

      if (accum >= FRAME_MS) {
        const step = accum;
        accum %= FRAME_MS;
        if (active) {
          animTime += step / 1000;
        }
        paintNow(now);
      }

      if (shouldAnimate()) {
        rafId = requestAnimationFrame(tick);
      } else {
        stopLoop();
      }
    };
    rafId = requestAnimationFrame(tick);
  }

  function applyCanvasSize() {
    if (!gl || !host) return;
    const rect = host.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const { width, height } = clampBackdropSize(rect.width, rect.height, window.devicePixelRatio || 1);
    gl.resize(width, height);
    paintNow(performance.now());
  }

  function initGL(el: HTMLCanvasElement) {
    gl?.dispose();
    gl = createBackdropGL(el, {
      onContextLost: () => {
        stopLoop();
      },
      onContextRestored: () => {
        if (restoreAttempts >= 1) {
          gl?.dispose();
          gl = null;
          glFailed = true;
          return;
        }
        restoreAttempts++;
        initGL(el);
      },
    });
    if (!gl) {
      glFailed = true;
      return;
    }
    commands.logUIEvent("backdrop: webgl init");
    applyCanvasSize();
    if (lastLoadedImg) {
      gl.setTexture(0, lastLoadedImg);
      gl.setTexture(1, lastLoadedImg);
      curSlot = 0;
      blend = 1;
      hasTexture = true;
      paintNow(performance.now());
      syncLoop();
    }
  }

  // Mount and tear down WebGL2 only while shader mode is active.
  $effect(() => {
    const el = canvas;
    if (renderStatic || !el) {
      stopLoop();
      if (gl) {
        gl.dispose();
        gl = null;
        commands.logUIEvent("backdrop: webgl dispose");
      }
      glPainted = false;
      return;
    }

    const mq = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    prefersReducedMotion = mq?.matches ?? false;
    const onMotionChange = () => {
      prefersReducedMotion = mq?.matches ?? false;
      if (prefersReducedMotion && blend < 1) {
        blend = 1;
        paintNow(performance.now());
      }
      syncLoop();
    };
    const onVisibility = () => syncLoop();

    mq?.addEventListener?.("change", onMotionChange);
    document.addEventListener("visibilitychange", onVisibility);

    untrack(() => initGL(el));

    const ro =
      typeof ResizeObserver !== "undefined" && host
        ? new ResizeObserver(() => {
            clearTimeout(resizeTimer);
            resizeTimer = setTimeout(applyCanvasSize, 80);
          })
        : null;
    if (ro && host) ro.observe(host);

    return () => {
      clearTimeout(resizeTimer);
      ro?.disconnect();
      mq?.removeEventListener?.("change", onMotionChange);
      document.removeEventListener("visibilitychange", onVisibility);
      stopLoop();
      if (gl) {
        gl.dispose();
        gl = null;
        commands.logUIEvent("backdrop: webgl dispose");
      }
      glPainted = false;
    };
  });

  // Release decoded image reference on component teardown.
  $effect(() => () => {
    lastLoadedImg = null;
  });

  // Load each new backdrop image and crossfade (or swap in static mode).
  $effect(() => {
    const nextSrc = src;
    if (!nextSrc) return;
    const seq = ++loadSeq;
    const img = new Image();
    img.decoding = "async";
    img.onload = () => {
      if (seq !== loadSeq) return;
      lastLoadedImg = img;
      displaySrc = nextSrc;
      if (!gl) return;
      if (!hasTexture) {
        gl.setTexture(0, img);
        gl.setTexture(1, img);
        curSlot = 0;
        blend = 1;
        hasTexture = true;
      } else {
        const nextSlot: 0 | 1 = curSlot === 0 ? 1 : 0;
        gl.setTexture(nextSlot, img);
        curSlot = nextSlot;
        blend = prefersReducedMotion ? 1 : 0;
        fadeStart = performance.now();
      }
      paintNow(performance.now());
      syncLoop();
    };
    img.src = nextSrc;
    return () => {
      img.onload = null;
    };
  });

  // Unmount the static fallback layer once the WebGL canvas has faded in.
  $effect(() => {
    if (renderStatic || !glPainted) {
      canvasSettled = false;
      return;
    }
    if (prefersReducedMotion) {
      canvasSettled = true;
      return;
    }
    const timer = setTimeout(() => {
      canvasSettled = true;
    }, 320);
    return () => clearTimeout(timer);
  });

  // Start/stop the animation loop as playback or visibility changes.
  $effect(() => {
    void active;
    void dim;
    if (gl && hasTexture) {
      paintNow(performance.now());
      syncLoop();
    }
  });
</script>

<div bind:this={host} class="pointer-events-none absolute inset-0" aria-hidden="true">
  {#if displaySrc && (renderStatic || !canvasSettled)}
    <div
      class="backdrop-fade-in absolute inset-0 bg-cover bg-center transition-[background-image] duration-700"
      style={`background-image:url("${displaySrc}");filter:brightness(${dim});`}
    ></div>
  {/if}
  {#if !renderStatic}
    <canvas
      bind:this={canvas}
      class="absolute inset-0 block h-full w-full transition-opacity duration-300 motion-reduce:transition-none {glPainted
        ? 'opacity-100'
        : 'opacity-0'}"
    ></canvas>
  {/if}
</div>

<style>
  .backdrop-fade-in {
    animation: backdrop-fade-in 240ms var(--ease-out) both;
  }

  @keyframes backdrop-fade-in {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .backdrop-fade-in {
      animation: none;
    }
  }
</style>

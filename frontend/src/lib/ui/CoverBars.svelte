<script lang="ts">
  import { onSpectrum, type SpectrumBands } from "../store";
  import { bucketSpectrum } from "./album-player-queue";

  let {
    playing = true,
    useSpectrum = false,
  }: {
    playing?: boolean;
    useSpectrum?: boolean;
  } = $props();

  const BAR_COUNT = 6;
  const STATIC_LEVELS = [0.35, 0.7, 0.5, 0.9, 0.6, 0.4];
  const IDLE_LEVEL = 0.18;
  const SPECTRUM_FRAME_MS = 33;

  const levelBuf = new Array<number>(BAR_COUNT).fill(IDLE_LEVEL);
  const lastPainted = new Array<number>(BAR_COUNT).fill(-1);
  const barEls: Array<HTMLSpanElement | undefined> = [];

  function registerBar(node: HTMLSpanElement, index: number) {
    let idx = index;
    barEls[idx] = node;
    return {
      update(nextIndex: number) {
        if (nextIndex === idx) return;
        if (barEls[idx] === node) barEls[idx] = undefined;
        idx = nextIndex;
        barEls[idx] = node;
      },
      destroy() {
        if (barEls[idx] === node) barEls[idx] = undefined;
      },
    };
  }

  function paint(levels: number[]) {
    for (let i = 0; i < BAR_COUNT; i++) {
      const q = Math.round((levels[i] ?? IDLE_LEVEL) * 100);
      if (lastPainted[i] === q) {
        continue;
      }
      lastPainted[i] = q;
      const el = barEls[i];
      if (el) {
        el.style.transform = `scaleY(${q / 100})`;
      }
    }
  }

  $effect(() => {
    lastPainted.fill(-1);
    const reduced =
      typeof window !== "undefined" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;

    if (!playing) {
      levelBuf.fill(IDLE_LEVEL);
      paint(levelBuf);
      return;
    }
    if (reduced) {
      paint(STATIC_LEVELS);
      return;
    }

    if (useSpectrum) {
      paint(STATIC_LEVELS);
      let latest: SpectrumBands | null = null;
      let dirty = false;
      let raf = 0;
      let lastDraw = 0;
      const draw = (now: number) => {
        raf = 0;
        if (!dirty || latest === null) {
          return;
        }
        if (lastDraw !== 0 && now - lastDraw < SPECTRUM_FRAME_MS) {
          raf = requestAnimationFrame(draw);
          return;
        }
        lastDraw = now;
        dirty = false;
        bucketSpectrum(latest, BAR_COUNT, IDLE_LEVEL, levelBuf);
        paint(levelBuf);
      };
      const unsub = onSpectrum((bands) => {
        latest = bands;
        dirty = true;
        if (raf === 0) {
          raf = requestAnimationFrame(draw);
        }
      });

      return () => {
        unsub();
        if (raf !== 0) {
          cancelAnimationFrame(raf);
        }
      };
    }

    const randomize = () => {
      for (let i = 0; i < BAR_COUNT; i++) {
        levelBuf[i] = 0.2 + Math.random() * 0.8;
      }
      paint(levelBuf);
    };
    randomize();
    const timer = setInterval(randomize, 140);

    return () => clearInterval(timer);
  });
</script>

<span
  class="cover-bars flex h-[24px] w-[28px] items-center justify-between"
  data-cover-bars={useSpectrum ? "spectrum" : "random"}
  aria-hidden="true"
>
  {#each STATIC_LEVELS as initial, i (i)}
    <span
      use:registerBar={i}
      class="h-full w-[3.5px] origin-center rounded-full bg-fg shadow-[0_1px_2px_rgba(0,0,0,0.45)]"
      class:cover-bar-random={playing && !useSpectrum}
      style="transform: scaleY({playing ? initial : IDLE_LEVEL})"
    ></span>
  {/each}
</span>

<style>
  .cover-bars {
    contain: strict;
    transform: translateZ(0);
  }

  .cover-bar-random {
    transition: transform 150ms ease-in-out;
  }

  @media (prefers-reduced-motion: reduce) {
    .cover-bar-random {
      transition: none;
    }
  }
</style>

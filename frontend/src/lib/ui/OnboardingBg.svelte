<script lang="ts">
  // Exact pointer paths from build/appicon.svg.
  const PATH_A =
    "M596.524 478.432C609.436 478.46 615.453 494.465 605.747 502.968L117.579 930.627C108.54 938.546 94.3675 932.122 94.345 920.097L92.8136 101.255C92.7856 86.3111 113.054 81.7543 119.461 95.2637L297.105 469.799C299.422 474.684 304.34 477.803 309.743 477.814L596.524 478.432Z";
  const PATH_B =
    "M402.476 521.568C389.564 521.54 383.547 505.535 393.253 497.032L500.151 403.383L634.967 285.279L881.421 69.373C890.46 61.4546 904.632 67.8779 904.655 79.9029L906.186 898.745C906.214 913.689 885.946 918.246 879.539 904.737L701.895 530.201C699.578 525.317 694.66 522.197 689.257 522.186L402.476 521.568Z";
</script>

<div class="pointer-events-none absolute inset-0 select-none overflow-hidden bg-bg-dark" aria-hidden="true">
  <svg
    class="absolute inset-0 size-full"
    xmlns="http://www.w3.org/2000/svg"
  >
    <defs>
      <g id="molow-pair" fill="var(--color-fg)" opacity="0.16" transform="scale(0.01494) translate(-499.5 -500)">
        <path d={PATH_A} />
        <path d={PATH_B} />
      </g>
      <g id="molow-single" fill="var(--color-fg)" opacity="0.16" transform="scale(0.01345) translate(-351.7 -509.8)">
        <path d={PATH_A} />
      </g>
      <pattern id="molow-bp-tile" width="128" height="128" patternUnits="userSpaceOnUse">
        <path
          d="M0 0.5H128M0 64.5H128M0.5 0V128M64.5 0V128"
          stroke="var(--color-fg)"
          stroke-opacity="0.032"
          stroke-width="1"
          fill="none"
        />
        <use href="#molow-pair" x="0" y="0" />
        <use href="#molow-pair" x="128" y="0" />
        <use href="#molow-pair" x="0" y="128" />
        <use href="#molow-pair" x="128" y="128" />
        <use href="#molow-pair" x="64" y="64" />
        <use href="#molow-single" x="64" y="0" />
        <use href="#molow-single" x="64" y="128" />
        <use href="#molow-single" x="0" y="64" />
        <use href="#molow-single" x="128" y="64" />
      </pattern>
    </defs>
    <rect width="100%" height="100%" fill="url(#molow-bp-tile)" />
  </svg>

  <!-- Single group opacity composites both paths flat with no overlap seam. -->
  <svg
    class="absolute right-[1%] top-1/2 h-[min(72%,520px)] w-auto -translate-y-1/2"
    viewBox="90 60 820 880"
    fill="none"
    xmlns="http://www.w3.org/2000/svg"
  >
    <g fill="var(--color-fg)" opacity="0.036">
      <path d={PATH_A} />
      <path d={PATH_B} />
    </g>
  </svg>

  <div class="onboarding-grain absolute inset-0"></div>
</div>

<style>
  .onboarding-grain {
    background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='200' height='200'%3E%3Cfilter id='n'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='0.85' numOctaves='2' stitchTiles='stitch'/%3E%3CfeColorMatrix type='saturate' values='0'/%3E%3C/filter%3E%3Crect width='100%25' height='100%25' filter='url(%23n)'/%3E%3C/svg%3E");
    background-repeat: repeat;
    background-size: 200px 200px;
    opacity: 0.04;
  }
</style>

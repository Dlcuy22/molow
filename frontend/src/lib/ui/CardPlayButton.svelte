<script lang="ts">
  let {
    onplay = () => {},
    class: cls = "",
  }: {
    onplay?: () => void;
    class?: string;
  } = $props();
</script>

<span
  class="absolute bottom-2 right-2 grid size-11 translate-y-1 place-items-center rounded-full bg-bg-dark/50 text-fg opacity-0 shadow-lift transition-[opacity,translate,scale,background-color] duration-[160ms] ease group-hover:translate-y-0 group-hover:opacity-100 hover:scale-110 hover:bg-bg-dark motion-reduce:transition-none {cls}"
  role="presentation"
  onclick={(e) => {
    e.stopPropagation();
    onplay();
  }}
>
  <svg
    width="22"
    height="22"
    viewBox="0 0 24 24"
    fill="currentColor"
    stroke="currentColor"
    stroke-width="2"
    stroke-linejoin="round"
    class="translate-x-[1px]"
    aria-hidden="true"
  >
    <path d="M7 4.8v14.4c0 .8.9 1.3 1.5.9l10.7-7.2c.6-.4.6-1.4 0-1.8L8.5 3.9c-.6-.4-1.5.1-1.5.9Z" />
  </svg>
</span>

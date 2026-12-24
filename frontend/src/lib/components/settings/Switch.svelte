<script lang="ts">
  // Switch: a two-state control. It is the same markup the Discord and
  // visualizer switches already use, extracted so a settings row and those
  // panels cannot drift into two looks. The native checkbox is kept (and
  // visually hidden under the track) so keyboard focus, Space and the accessible
  // role are the browser's own.
  let {
    checked,
    label,
    disabled = false,
    onchange,
  }: {
    checked: boolean;
    label: string;
    disabled?: boolean;
    onchange: (value: boolean) => void;
  } = $props();
</script>

<label class="relative inline-flex shrink-0 cursor-pointer items-center self-center transition-transform duration-120 active:scale-[0.95] motion-reduce:transition-none motion-reduce:active:scale-100">
  <input
    class="peer h-4 w-7 cursor-pointer appearance-none rounded-full bg-track transition-colors checked:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus focus-visible:ring-offset-1 focus-visible:ring-offset-bg disabled:cursor-not-allowed"
    type="checkbox"
    {checked}
    {disabled}
    aria-label={label}
    onchange={(e) => onchange(e.currentTarget.checked)}
  />
  <span
    class="pointer-events-none absolute left-0.5 size-3 rounded-full bg-fg shadow-sm transition-transform duration-120 peer-checked:translate-x-3 motion-reduce:transition-none"
    aria-hidden="true"
  ></span>
</label>

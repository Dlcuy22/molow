<script lang="ts">
  // Button is the settings panel's one-shot action: a row control that fires
  // once, unlike a Picker or Switch that holds a value. It is a neutral
  // secondary button, because a screen's primary action is not a setting.
  //
  // A press that returns a promise keeps the button disabled until it settles,
  // so a double click cannot clear a cache or pick a folder twice.
  let {
    label,
    busyLabel = label,
    disabled = false,
    onclick,
  }: {
    label: string;
    busyLabel?: string;
    disabled?: boolean;
    onclick: () => void | Promise<unknown>;
  } = $props();

  let busy = $state(false);

  async function press() {
    if (busy || disabled) {
      return;
    }
    const action = onclick();
    if (!(action instanceof Promise)) {
      return;
    }
    busy = true;
    try {
      await action;
    } finally {
      busy = false;
    }
  }
</script>

<button
  class="cursor-pointer rounded-[6px] border border-line/80 bg-surface/75 px-3 py-1.5 text-xs font-medium text-fg transition-[background-color,border-color,transform] duration-120 hover:border-muted/70 hover:bg-hover active:scale-[0.97] motion-reduce:transition-none motion-reduce:active:scale-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus disabled:cursor-default disabled:border-line/50 disabled:text-disabled disabled:hover:bg-surface/75 disabled:active:scale-100"
  type="button"
  disabled={disabled || busy}
  aria-busy={busy}
  onclick={() => void press()}
>
  {busy ? busyLabel : label}
</button>

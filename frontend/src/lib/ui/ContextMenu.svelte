<script lang="ts">
  import { onMount, tick } from "svelte";
  import type { IconWeight } from "phosphor-svelte";
  import CaretRightIcon from "phosphor-svelte/lib/CaretRightIcon";
  import Check from "phosphor-svelte/lib/Check";
  import MagnifyingGlassIcon from "phosphor-svelte/lib/MagnifyingGlassIcon";
  import {
    activateMenuItem,
    closeContextMenu,
    computeMenuPosition,
    contextMenu,
    filterSubmenuItems,
    shouldDismissMenuOnScroll,
    type MenuItem,
    type MenuTarget,
  } from "./context-menu.svelte";
  import ScrollBar from "./ScrollBar.svelte";

  const DEFAULT_ICON_SIZE = 16;
  const SUBMENU_CLOSE_DELAY_MS = 140;

  let {
    target,
    items: initialItems,
    onaction,
    iconSize = DEFAULT_ICON_SIZE,
    iconWeight,
  }: {
    target: MenuTarget;
    items: MenuItem[];
    onaction?: () => void;
    iconSize?: number | string;
    iconWeight?: IconWeight;
  } = $props();

  let resolved = $state.raw<{ source: MenuItem[]; rows: MenuItem[] } | null>(null);
  const items = $derived(resolved?.source === initialItems ? resolved.rows : initialItems);
  $effect(() => {
    const source = initialItems;
    if (!source.some(row => row.resolve)) return;
    let closed = false;
    Promise.all(source.map(row => row.resolve?.() ?? row)).then(rows => {
      if (!closed) resolved = { source, rows };
    });
    return () => { closed = true; };
  });

  let scrollEl = $state<HTMLDivElement | null>(null);

  const translucent = $derived(target.variant === "translucent");
  const menuSurfaceClass = $derived(
    translucent
      ? "rounded-[6px] bg-surface/55 font-display backdrop-blur-md"
      : "rounded-[6px] border border-line bg-surface shadow-menu",
  );
  const dividerClass = $derived(translucent ? "bg-fg/12" : "bg-line");
  const submenuSurfaceSearchClass = $derived(
    translucent
      ? "rounded-[4px] border-fg/12 bg-fg/[0.06] focus-within:border-fg/25"
      : "rounded-[4px] border-line bg-bg focus-within:border-muted",
  );
  const hasIcons = $derived(items.some((row) => row.kind === "item" && row.icon !== undefined));
  const iconSlotWidth = $derived(
    typeof iconSize === "number" || /^\d+(\.\d+)?$/.test(iconSize) ? `${iconSize}px` : iconSize,
  );

  // Measure after mount so viewport clamping uses the rendered menu size.
  const MARGIN = 8;
  let el = $state<HTMLDivElement | null>(null);
  let placed = $state(false);
  let left = $state(0);
  let top = $state(0);

  let openSubmenuIndex = $state<number | null>(null);
  let submenuTriggerEl = $state<HTMLButtonElement | null>(null);
  let submenuEl = $state<HTMLDivElement | null>(null);
  let submenuSearchEl = $state<HTMLInputElement | null>(null);
  let submenuLeft = $state(0);
  let submenuTop = $state(0);
  let submenuPlaced = $state(false);
  let submenuQuery = $state("");
  let submenuCloseTimer: ReturnType<typeof setTimeout> | null = null;

  const activeSubmenu = $derived.by(() => {
    if (openSubmenuIndex === null) {
      return null;
    }
    const row = items[openSubmenuIndex];
    return row?.kind === "item" ? (row.submenu ?? null) : null;
  });
  const filteredSubmenuItems = $derived(
    activeSubmenu ? filterSubmenuItems(activeSubmenu.items, submenuQuery) : [],
  );

  function clearSubmenuTimer() {
    if (submenuCloseTimer !== null) {
      clearTimeout(submenuCloseTimer);
      submenuCloseTimer = null;
    }
  }

  function closeSubmenu(restoreTriggerFocus = false) {
    clearSubmenuTimer();
    openSubmenuIndex = null;
    submenuPlaced = false;
    submenuQuery = "";
    if (restoreTriggerFocus) {
      submenuTriggerEl?.focus();
    }
  }

  function openSubmenu(index: number, trigger: HTMLButtonElement | null) {
    clearSubmenuTimer();
    if (openSubmenuIndex !== index) {
      submenuQuery = "";
      submenuPlaced = false;
    }
    openSubmenuIndex = index;
    submenuTriggerEl = trigger;
  }

  function scheduleSubmenuClose() {
    clearSubmenuTimer();
    submenuCloseTimer = setTimeout(() => {
      submenuCloseTimer = null;
      if (document.activeElement === submenuSearchEl) {
        return;
      }
      closeSubmenu(false);
    }, SUBMENU_CLOSE_DELAY_MS);
  }

  onMount(() => {
    const width = el?.offsetWidth ?? 0;
    const height = el?.offsetHeight ?? 0;
    const anchorTop =
      target.anchorTop ??
      contextMenu.anchor?.getBoundingClientRect().top;
    ({ left, top } = computeMenuPosition({
      x: contextMenu.x,
      y: contextMenu.y,
      width,
      height,
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight,
      margin: MARGIN,
      placement: target.placement,
      anchorTop,
    }));
    placed = true;

    // Capture scroll because it does not bubble; dismiss before position goes stale,
    // ignoring scroll inside the menu or submenu itself.
    const outside = (e: PointerEvent) => {
      const node = e.target as Node | null;
      if (node && (el?.contains(node) || submenuEl?.contains(node))) {
        return;
      }
      closeContextMenu(false);
    };
    const onScroll = (e: Event) => {
      if (!shouldDismissMenuOnScroll(e.target, el, submenuEl, contextMenu.anchor)) {
        return;
      }
      closeContextMenu(false);
    };
    const dismiss = () => closeContextMenu(false);

    window.addEventListener("pointerdown", outside, true);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", dismiss);
    window.addEventListener("blur", dismiss);

    return () => {
      clearSubmenuTimer();
      window.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", dismiss);
      window.removeEventListener("blur", dismiss);
    };
  });

  const itemSelector =
    '[role="menuitem"]:not([aria-disabled="true"]), [role="menuitemcheckbox"]:not([aria-disabled="true"])';

  $effect(() => {
    if (placed) {
      el?.querySelector<HTMLElement>(itemSelector)?.focus();
    }
  });

  // Position submenu once per open index change; avoid reading submenuQuery so typing
  // in the filter box does not shift the submenu vertically.
  $effect(() => {
    const idx = openSubmenuIndex;
    if (idx === null || !submenuEl || !el || !submenuTriggerEl) {
      return;
    }
    const parentRect = el.getBoundingClientRect();
    const rowRect = submenuTriggerEl.getBoundingClientRect();
    const width = submenuEl.offsetWidth;
    const height = submenuEl.offsetHeight;
    let nextLeft = parentRect.right + 2;
    if (nextLeft + width + MARGIN > window.innerWidth) {
      nextLeft = Math.max(MARGIN, parentRect.left - width - 2);
    }
    submenuLeft = Math.max(MARGIN, Math.min(nextLeft, window.innerWidth - width - MARGIN));
    submenuTop = Math.max(MARGIN, Math.min(rowRect.top - 4, window.innerHeight - height - MARGIN));
    submenuPlaced = true;
  });

  function rows(container: HTMLElement | null = el): HTMLElement[] {
    return Array.from(container?.querySelectorAll<HTMLElement>(itemSelector) ?? []);
  }

  function move(step: 1 | -1, container: HTMLElement | null = el) {
    const list = rows(container);
    if (list.length === 0) {
      return;
    }
    const at = list.indexOf(document.activeElement as HTMLElement);
    // A menu opened by a right-click has focus on nothing yet, so the first
    // arrow lands on the near end rather than skipping a row.
    const next = at === -1 ? (step === 1 ? 0 : list.length - 1) : at + step;
    list[(next + list.length) % list.length].focus();
  }

  async function focusSubmenuStart() {
    await tick();
    if (submenuSearchEl) {
      submenuSearchEl.focus();
      return;
    }
    rows(submenuEl)[0]?.focus();
  }

  function activate(e: KeyboardEvent) {
    // Escape and the arrows belong to the menu, not to a surface behind it.
    e.stopPropagation();
    switch (e.key) {
      case "Escape":
        e.preventDefault();
        closeContextMenu(true);

        return;
      case "ArrowDown":
        e.preventDefault();
        move(1);

        return;
      case "ArrowUp":
        e.preventDefault();
        move(-1);

        return;
      case "ArrowRight": {
        const list = rows();
        const activeEl = document.activeElement as HTMLButtonElement | null;
        const idx = activeEl?.dataset.menuIndex ? Number(activeEl.dataset.menuIndex) : -1;
        const item = idx >= 0 ? items[idx] : undefined;
        if (list.includes(activeEl as HTMLElement) && item?.kind === "item" && item.submenu && !item.disabled) {
          e.preventDefault();
          openSubmenu(idx, activeEl);
          void focusSubmenuStart();
        }
        return;
      }
      case "Home":
        e.preventDefault();
        rows()[0]?.focus();

        return;
      case "End": {
        e.preventDefault();
        const list = rows();
        list[list.length - 1]?.focus();

        return;
      }
    }
  }

  function activateSubmenu(e: KeyboardEvent) {
    e.stopPropagation();
    const inSearch = document.activeElement === submenuSearchEl;

    if (e.key === "Escape") {
      e.preventDefault();
      closeSubmenu(true);
      return;
    }
    if (e.key === "ArrowLeft" && !inSearch) {
      e.preventDefault();
      closeSubmenu(true);
      return;
    }
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (inSearch) {
        rows(submenuEl)[0]?.focus();
      } else {
        move(1, submenuEl);
      }
      return;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      if (inSearch) {
        return;
      }
      const list = rows(submenuEl);
      const at = list.indexOf(document.activeElement as HTMLElement);
      if (at <= 0 && submenuSearchEl) {
        submenuSearchEl.focus();
      } else {
        move(-1, submenuEl);
      }
      return;
    }
    if (!inSearch) {
      if (e.key === "Home") {
        e.preventDefault();
        rows(submenuEl)[0]?.focus();
      } else if (e.key === "End") {
        e.preventDefault();
        const list = rows(submenuEl);
        list[list.length - 1]?.focus();
      }
    }
  }

  function pick(row: MenuItem, index: number, button: HTMLButtonElement) {
    if (row.kind !== "item" || row.disabled) {
      return;
    }
    if (row.submenu) {
      openSubmenu(index, button);
      void focusSubmenuStart();
      return;
    }
    activateMenuItem(row, onaction);
  }
</script>

<div
  bind:this={el}
  class="fixed z-50 min-w-48 py-1 {menuSurfaceClass}"
  class:invisible={!placed}
  class:motion-popover={placed}
  style="left:{left}px; top:{top}px"
  role="menu"
  aria-label="Actions for {target.label}"
  tabindex="-1"
  data-context-menu
  onkeydown={activate}
>
  {#each items as row, i (row.kind + (row.label ?? "") + i)}
    {#if row.kind === "separator"}
      <div class="my-1 h-px {dividerClass}" role="separator"></div>
    {:else}
      <button
        type="button"
        data-menu-index={i}
        class="flex h-[30px] w-full items-center gap-2.5 px-3 text-left text-xs transition-colors {translucent
          ? 'focus:bg-fg/10'
          : 'focus:bg-hover'} {openSubmenuIndex === i ? (translucent ? 'bg-fg/10' : 'bg-hover') : ''} {!row.disabled
          ? translucent
            ? 'hover:bg-fg/10'
            : 'hover:bg-hover'
          : ''}"
        class:text-danger={row.danger}
        class:text-fg={!row.danger}
        class:text-disabled={row.disabled}
        role={row.checked !== undefined ? "menuitemcheckbox" : "menuitem"}
        aria-checked={row.checked !== undefined ? row.checked : undefined}
        aria-haspopup={row.submenu ? "menu" : undefined}
        aria-expanded={row.submenu ? openSubmenuIndex === i : undefined}
        aria-disabled={row.disabled ? "true" : undefined}
        onpointerenter={(e) => {
          if (row.submenu && !row.disabled) {
            openSubmenu(i, e.currentTarget);
          } else if (openSubmenuIndex !== null && document.activeElement !== submenuSearchEl) {
            scheduleSubmenuClose();
          }
        }}
        onclick={(e) => pick(row, i, e.currentTarget)}
      >
        {#if hasIcons}
          <span
            class="grid shrink-0 place-items-center"
            class:text-muted={!translucent && !row.danger && !row.disabled}
            class:text-fg={translucent && !row.danger && !row.disabled}
            style="width:{iconSlotWidth}"
            aria-hidden="true"
          >
            {#if row.icon}
              {@const Icon = row.icon}
              <Icon size={row.size ?? iconSize} weight={row.weight ?? iconWeight} />
            {/if}
          </span>
        {/if}
        <span class="min-w-0 flex-1 truncate">{row.label}</span>
        {#if row.submenu}
          <CaretRightIcon
            size={12}
            weight="fill"
            class="shrink-0 {translucent ? 'text-fg/70' : 'text-muted'}"
            aria-hidden="true"
          />
        {:else if row.checked}
          <Check size="13" class="shrink-0 text-fg" aria-hidden="true" />
        {:else if row.hint}
          <span class="shrink-0 text-[11px] {translucent ? 'text-fg/70' : 'text-muted'}">{row.hint}</span>
        {/if}
      </button>
    {/if}
  {/each}
</div>

{#if activeSubmenu !== null}
  <div
    bind:this={submenuEl}
    class="fixed z-50 w-60 p-1 {menuSurfaceClass}"
    class:invisible={!submenuPlaced}
    class:motion-popover={submenuPlaced}
    style="left:{submenuLeft}px; top:{submenuTop}px"
    role="menu"
    aria-label="Playlists"
    tabindex="-1"
    data-context-submenu
    onpointerenter={clearSubmenuTimer}
    onpointerleave={() => {
      if (document.activeElement !== submenuSearchEl) {
        scheduleSubmenuClose();
      }
    }}
    onkeydown={activateSubmenu}
  >
    {#if activeSubmenu.searchPlaceholder}
      <div class="mb-1 flex h-8 items-center gap-2 border px-2.5 {submenuSurfaceSearchClass}">
        <MagnifyingGlassIcon
          size={14}
          class="shrink-0 {translucent ? 'text-fg/70' : 'text-muted'}"
          aria-hidden="true"
        />
        <input
          bind:this={submenuSearchEl}
          bind:value={submenuQuery}
          type="text"
          class="min-w-0 flex-1 bg-transparent text-xs text-fg {translucent
            ? 'placeholder:text-fg/55'
            : 'placeholder:text-muted'} focus:outline-none"
          placeholder={activeSubmenu.searchPlaceholder}
          aria-label={activeSubmenu.searchPlaceholder}
          autocomplete="off"
          spellcheck="false"
        />
      </div>
    {/if}

    {#if activeSubmenu.action}
      {@const action = activeSubmenu.action}
      <button
        type="button"
        class="flex h-[30px] w-full items-center gap-2.5 rounded-[4px] px-2 text-left text-xs text-fg transition-colors {translucent
          ? 'hover:bg-fg/10 focus:bg-fg/10'
          : 'hover:bg-hover focus:bg-hover'}"
        role="menuitem"
        aria-disabled={action.disabled ? "true" : undefined}
        onclick={() => activateMenuItem(action, onaction)}
      >
        {#if action.icon}
          {@const ActionIcon = action.icon}
          <span
            class="grid shrink-0 place-items-center {translucent ? 'text-fg/75' : 'text-muted'}"
            style="width:{iconSlotWidth}"
            aria-hidden="true"
          >
            <ActionIcon size={action.size ?? iconSize} weight={action.weight ?? iconWeight} />
          </span>
        {/if}
        <span class="min-w-0 flex-1 truncate">{action.label}</span>
      </button>
      <div class="my-1 h-px {dividerClass}" role="separator"></div>
    {/if}

    <div class="relative">
    <div
      id="context-submenu-scroll"
      bind:this={scrollEl}
      class="scroll-none max-h-[240px] overflow-y-auto pr-[18px]"
    >
      {#if filteredSubmenuItems.length === 0}
        <p class="px-2 py-2 text-xs {translucent ? 'text-fg/65' : 'text-muted'}">
          {submenuQuery.trim() ? (activeSubmenu.emptyLabel ?? "No matches") : "No playlists yet"}
        </p>
      {:else}
        {#each filteredSubmenuItems as sub, j (sub.label ?? j)}
          <button
            type="button"
            class="flex h-[30px] w-full items-center gap-2.5 rounded-[4px] px-2 text-left text-xs transition-colors {translucent
              ? 'focus:bg-fg/10'
              : 'focus:bg-hover'} {!sub.disabled
              ? translucent
                ? 'hover:bg-fg/10'
                : 'hover:bg-hover'
              : ''}"
            class:text-danger={sub.danger}
            class:text-fg={!sub.danger}
            class:text-disabled={sub.disabled}
            role="menuitem"
            aria-disabled={sub.disabled ? "true" : undefined}
            onclick={() => activateMenuItem(sub, onaction)}
          >
            <span class="min-w-0 flex-1 truncate">{sub.label}</span>
            {#if sub.hint}
              <span class="shrink-0 text-[11px] {translucent ? 'text-fg/65' : 'text-muted'}">{sub.hint}</span>
            {/if}
          </button>
        {/each}
      {/if}
    </div>
    <ScrollBar
      target={scrollEl ?? undefined}
      controlsId="context-submenu-scroll"
      label="Submenu scroll"
      contentKey={filteredSubmenuItems.length}
    />
    </div>
  </div>
{/if}

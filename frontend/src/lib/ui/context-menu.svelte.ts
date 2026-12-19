// Single root-mounted context menu so scrolling shelves cannot clip it and
// only one menu can be open at a time.

import type { Component } from "svelte";
import type { IconComponentProps, IconWeight } from "phosphor-svelte";
import type { Album, Playlist, Track } from "../types";

export type MenuKind =
  | "track"
  | "library"
  | "catalogue"
  | "playlist"
  | "queueTrack"
  | "upNextTrack"
  | "queueEmpty"
  | "playerTool";

export interface MenuTarget {
  kind: MenuKind;
  /** Domain identifier: track ref, library id, catalogue key, or playlist id. */
  id: string;
  label: string;
  libraryId: string;
  /** Inline items provided by the caller instead of deriving from `menuItemsFor`. */
  items?: MenuItem[];
  /** Translucent backdrop surface matching AlbumPlayer chrome. */
  variant?: "solid" | "translucent";
  /** Position menu above the anchor element instead of below the pointer. */
  placement?: "cursor" | "above";
  /** Explicit anchor bounds used by `above` placement (e.g., an enclosing toolbar). */
  anchorTop?: number;
  /** Attached when the opener already holds the row, avoiding a re-lookup. */
  track?: Track;
  selection?: Track[];
  selectedRefs?: string[];
  queueIndices?: number[];
  moreOnly?: boolean;
  onAction?: () => void;
  playlist?: Playlist;
  album?: Album;
  queueIndex?: number;
  liked?: boolean;
}

export interface MenuSubmenu {
  /** Optional search input placeholder; when set, filters `items` by label. */
  searchPlaceholder?: string;
  /** Pinned action row above the scrollable list (e.g., "New playlist"). */
  action?: MenuItem;
  /** Submenu rows (filtered when searchPlaceholder is used). */
  items: MenuItem[];
  /** Empty-state message when no items match or exist. */
  emptyLabel?: string;
}

export interface MenuItem {
  kind: "item" | "separator";
  resolve?: () => Promise<MenuItem>;
  label?: string;
  /** Phosphor icon component rendered before the label. */
  icon?: Component<IconComponentProps>;
  /** Phosphor icon weight; defaults to "fill". */
  weight?: IconWeight;
  /** Icon size in pixels or CSS length; falls back to the menu default (16). */
  size?: number | string;
  /** Right-aligned secondary text such as a shortcut or track count. */
  hint?: string;
  checked?: boolean;
  disabled?: boolean;
  danger?: boolean;
  /** Nested menu opened on hover or keyboard right-arrow / activate. */
  submenu?: MenuSubmenu;
  run?: () => void;
}

type ContainsTarget = {
  contains(other: unknown): boolean;
};

function hasContains(value: unknown): value is ContainsTarget {
  return (
    typeof value === "object" &&
    value !== null &&
    "contains" in value &&
    typeof (value as ContainsTarget).contains === "function"
  );
}

/**
 * Dismiss an open menu only on scrolls that can shift its anchor (or page-level
 * scrolls), ignoring unrelated sibling scroll containers like auto-scrolling lyrics.
 */
export function shouldDismissMenuOnScroll(
  target: EventTarget | ContainsTarget | null,
  menuEl: ContainsTarget | null,
  submenuEl: ContainsTarget | null,
  anchor: { isConnected?: boolean } | null,
): boolean {
  if (target && (menuEl?.contains(target) || submenuEl?.contains(target))) {
    return false;
  }
  if (anchor?.isConnected && hasContains(target) && !target.contains(anchor)) {
    return false;
  }
  return true;
}

export function filterSubmenuItems(items: MenuItem[], query: string): MenuItem[] {
  const q = query.trim().toLowerCase();
  if (q === "") {
    return items;
  }
  return items.filter((item) => (item.label ?? "").toLowerCase().includes(q));
}

/** Compute viewport-clamped context menu coordinates. */
export function computeMenuPosition(params: {
  x: number;
  y: number;
  width: number;
  height: number;
  viewportWidth: number;
  viewportHeight: number;
  margin?: number;
  gap?: number;
  placement?: "cursor" | "above";
  anchorTop?: number;
}): { left: number; top: number } {
  const margin = params.margin ?? 8;
  const gap = params.gap ?? 8;
  const left = Math.max(margin, Math.min(params.x, params.viewportWidth - params.width - margin));
  const desiredTop =
    params.placement === "above" && params.anchorTop !== undefined
      ? params.anchorTop - params.height - gap
      : params.y;
  const top = Math.max(margin, Math.min(desiredTop, params.viewportHeight - params.height - margin));

  return { left, top };
}

export const contextMenu = $state({
  open: false,
  x: 0,
  y: 0,
  target: null as MenuTarget | null,
  /** Element that opened the menu, for restoring focus on pick or Escape. */
  anchor: null as HTMLElement | null,
});

export function openContextMenu(e: MouseEvent, target: MenuTarget, anchor = e.currentTarget): void {
  // Block the webview menu and stop inner rows from opening an outer card's menu.
  e.preventDefault();
  e.stopPropagation();
  contextMenu.open = true;
  contextMenu.x = e.clientX;
  contextMenu.y = e.clientY;
  contextMenu.target = target;
  contextMenu.anchor = anchor as HTMLElement | null;
}

/** Restore focus only on pick or Escape; outside clicks already moved focus. */
export function closeContextMenu(restoreFocus = false): void {
  const anchor = contextMenu.anchor;
  contextMenu.open = false;
  contextMenu.target = null;
  contextMenu.anchor = null;
  if (restoreFocus && anchor?.isConnected) {
    anchor.focus();
  }
}

export function activateMenuItem(item: MenuItem, onAction?: () => void) {
  if (item.disabled || !item.run) return;
  closeContextMenu(true);
  item.run();
  onAction?.();
}

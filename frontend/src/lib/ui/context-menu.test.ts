import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import ArrowsLeftRightIcon from "phosphor-svelte/lib/ArrowsLeftRightIcon";
import ListPlusIcon from "phosphor-svelte/lib/ListPlusIcon";
import Play from "phosphor-svelte/lib/Play";
import Trash from "phosphor-svelte/lib/Trash";
import ContextMenu from "./ContextMenu.svelte";
import RemoveDownloadIcon from "./RemoveDownloadIcon.svelte";
import { menuItemsFor } from "./menu-items";
import {
  computeMenuPosition,
  filterSubmenuItems,
  shouldDismissMenuOnScroll,
  type MenuTarget,
} from "./context-menu.svelte";

const target: MenuTarget = {
  kind: "track",
  id: "track:1",
  label: "Song",
  libraryId: "local:1",
};

describe("ContextMenu icons", () => {
  it("renders default icons at size 16 with muted color on normal rows", () => {
    const { body } = render(ContextMenu, {
      props: {
        target,
        items: [{ kind: "item", label: "Play", icon: Play }],
      },
    });

    expect(body).toContain('width="16" height="16"');
    expect(body).toContain('width:16px');
    expect(body).toContain("text-muted");
    // Play regular path starts at M232.4,114.49
    expect(body).toContain("M232.4,114.49");
  });

  it("allows per-item size and weight overrides and menu-level iconSize fallback", () => {
    const { body } = render(ContextMenu, {
      props: {
        target,
        iconSize: 20,
        items: [
          { kind: "item", label: "Play", icon: Play },
          { kind: "item", label: "Filled", icon: Play, size: 18, weight: "fill" },
        ],
      },
    });

    expect(body).toContain('width="20" height="20"');
    expect(body).toContain('width:20px');
    expect(body).toContain('width="18" height="18"');
    // Play fill path starts at M240,128
    expect(body).toContain("M240,128");
  });

  it("omits text-muted on danger and disabled rows so icon inherits row color", () => {
    const { body } = render(ContextMenu, {
      props: {
        target,
        items: [
          { kind: "item", label: "Delete", icon: Trash, danger: true },
          { kind: "item", label: "Play", icon: Play, disabled: true },
        ],
      },
    });

    expect(body).not.toContain("text-muted");
    expect(body).toContain("text-danger");
    expect(body).toContain("text-disabled");
  });

  it("aligns icon-less rows when mixed and omits slots when no item has an icon", () => {
    const mixed = render(ContextMenu, {
      props: {
        target,
        items: [
          { kind: "item", label: "Play", icon: Play },
          { kind: "item", label: "Open" },
        ],
      },
    });

    const slotMatches = mixed.body.match(/style="width:16px"/g) ?? [];
    expect(slotMatches).toHaveLength(2);

    const plain = render(ContextMenu, {
      props: {
        target,
        items: [{ kind: "item", label: "Open" }],
      },
    });

    expect(plain.body).not.toContain("<svg");
    expect(plain.body).not.toContain("width:16px");
  });

  it("renders submenu triggers with icon, aria-haspopup, aria-expanded, and caret", () => {
    const { body } = render(ContextMenu, {
      props: {
        target,
        items: [
          {
            kind: "item",
            label: "Add to playlist",
            icon: ListPlusIcon,
            submenu: {
              searchPlaceholder: "Find a playlist",
              items: [{ kind: "item", label: "Mix" }],
            },
          },
        ],
      },
    });

    expect(body).toContain("Add to playlist");
    expect(body).toContain('aria-haspopup="menu"');
    expect(body).toContain('aria-expanded="false"');
    expect(body).toContain('width="16" height="16"');
    expect(body).toContain('width="12" height="12"');
  });

  it("renders RemoveDownloadIcon with Phosphor path and rectangular slash", () => {
    const { body } = render(ContextMenu, {
      props: {
        target,
        items: [{ kind: "item", label: "Remove download", icon: RemoveDownloadIcon, weight: "bold" }],
      },
    });

    expect(body).toContain("Remove download");
    expect(body).toContain('width="16" height="16"');
    expect(body).toContain('transform="rotate(45 128 128)"');
  });
});

describe("filterSubmenuItems", () => {
  const rows = [
    { kind: "item" as const, label: "forever my hero~" },
    { kind: "item" as const, label: "Dream vibes" },
    { kind: "item" as const, label: "WHITE NIGHT" },
  ];

  it("returns all items on empty or whitespace queries", () => {
    expect(filterSubmenuItems(rows, "")).toEqual(rows);
    expect(filterSubmenuItems(rows, "   ")).toEqual(rows);
  });

  it("matches case-insensitively and returns empty array when nothing matches", () => {
    expect(filterSubmenuItems(rows, "VIBES").map((r) => r.label)).toEqual(["Dream vibes"]);
    expect(filterSubmenuItems(rows, "night").map((r) => r.label)).toEqual(["WHITE NIGHT"]);
    expect(filterSubmenuItems(rows, "missing")).toEqual([]);
  });
});

describe("shouldDismissMenuOnScroll", () => {
  function makeNode(children: object[] = [], connected = true) {
    return {
      isConnected: connected,
      contains(other: unknown) {
        return other === this || children.includes(other as object);
      },
    };
  }

  it("ignores scrolling inside the menu or submenu", () => {
    const inner = makeNode();
    const menuEl = makeNode([inner]);
    const submenuEl = makeNode();
    const anchor = makeNode();
    const doc = makeNode([anchor, menuEl, submenuEl]);

    expect(shouldDismissMenuOnScroll(menuEl, menuEl, submenuEl, anchor)).toBe(false);
    expect(shouldDismissMenuOnScroll(inner, menuEl, submenuEl, anchor)).toBe(false);
    expect(shouldDismissMenuOnScroll(submenuEl, menuEl, submenuEl, anchor)).toBe(false);
    expect(shouldDismissMenuOnScroll(doc, menuEl, submenuEl, anchor)).toBe(true);
  });

  it("ignores unrelated sibling scroll containers such as auto-scrolling lyrics", () => {
    const anchor = makeNode();
    const lyricsScroll = makeNode();
    const queueScroll = makeNode([anchor]);
    const menuEl = makeNode();

    expect(shouldDismissMenuOnScroll(lyricsScroll, menuEl, null, anchor)).toBe(false);
    expect(shouldDismissMenuOnScroll(queueScroll, menuEl, null, anchor)).toBe(true);
  });

  it("dismisses when anchor is absent/disconnected or target has no containment (window)", () => {
    const disconnectedAnchor = makeNode([], false);
    const otherScroll = makeNode();
    const menuEl = makeNode();

    expect(shouldDismissMenuOnScroll(otherScroll, menuEl, null, disconnectedAnchor)).toBe(true);
    expect(shouldDismissMenuOnScroll(null, menuEl, null, makeNode())).toBe(true);
  });
});

describe("ContextMenu translucent AlbumPlayer variant", () => {
  it("renders borderless semi-transparent surface and font-display when variant is translucent", () => {
    const toolTarget: MenuTarget = {
      kind: "playerTool",
      id: "lyrics",
      label: "Lyrics",
      libraryId: "",
      variant: "translucent",
      placement: "above",
      items: [{ kind: "item", label: "Switch lyrics", icon: ArrowsLeftRightIcon }],
    };

    const resolved = menuItemsFor(toolTarget, {} as never);
    expect(resolved).toHaveLength(1);
    expect(resolved[0]?.label).toBe("Switch lyrics");

    const { body } = render(ContextMenu, {
      props: {
        target: toolTarget,
        items: resolved,
      },
    });

    expect(body).toContain("bg-surface/55");
    expect(body).toContain("font-display");
    expect(body).toContain("backdrop-blur-md");
    expect(body).toContain("Switch lyrics");
    expect(body).not.toContain("border ");
    expect(body).not.toContain("border-line");
    expect(body).not.toContain("shadow-menu");
  });

  it("places menu above anchorTop when placement is above", () => {
    expect(
      computeMenuPosition({
        x: 900,
        y: 660,
        width: 192,
        height: 38,
        viewportWidth: 1080,
        viewportHeight: 720,
        placement: "above",
        anchorTop: 642,
      }),
    ).toEqual({ left: 880, top: 596 });
  });
});

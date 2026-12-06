import { describe, expect, it } from "vitest";
import { stabilizeSyncedOrder } from "./catalogue-order";

interface Item {
  id: string;
  label: string;
}

describe("stabilizeSyncedOrder", () => {
  it("preserves prior catalogue order on sync when no entries are added or removed", () => {
    const prevOrder = ["a", "b", "c"];
    const synced: Item[] = [
      { id: "c", label: "C updated" },
      { id: "a", label: "A updated" },
      { id: "b", label: "B updated" },
    ];

    const out = stabilizeSyncedOrder(prevOrder, synced, (item) => item.id, true);

    expect(out.keys).toEqual(["a", "b", "c"]);
    expect(out.items).toEqual([
      { id: "a", label: "A updated" },
      { id: "b", label: "B updated" },
      { id: "c", label: "C updated" },
    ]);
  });

  it("adopts synced order when an entry is added or removed", () => {
    const prevOrder = ["a", "b", "c"];
    const added: Item[] = [
      { id: "d", label: "D" },
      { id: "a", label: "A" },
      { id: "b", label: "B" },
      { id: "c", label: "C" },
    ];
    const outAdd = stabilizeSyncedOrder(prevOrder, added, (item) => item.id, true);
    expect(outAdd.keys).toEqual(["d", "a", "b", "c"]);

    const deleted: Item[] = [
      { id: "c", label: "C" },
      { id: "a", label: "A" },
    ];
    const outDel = stabilizeSyncedOrder(prevOrder, deleted, (item) => item.id, true);
    expect(outDel.keys).toEqual(["c", "a"]);

    const replaced: Item[] = [
      { id: "d", label: "D" },
      { id: "a", label: "A" },
      { id: "b", label: "B" },
    ];
    const outReplace = stabilizeSyncedOrder(prevOrder, replaced, (item) => item.id, true);
    expect(outReplace.keys).toEqual(["d", "a", "b"]);
  });

  it("adopts incoming order when preserveOrder is false", () => {
    const out = stabilizeSyncedOrder(
      ["a", "b"],
      [
        { id: "b", label: "B" },
        { id: "a", label: "A" },
      ],
      (item) => item.id,
      false,
    );
    expect(out.keys).toEqual(["b", "a"]);
  });
});

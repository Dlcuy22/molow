import OverlayIcon from "./ui/OverlayIcon.svelte";
import { showToast } from "./toast";

export function showOverlayToast(on: boolean): void {
  showToast({
    key: "overlay",
    kind: "tile",
    label: on ? "Overlay ON" : "Overlay OFF",
    icon: OverlayIcon,
    iconProps: { active: on },
  });
}

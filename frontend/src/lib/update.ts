import { writable } from "svelte/store";
import type { UpdateProgressEvent } from "../../bindings/github.com/dlcuy22/molow/backend/models";

export const updateProgress = writable<UpdateProgressEvent | null>(null);

export function formatUpdateKB(bytes: number): string {
  const kb = Math.max(0, Math.round(bytes / 1024));
  return `${kb.toLocaleString("en-US")} KB`;
}

export function formatUpdateDownloaded(written: number, total: number): string {
  const doneKb = Math.max(0, Math.round(written / 1024)).toLocaleString("en-US");
  if (total > 0) {
    const totalKb = Math.max(1, Math.round(total / 1024)).toLocaleString("en-US");
    return `${doneKb} / ${totalKb} KB`;
  }
  return `${doneKb} KB`;
}

export function formatUpdateSpeed(bytesPerSec: number): string {
  const mbps = Math.max(0, bytesPerSec) / (1024 * 1024);
  return `${mbps.toFixed(2)} MBps`;
}

export interface LinuxManualPkg {
  ext: ".deb" | ".pkg.tar.zst" | ".rpm";
  label: string;
  filename: string;
  command: string;
}

export function linuxManualPackages(
  installMethod: string,
  version: string,
  arch: string,
  assetName?: string,
): LinuxManualPkg[] {
  const ver = version || "<version>";
  const normalizedArch = arch || "amd64";
  const rpmArch =
    normalizedArch === "amd64"
      ? "x86_64"
      : normalizedArch === "arm64"
        ? "aarch64"
        : normalizedArch;

  const debFile =
    installMethod === "deb" && assetName ? assetName : `molow-${ver}-${normalizedArch}.deb`;
  const archFile =
    installMethod === "arch" && assetName ? assetName : `molow-${ver}-${rpmArch}.pkg.tar.zst`;
  const rpmFile =
    installMethod === "rpm" && assetName ? assetName : `molow-${ver}-${rpmArch}.rpm`;

  const all: Record<string, LinuxManualPkg> = {
    deb: {
      ext: ".deb",
      label: "Debian / Ubuntu (.deb)",
      filename: debFile,
      command: `sudo apt install ./${debFile}`,
    },
    arch: {
      ext: ".pkg.tar.zst",
      label: "Arch Linux (.pkg.tar.zst)",
      filename: archFile,
      command: `sudo pacman -U ${archFile}`,
    },
    rpm: {
      ext: ".rpm",
      label: "Fedora / RHEL (.rpm)",
      filename: rpmFile,
      command: `sudo dnf install ./${rpmFile}`,
    },
  };

  if (installMethod in all) {
    return [all[installMethod]];
  }
  return [all.deb, all.arch, all.rpm];
}

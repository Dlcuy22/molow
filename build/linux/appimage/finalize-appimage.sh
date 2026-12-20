#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$1"
APP_NAME="$2"
DESKTOP_ID="$3"
GOARCH_TARGET="$4"

case "$GOARCH_TARGET" in
  amd64) APPIMAGE_ARCH="x86_64" ;;
  arm64) APPIMAGE_ARCH="aarch64" ;;
  *)
    echo "Unsupported AppImage architecture: $GOARCH_TARGET" >&2
    exit 1
    ;;
esac

BUILD_DIR="${ROOT_DIR}/build/linux/appimage/build"
APPIMAGE="${ROOT_DIR}/bin/${APP_NAME}-${APPIMAGE_ARCH}.AppImage"
LINUXDEPLOY="${BUILD_DIR}/linuxdeploy-${APPIMAGE_ARCH}.AppImage"
APPDIR="${BUILD_DIR}/${APP_NAME}-${APPIMAGE_ARCH}.AppDir"
SIMPLE_BIN="${ROOT_DIR}/bin/${APP_NAME}-simple"

if [ ! -x "$SIMPLE_BIN" ]; then
  echo "Simple UI binary not found: $SIMPLE_BIN" >&2
  exit 1
fi
if [ ! -x "$LINUXDEPLOY" ]; then
  echo "linuxdeploy not found: $LINUXDEPLOY" >&2
  exit 1
fi

TMP_WORK=""
cleanup() {
  if [ -n "$TMP_WORK" ] && [ -d "$TMP_WORK" ]; then
    rm -rf "$TMP_WORK"
  fi
}
trap cleanup EXIT

TMP_WORK="$(mktemp -d "${BUILD_DIR}/.finalize-XXXXXX")"

# Reuse the AppDir already staged with relocated WebKit helpers by
# wails3 generate appimage; extract only if absent.
if [ ! -d "$APPDIR" ]; then
  (cd "$TMP_WORK" && "$APPIMAGE" --appimage-extract >/dev/null)
  APPDIR="${TMP_WORK}/squashfs-root"
fi

install -Dm755 "$SIMPLE_BIN" "${APPDIR}/usr/bin/${APP_NAME}-simple"
install -Dm644 "${ROOT_DIR}/build/appicon.png" "${APPDIR}/usr/share/icons/hicolor/256x256/apps/${DESKTOP_ID}.png"
install -Dm644 "${ROOT_DIR}/build/appicon.svg" "${APPDIR}/usr/share/icons/hicolor/scalable/apps/${DESKTOP_ID}.svg"

OUT_NAME="$(basename "$APPIMAGE")"
(
  cd "$TMP_WORK"
  NO_STRIP=1 OUTPUT="$OUT_NAME" "$LINUXDEPLOY" --appimage-extract-and-run --appdir "$APPDIR" --output appimage
)
mv -f "${TMP_WORK}/${OUT_NAME}" "$APPIMAGE"
chmod 755 "$APPIMAGE"

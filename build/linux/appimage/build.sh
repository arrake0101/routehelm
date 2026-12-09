#!/usr/bin/env bash
# Copyright (c) 2018-Present Lea Anthony
# SPDX-License-Identifier: MIT

# Fail script on any error
set -euxo pipefail

# Define variables
APP_DIR="${APP_NAME}.AppDir"
BUNDLE_BIN_DIR="${BUNDLE_BIN_DIR:-../../../bin/bin}"
# Default to Slim (RH_BUNDLE_SINGBOX=0); set RH_BUNDLE_SINGBOX=1 for Offline Full AppImage.
RH_BUNDLE_SINGBOX="${RH_BUNDLE_SINGBOX:-0}"

# Create AppDir structure
mkdir -p "${APP_DIR}/usr/bin"
cp -r "${APP_BINARY}" "${APP_DIR}/usr/bin/"
cp "${ICON_PATH}" "${APP_DIR}/"
cp "${DESKTOP_FILE}" "${APP_DIR}/"

# Bundle external sidecars relative to os.Executable():
# - Always include routehelm-service when present.
# - Include sing-box + GPL-3.0 notice only when RH_BUNDLE_SINGBOX=1 (Offline Full).
if [[ -d "${BUNDLE_BIN_DIR}" ]]; then
    mkdir -p "${APP_DIR}/usr/bin/bin"
    if [[ -f "${BUNDLE_BIN_DIR}/routehelm-service" ]]; then
        cp "${BUNDLE_BIN_DIR}/routehelm-service" "${APP_DIR}/usr/bin/bin/routehelm-service"
        chmod 0755 "${APP_DIR}/usr/bin/bin/routehelm-service"
    fi
    if [[ "${RH_BUNDLE_SINGBOX}" == "1" ]]; then
        cp "${BUNDLE_BIN_DIR}/sing-box" "${APP_DIR}/usr/bin/bin/sing-box"
        chmod 0755 "${APP_DIR}/usr/bin/bin/sing-box"
        cp "${BUNDLE_BIN_DIR}/THIRD_PARTY_SINGBOX_LICENSE.txt" "${APP_DIR}/usr/bin/bin/THIRD_PARTY_SINGBOX_LICENSE.txt"
        chmod 0644 "${APP_DIR}/usr/bin/bin/THIRD_PARTY_SINGBOX_LICENSE.txt"
    fi
fi

if [[ $(uname -m) == *x86_64* ]]; then
    # Download linuxdeploy and make it executable
    wget -q -4 -N https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-x86_64.AppImage
    chmod +x linuxdeploy-x86_64.AppImage

    # Run linuxdeploy to bundle the application
    NO_STRIP=1 ./linuxdeploy-x86_64.AppImage --appdir "${APP_DIR}" --output appimage
else
    # Download linuxdeploy and make it executable (arm64)
    wget -q -4 -N https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-aarch64.AppImage
    chmod +x linuxdeploy-aarch64.AppImage

    # Run linuxdeploy to bundle the application (arm64)
    NO_STRIP=1 ./linuxdeploy-aarch64.AppImage --appdir "${APP_DIR}" --output appimage
fi

# Rename the generated AppImage
mv "${APP_NAME}"*.AppImage "${APP_NAME}.AppImage"

# Repack squashfs with xz (+ x86 BCJ filter on x86_64) when mksquashfs is available
if command -v mksquashfs >/dev/null 2>&1 && command -v unsquashfs >/dev/null 2>&1; then
    OFFSET="$("./${APP_NAME}.AppImage" --appimage-offset 2>/dev/null || true)"
    if [[ "$OFFSET" =~ ^[0-9]+$ ]] && [[ "$OFFSET" -gt 0 ]]; then
        BCJ_ARGS=()
        if [[ $(uname -m) == *x86_64* ]]; then
            BCJ_ARGS=(-Xbcj x86)
        fi
        APPIMG_TMP="$(mktemp -d)"
        head -c "$OFFSET" "${APP_NAME}.AppImage" > "${APPIMG_TMP}/runtime.hdr"
        mksquashfs "${APP_DIR}" "${APPIMG_TMP}/app.squashfs" -root-owned -noappend -comp xz "${BCJ_ARGS[@]}" -b 1M >/dev/null
        cat "${APPIMG_TMP}/runtime.hdr" "${APPIMG_TMP}/app.squashfs" > "${APPIMG_TMP}/repacked.AppImage"
        chmod +x "${APPIMG_TMP}/repacked.AppImage"
        NEW_OFFSET="$("${APPIMG_TMP}/repacked.AppImage" --appimage-offset 2>/dev/null || true)"
        if [[ "$NEW_OFFSET" == "$OFFSET" ]] && unsquashfs -l "${APPIMG_TMP}/app.squashfs" >/dev/null 2>&1; then
            mv -f "${APPIMG_TMP}/repacked.AppImage" "${APP_NAME}.AppImage"
        fi
        rm -rf "${APPIMG_TMP}"
    fi
fi

#!/usr/bin/env bash
# Copyright (c) 2018-Present Lea Anthony
# SPDX-License-Identifier: MIT

# Fail script on any error
set -euxo pipefail

# Define variables
APP_DIR="${APP_NAME}.AppDir"
BUNDLE_BIN_DIR="${BUNDLE_BIN_DIR:-../../../bin/bin}"

# Create AppDir structure
mkdir -p "${APP_DIR}/usr/bin"
cp -r "${APP_BINARY}" "${APP_DIR}/usr/bin/"
cp "${ICON_PATH}" "${APP_DIR}/"
cp "${DESKTOP_FILE}" "${APP_DIR}/"

# Bundle external sidecars (sing-box, routehelm-service, GPL-3.0 notice) relative to os.Executable()
if [[ -d "${BUNDLE_BIN_DIR}" ]]; then
    mkdir -p "${APP_DIR}/usr/bin/bin"
    for sidecar in sing-box routehelm-service; do
        if [[ -f "${BUNDLE_BIN_DIR}/${sidecar}" ]]; then
            cp "${BUNDLE_BIN_DIR}/${sidecar}" "${APP_DIR}/usr/bin/bin/${sidecar}"
            chmod 0755 "${APP_DIR}/usr/bin/bin/${sidecar}"
        fi
    done
    if [[ -f "${BUNDLE_BIN_DIR}/THIRD_PARTY_SINGBOX_LICENSE.txt" ]]; then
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

#!/bin/sh
set -e

# Stop and disable routehelm-service.service on package removal (Debian: remove/deconfigure/purge; RPM: $1=0)
ACTION="${1:-remove}"
case "$ACTION" in
  remove|deconfigure|purge|0)
    if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
      if systemctl is-active --quiet routehelm-service.service 2>/dev/null; then
        systemctl stop routehelm-service.service >/dev/null 2>&1 || true
      fi
      if systemctl is-enabled --quiet routehelm-service.service 2>/dev/null; then
        systemctl disable routehelm-service.service >/dev/null 2>&1 || true
      fi
    fi
    ;;
esac

exit 0

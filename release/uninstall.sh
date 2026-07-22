#!/usr/bin/env bash
# WireMesh uninstall script — removes controller and node agent
set -euo pipefail

MODE="${1:-controller}"
DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh}"

case "${MODE}" in
  controller)
    DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh-control}"
    echo "=== Uninstalling WireMesh controller ==="

    if command -v systemctl >/dev/null 2>&1; then
      systemctl stop wiremesh-control.service 2>/dev/null || true
      systemctl disable wiremesh-control.service 2>/dev/null || true
      rm -f /etc/systemd/system/wiremesh-control.service
      systemctl daemon-reload 2>/dev/null || true
    fi

    rm -f /usr/local/bin/wiremesh-control

    if [[ -d "${DATA_DIR}" ]]; then
      echo "Data directory ${DATA_DIR} preserved. Remove manually if needed: rm -rf ${DATA_DIR}"
    fi
    echo "Controller uninstalled."
    ;;

  agent)
    DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh}"
    echo "=== Uninstalling WireMesh agent ==="

    if command -v systemctl >/dev/null 2>&1; then
      systemctl stop wiremesh-agent.service 2>/dev/null || true
      systemctl disable wiremesh-agent.service 2>/dev/null || true
      rm -f /etc/systemd/system/wiremesh-agent.service
      systemctl daemon-reload 2>/dev/null || true
    fi

    rm -f /usr/local/bin/wiremesh-agent
    rm -f /usr/local/bin/wiremesh-bootstrap

    if [[ -d "${DATA_DIR}" ]]; then
      echo "Data directory ${DATA_DIR} preserved. Remove manually if needed: rm -rf ${DATA_DIR}"
    fi
    echo "Agent uninstalled."
    ;;

  all)
    "$0" controller
    "$0" agent
    ;;

  *)
    echo "Usage: $0 {controller|agent|all}"
    exit 1
    ;;
esac

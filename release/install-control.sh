#!/usr/bin/env bash
# WireMesh controller one-click install (§7.1)
set -euo pipefail

DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh-control}"
LISTEN_HOST="${WIREMESH_LISTEN_HOST:-$(hostname -f 2>/dev/null || echo localhost)}"
LISTEN_PORT="${WIREMESH_LISTEN_PORT:-8443}"
ADMIN_PASS="${WIREMESH_ADMIN_PASSWORD:-}"

if [[ -z "${ADMIN_PASS}" ]]; then
  echo "WIREMESH_ADMIN_PASSWORD is required" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "${ARCH}" in
  x86_64) GOARCH=amd64 ;;
  aarch64|arm64) GOARCH=arm64 ;;
  *) echo "unsupported arch: ${ARCH}" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "${TMP}"' EXIT

RELEASE_BASE="${WIREMESH_RELEASE_URL:-https://raw.githubusercontent.com/FengYuchen1314/anylink/master}"
if command -v curl >/dev/null 2>&1; then
  curl -fsSL "${RELEASE_BASE}/release/install-control.sh" -o "${TMP}/install-control.sh" || true
fi

if [[ ! -x "${WIREMESH_CONTROL_BIN:-}" ]]; then
  if command -v go >/dev/null 2>&1; then
    GOOS=linux GOARCH="${GOARCH}" CGO_ENABLED=0 go build -o "${TMP}/wiremesh-control" ./cmd/wiremesh-control
    WIREMESH_CONTROL_BIN="${TMP}/wiremesh-control"
  else
    echo "install wiremesh-control binary or set WIREMESH_CONTROL_BIN" >&2
    exit 1
  fi
fi

install -d -m 700 "${DATA_DIR}"
"${WIREMESH_CONTROL_BIN}" install \
  --data-dir "${DATA_DIR}" \
  --listen-host "${LISTEN_HOST}" \
  --listen-port "${LISTEN_PORT}" \
  --admin-password "${ADMIN_PASS}"

UNIT_SRC="${DATA_DIR}/systemd/wiremesh-control.service"
if [[ -f "${UNIT_SRC}" ]] && command -v systemctl >/dev/null 2>&1; then
  install -m 644 "${UNIT_SRC}" /etc/systemd/system/wiremesh-control.service
  systemctl daemon-reload
  systemctl enable --now wiremesh-control.service
fi

echo "WireMesh controller installed under ${DATA_DIR}"

#!/usr/bin/env bash
# WireMesh controller one-click install
set -euo pipefail

DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh-control}"
LISTEN_HOST="${WIREMESH_LISTEN_HOST:-$(hostname -f 2>/dev/null || echo localhost)}"
LISTEN_PORT="${WIREMESH_LISTEN_PORT:-8443}"
ADMIN_PASS="${WIREMESH_ADMIN_PASSWORD:-}"
REPO="${WIREMESH_GITHUB_REPO:-FengYuchen1314/anylink}"
VERSION="${WIREMESH_VERSION:-latest}"
DISABLE_TLS="${WIREMESH_DISABLE_TLS:-false}"

if [[ -z "${ADMIN_PASS}" ]]; then
  echo "WIREMESH_ADMIN_PASSWORD is required" >&2
  exit 1
fi

# Fix sudo "unable to resolve host" warning on VPS
if ! grep -q "$(hostname)" /etc/hosts 2>/dev/null; then
  echo "127.0.0.1 $(hostname)" >> /etc/hosts
fi

ARCH="$(uname -m)"
case "${ARCH}" in
  x86_64) GOARCH=amd64 ;;
  aarch64|arm64) GOARCH=arm64 ;;
  *) echo "unsupported arch: ${ARCH}" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "${TMP}"' EXIT

BIN="${WIREMESH_CONTROL_BIN:-}"
if [[ -z "${BIN}" || ! -x "${BIN}" ]]; then
  ASSET="wiremesh-control-linux-${GOARCH}"
  if [[ "${VERSION}" == "latest" ]]; then
    URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"
  else
    URL="https://github.com/${REPO}/releases/download/${VERSION}/${ASSET}"
  fi
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "${URL}" -o "${TMP}/wiremesh-control"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "${TMP}/wiremesh-control" "${URL}"
  else
    echo "curl or wget required to download ${ASSET}" >&2
    exit 1
  fi
  chmod +x "${TMP}/wiremesh-control"
  BIN="${TMP}/wiremesh-control"
fi

install -d -m 700 "${DATA_DIR}"
install -d -m 755 /usr/local/bin
install -m 755 "${BIN}" /usr/local/bin/wiremesh-control

/usr/local/bin/wiremesh-control install \
  --data-dir "${DATA_DIR}" \
  --listen-host "${LISTEN_HOST}" \
  --listen-port "${LISTEN_PORT}" \
  --admin-password "${ADMIN_PASS}"

UNIT_SRC="${DATA_DIR}/systemd/wiremesh-control.service"
if [[ -f "${UNIT_SRC}" ]] && command -v systemctl >/dev/null 2>&1; then
  UNIT_TMP="$(mktemp "${TMP}/wiremesh-control.service.XXXXXX")"
  RUN_ARGS="run --data-dir '${DATA_DIR}'"
  if [[ "${DISABLE_TLS}" == "true" ]]; then
    RUN_ARGS="run --disable-tls --data-dir '${DATA_DIR}'"
  fi
  sed -e "s|^ExecStart=.*|ExecStart=/usr/local/bin/wiremesh-control ${RUN_ARGS}|" \
      -e '/^Environment=WIREMESH_ADMIN_PASSWORD=/d' \
      "${UNIT_SRC}" > "${UNIT_TMP}"
  install -m 644 "${UNIT_TMP}" /etc/systemd/system/wiremesh-control.service
  systemctl daemon-reload
  systemctl enable --now wiremesh-control.service
fi

if [[ "${DISABLE_TLS}" == "true" ]]; then
  echo "WireMesh controller installed under ${DATA_DIR} (plain HTTP mode)"
  echo "Place behind a reverse proxy for HTTPS termination."
else
  echo "WireMesh controller installed under ${DATA_DIR}"
  echo "Admin password is the value of WIREMESH_ADMIN_PASSWORD used at install time."
fi

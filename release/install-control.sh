#!/usr/bin/env bash
# WireMesh controller one-click installer / upgrader.
set -euo pipefail

DATA_DIR="${WIREMESH_DATA_DIR:-/var/lib/wiremesh-control}"
LISTEN_PORT="${WIREMESH_LISTEN_PORT:-8443}"
LISTEN_PORT_EXPLICIT=false
if [[ -n "${WIREMESH_LISTEN_PORT:-}" ]]; then LISTEN_PORT_EXPLICIT=true; fi
LISTEN_ADDR="${WIREMESH_LISTEN_ADDR:-:${LISTEN_PORT}}"
LISTEN_ADDR_EXPLICIT=false
if [[ -n "${WIREMESH_LISTEN_ADDR:-}" ]]; then LISTEN_ADDR_EXPLICIT=true; fi
PUBLIC_URL="${WIREMESH_PUBLIC_URL:-}"
PUBLIC_URL_EXPLICIT=false
if [[ -n "${PUBLIC_URL}" ]]; then PUBLIC_URL_EXPLICIT=true; fi
PUBLIC_HOST="${WIREMESH_PUBLIC_HOST:-}"
PROXY_LISTEN="${WIREMESH_PROXY_LISTEN:-}"
PROXY_LISTEN_EXPLICIT=false
if [[ -n "${WIREMESH_PROXY_LISTEN:-}" ]]; then PROXY_LISTEN_EXPLICIT=true; fi
ADMIN_PASS="${WIREMESH_ADMIN_PASSWORD:-}"
REPO="${WIREMESH_GITHUB_REPO:-FengYuchen1314/anylink}"
VERSION="${WIREMESH_VERSION:-latest}"
SERVICE_USER="${WIREMESH_SERVICE_USER:-wiremesh-control}"
SERVICE_USER_EXPLICIT=false
if [[ -n "${WIREMESH_SERVICE_USER:-}" ]]; then SERVICE_USER_EXPLICIT=true; fi
ALLOW_UNVERIFIED="${WIREMESH_ALLOW_UNVERIFIED:-false}"
ASSET_DIR="${WIREMESH_ASSET_DIR:-}"
CONTROL_BIN="${WIREMESH_CONTROL_BIN:-}"

if [[ "$(uname -s)" != "Linux" ]]; then
  echo "WireMesh controller installation requires Linux." >&2
  exit 1
fi
if [[ "$(id -u)" -ne 0 ]]; then
  echo "WireMesh controller installation must run as root (use sudo)." >&2
  exit 1
fi
if [[ "${DATA_DIR}" != /* || -L "${DATA_DIR}" ]]; then
  echo "WIREMESH_DATA_DIR must be an absolute path and not a symbolic link." >&2
  exit 1
fi
DATA_DIR="$(readlink -m -- "${DATA_DIR}")"
case "${DATA_DIR}" in
  /|/bin|/boot|/dev|/etc|/home|/lib|/lib64|/opt|/proc|/root|/run|/sbin|/srv|/sys|/tmp|/usr|/var|/var/lib)
    echo "Refusing unsafe WIREMESH_DATA_DIR: ${DATA_DIR}" >&2
    exit 1
    ;;
esac
if [[ ! "${SERVICE_USER}" =~ ^[a-z_][a-z0-9_-]{0,30}$ ]]; then
  echo "WIREMESH_SERVICE_USER is invalid." >&2
  exit 1
fi
if ! command -v systemctl >/dev/null 2>&1 || [[ ! -d /run/systemd/system ]]; then
  echo "A running systemd instance is required." >&2
  exit 1
fi
if [[ "${WIREMESH_DISABLE_TLS:-false}" == "true" ]]; then
  echo "WIREMESH_DISABLE_TLS is no longer supported because it disables Agent mTLS." >&2
  echo "Use WIREMESH_PROXY_LISTEN=127.0.0.1:8080 for a local HTTP UI reverse-proxy upstream." >&2
  exit 1
fi
ARCH="$(uname -m)"
case "${ARCH}" in
  x86_64) GOARCH=amd64 ;;
  aarch64|arm64) GOARCH=arm64 ;;
  *) echo "Unsupported architecture: ${ARCH}" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
SUCCESS=false
MUTATED=false
HAD_OLD=false
HAD_UNIT=false
HAD_DATA_UNIT=false
CREATED_SERVICE_GROUP=false
CREATED_SERVICE_USER=false
OLD_BIN="${TMP}/wiremesh-control.old"
OLD_UNIT="${TMP}/wiremesh-control.service.old"
OLD_DATA_UNIT="${TMP}/wiremesh-control.data-unit.old"
cleanup() {
  local rc=$?
  if [[ "${SUCCESS}" != true && "${MUTATED}" == true ]]; then
    if [[ "${HAD_OLD}" == true && -f "${OLD_BIN}" ]]; then
      install -m 755 "${OLD_BIN}" /usr/local/bin/wiremesh-control || true
    else
      rm -f -- /usr/local/bin/wiremesh-control
    fi
    if [[ "${HAD_UNIT}" == true && -f "${OLD_UNIT}" ]]; then
      install -m 644 "${OLD_UNIT}" /etc/systemd/system/wiremesh-control.service || true
    else
      rm -f -- /etc/systemd/system/wiremesh-control.service
    fi
    if [[ "${HAD_DATA_UNIT}" == true && -f "${OLD_DATA_UNIT}" ]]; then
      install -m 644 "${OLD_DATA_UNIT}" "${DATA_DIR}/systemd/wiremesh-control.service" || true
    else
      rm -f -- "${DATA_DIR}/systemd/wiremesh-control.service"
    fi
    systemctl daemon-reload >/dev/null 2>&1 || true
    if [[ "${HAD_OLD}" == true && "${HAD_UNIT}" == true ]]; then
      systemctl start wiremesh-control.service >/dev/null 2>&1 || true
    fi
    if [[ "${CREATED_SERVICE_USER}" == true ]]; then
      userdel "${SERVICE_USER}" >/dev/null 2>&1 || true
    fi
    if [[ "${CREATED_SERVICE_GROUP}" == true ]]; then
      groupdel "${SERVICE_USER}" >/dev/null 2>&1 || true
    fi
  fi
  rm -rf -- "${TMP}"
  return "${rc}"
}
trap cleanup EXIT

INITIALIZED=false
IDENTITY_FILE="${DATA_DIR}/identity/identity.json"
if [[ -f "${IDENTITY_FILE}" ]]; then
  INITIALIZED=true
  if [[ "${LISTEN_PORT_EXPLICIT}" != true ]]; then
    saved_port="$(sed -nE 's/^[[:space:]]*"listen_port"[[:space:]]*:[[:space:]]*([0-9]+).*/\1/p' "${IDENTITY_FILE}" | head -n1)"
    if [[ -n "${saved_port}" ]]; then LISTEN_PORT="${saved_port}"; fi
  fi
  saved_unit="${DATA_DIR}/systemd/wiremesh-control.service"
  if [[ "${LISTEN_ADDR_EXPLICIT}" != true ]]; then
    saved_listen=""
    if [[ -f "${saved_unit}" ]]; then
      saved_listen="$(sed -nE 's/.*"--listen"[[:space:]]+"([^"]+)".*/\1/p' "${saved_unit}" | head -n1)"
    fi
    LISTEN_ADDR="${saved_listen:-:${LISTEN_PORT}}"
  fi
  if [[ "${PROXY_LISTEN_EXPLICIT}" != true && -f "${saved_unit}" ]]; then
    saved_proxy="$(sed -nE 's/.*"--proxy-listen"[[:space:]]+"([^"]+)".*/\1/p' "${saved_unit}" | head -n1)"
    if [[ -n "${saved_proxy}" ]]; then PROXY_LISTEN="${saved_proxy}"; fi
  fi
  if [[ "${SERVICE_USER_EXPLICIT}" != true && -f "${saved_unit}" ]]; then
    saved_user="$(sed -nE 's/^User=([^[:space:]]+).*/\1/p' "${saved_unit}" | head -n1)"
    if [[ -n "${saved_user}" ]]; then SERVICE_USER="${saved_user}"; fi
  fi
fi
if [[ ! "${LISTEN_PORT}" =~ ^[0-9]+$ ]] || (( LISTEN_PORT < 1 || LISTEN_PORT > 65535 )); then
  echo "WIREMESH_LISTEN_PORT must be between 1 and 65535." >&2
  exit 1
fi
if [[ ! "${SERVICE_USER}" =~ ^[a-z_][a-z0-9_-]{0,30}$ ]]; then
  echo "WIREMESH_SERVICE_USER is invalid." >&2
  exit 1
fi
if [[ "${LISTEN_ADDR}" =~ ^\[([^]]+)\]:([0-9]+)$ ]]; then
  HEALTH_HOST="${BASH_REMATCH[1]}"
  HEALTH_PORT="${BASH_REMATCH[2]}"
elif [[ "${LISTEN_ADDR}" =~ ^([^:]*):([0-9]+)$ ]]; then
  HEALTH_HOST="${BASH_REMATCH[1]}"
  HEALTH_PORT="${BASH_REMATCH[2]}"
else
  echo "WIREMESH_LISTEN_ADDR must be host:port (IPv6 must use [address]:port)." >&2
  exit 1
fi
if (( HEALTH_PORT < 1 || HEALTH_PORT > 65535 )); then
  echo "WIREMESH_LISTEN_ADDR port must be between 1 and 65535." >&2
  exit 1
fi
case "${HEALTH_HOST}" in ""|0.0.0.0|::) HEALTH_HOST=localhost ;; esac
if [[ "${HEALTH_HOST}" == *:* ]]; then
  HEALTH_URL="https://[${HEALTH_HOST}]:${HEALTH_PORT}/healthz"
else
  HEALTH_URL="https://${HEALTH_HOST}:${HEALTH_PORT}/healthz"
fi

download() {
  local url="$1" dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fL --retry 3 --retry-delay 2 --proto '=https' --tlsv1.2 "${url}" -o "${dest}"
  elif command -v wget >/dev/null 2>&1; then
    wget --https-only --tries=3 -qO "${dest}" "${url}"
  else
    echo "curl or wget is required." >&2
    exit 1
  fi
}

if [[ -z "${PUBLIC_URL}" && "${INITIALIZED}" != true ]]; then
  if [[ -z "${PUBLIC_HOST}" ]]; then
    legacy_host="${WIREMESH_LISTEN_HOST:-}"
    if [[ -n "${legacy_host}" && "${legacy_host}" != "0.0.0.0" && "${legacy_host}" != "::" ]]; then
      PUBLIC_HOST="${legacy_host}"
    else
      PUBLIC_HOST="$(hostname -f 2>/dev/null || true)"
      if [[ -z "${PUBLIC_HOST}" || "${PUBLIC_HOST}" == "localhost" ]]; then
        PUBLIC_HOST="$(hostname -I 2>/dev/null | awk '{print $1}')"
      fi
    fi
  fi
  if [[ -z "${PUBLIC_HOST}" ]]; then
    echo "Unable to determine a public host. Set WIREMESH_PUBLIC_URL=https://host:${LISTEN_PORT}." >&2
    exit 1
  fi
  if [[ "${PUBLIC_HOST}" == *:* && "${PUBLIC_HOST}" != \[*\] ]]; then
    PUBLIC_HOST="[${PUBLIC_HOST}]"
  fi
  PUBLIC_URL="https://${PUBLIC_HOST}:${LISTEN_PORT}"
fi

if [[ "${INITIALIZED}" == true && "${PUBLIC_URL_EXPLICIT}" != true ]]; then
  # Preserve the established advertised endpoint during upgrades. Changing it
  # requires an explicit WIREMESH_PUBLIC_URL so auto-detection cannot strand agents.
  PUBLIC_URL=""
fi
if [[ "${INITIALIZED}" != true && -z "${ADMIN_PASS}" ]]; then
  if [[ ! -r /dev/tty ]]; then
    echo "Set WIREMESH_ADMIN_PASSWORD or run from an interactive terminal." >&2
    exit 1
  fi
  printf 'WireMesh admin password: ' >/dev/tty
  read -r -s ADMIN_PASS </dev/tty
  printf '\nConfirm admin password: ' >/dev/tty
  read -r -s confirm_pass </dev/tty
  printf '\n' >/dev/tty
  if [[ -z "${ADMIN_PASS}" || "${ADMIN_PASS}" != "${confirm_pass}" ]]; then
    echo "Passwords are empty or do not match." >&2
    exit 1
  fi
fi

if [[ "${VERSION}" == "latest" ]]; then
  RELEASE_BASE="https://github.com/${REPO}/releases/latest/download"
else
  RELEASE_BASE="https://github.com/${REPO}/releases/download/${VERSION}"
fi

required_assets=(
  wiremesh-bootstrap-linux-amd64 wiremesh-bootstrap-linux-arm64
  wiremesh-agent-linux-amd64 wiremesh-agent-linux-arm64
)

if [[ -z "${ASSET_DIR}" ]]; then
  ASSET_DIR="${TMP}/assets"
  install -d -m 700 "${ASSET_DIR}"
  for asset in "${required_assets[@]}"; do
    download "${RELEASE_BASE}/${asset}" "${ASSET_DIR}/${asset}"
  done
else
  ASSET_DIR="$(readlink -m -- "${ASSET_DIR}")"
fi

if [[ -z "${CONTROL_BIN}" ]]; then
  CONTROL_BIN="${TMP}/wiremesh-control-linux-${GOARCH}"
  download "${RELEASE_BASE}/wiremesh-control-linux-${GOARCH}" "${CONTROL_BIN}"
else
  CONTROL_BIN="$(readlink -m -- "${CONTROL_BIN}")"
fi

for asset in "${required_assets[@]}"; do
  if [[ ! -s "${ASSET_DIR}/${asset}" ]]; then
    echo "Missing release asset: ${ASSET_DIR}/${asset}" >&2
    exit 1
  fi
done
if [[ ! -s "${CONTROL_BIN}" ]]; then
  echo "Missing controller binary: ${CONTROL_BIN}" >&2
  exit 1
fi

# Remote releases must publish checksums. Local/offline paths are explicitly
# supplied by the administrator and are therefore not compared to GitHub.
if [[ -z "${WIREMESH_ASSET_DIR:-}" || -z "${WIREMESH_CONTROL_BIN:-}" ]]; then
  CHECKSUMS="${TMP}/SHA256SUMS"
  if download "${RELEASE_BASE}/SHA256SUMS" "${CHECKSUMS}"; then
    command -v sha256sum >/dev/null 2>&1 || { echo "sha256sum is required." >&2; exit 1; }
    files_to_check=("${required_assets[@]}" "wiremesh-control-linux-${GOARCH}")
    if [[ "$(readlink -m -- "${CONTROL_BIN}")" != "${TMP}/wiremesh-control-linux-${GOARCH}" ]]; then
      cp "${CONTROL_BIN}" "${TMP}/wiremesh-control-linux-${GOARCH}"
    fi
    for asset in "${required_assets[@]}"; do cp "${ASSET_DIR}/${asset}" "${TMP}/${asset}"; done
    for asset in "${files_to_check[@]}"; do
      line="$(awk -v name="${asset}" '$2 == name || $2 == "*" name {print; exit}' "${CHECKSUMS}")"
      if [[ -z "${line}" ]]; then
        echo "SHA256SUMS does not contain ${asset}." >&2
        exit 1
      fi
      (cd "${TMP}" && printf '%s\n' "${line}" | sha256sum -c -)
    done
  elif [[ "${ALLOW_UNVERIFIED}" != "true" ]]; then
    echo "Release checksums are unavailable; refusing an unverified install." >&2
    echo "Set WIREMESH_ALLOW_UNVERIFIED=true only for recovery from an older release." >&2
    exit 1
  else
    echo "WARNING: installing without release checksum verification." >&2
  fi
fi

chmod 755 "${CONTROL_BIN}"
if [[ -e /usr/local/bin/wiremesh-control ]]; then
  cp -p /usr/local/bin/wiremesh-control "${OLD_BIN}"
  HAD_OLD=true
fi
if [[ -f /etc/systemd/system/wiremesh-control.service ]]; then
  cp -p /etc/systemd/system/wiremesh-control.service "${OLD_UNIT}"
  HAD_UNIT=true
fi
if [[ -f "${DATA_DIR}/systemd/wiremesh-control.service" ]]; then
  cp -p "${DATA_DIR}/systemd/wiremesh-control.service" "${OLD_DATA_UNIT}"
  HAD_DATA_UNIT=true
fi
MUTATED=true
systemctl stop wiremesh-control.service >/dev/null 2>&1 || true
install -d -m 755 /usr/local/bin
install -m 755 "${CONTROL_BIN}" /usr/local/bin/wiremesh-control

if ! getent group "${SERVICE_USER}" >/dev/null 2>&1; then
  groupadd --system "${SERVICE_USER}"
  CREATED_SERVICE_GROUP=true
fi
if ! id "${SERVICE_USER}" >/dev/null 2>&1; then
  NOLOGIN_SHELL="$(command -v nologin || true)"
  if [[ -z "${NOLOGIN_SHELL}" ]]; then NOLOGIN_SHELL=/usr/sbin/nologin; fi
  useradd --system --gid "${SERVICE_USER}" --home-dir "${DATA_DIR}" --shell "${NOLOGIN_SHELL}" "${SERVICE_USER}"
  CREATED_SERVICE_USER=true
fi
install -d -m 700 "${DATA_DIR}"

install_args=(
  install --data-dir "${DATA_DIR}" --listen-port "${LISTEN_PORT}"
  --listen "${LISTEN_ADDR}"
  --asset-dir "${ASSET_DIR}" --service-binary /usr/local/bin/wiremesh-control
  --service-user "${SERVICE_USER}"
)
if [[ -n "${PUBLIC_URL}" ]]; then
  install_args+=(--public-url "${PUBLIC_URL}")
fi
if [[ -n "${PROXY_LISTEN}" ]]; then
  install_args+=(--proxy-listen "${PROXY_LISTEN}")
fi
WIREMESH_ADMIN_PASSWORD="${ADMIN_PASS}" /usr/local/bin/wiremesh-control "${install_args[@]}"

if [[ "${CREATED_SERVICE_USER}" == true ]]; then
  printf '%s\n' "${SERVICE_USER}" >"${DATA_DIR}/identity/service-user-created"
  chmod 600 "${DATA_DIR}/identity/service-user-created"
fi
if [[ "${CREATED_SERVICE_GROUP}" == true ]]; then
  printf '%s\n' "${SERVICE_USER}" >"${DATA_DIR}/identity/service-group-created"
  chmod 600 "${DATA_DIR}/identity/service-group-created"
fi

chown -R "${SERVICE_USER}:${SERVICE_USER}" "${DATA_DIR}"
install -m 644 "${DATA_DIR}/systemd/wiremesh-control.service" /etc/systemd/system/wiremesh-control.service
systemctl daemon-reload
systemctl enable --now wiremesh-control.service

health_ok=false
health_check() {
  if command -v curl >/dev/null 2>&1; then
    curl --silent --show-error --fail --insecure "${HEALTH_URL}" >/dev/null 2>&1
  else
    wget --quiet --no-check-certificate -O /dev/null "${HEALTH_URL}" >/dev/null 2>&1
  fi
}
for _ in {1..30}; do
  if health_check; then
    health_ok=true
    break
  fi
  sleep 1
done
if [[ "${health_ok}" != true ]]; then
  echo "Controller failed its HTTPS health check." >&2
  journalctl -u wiremesh-control.service -n 50 --no-pager >&2 || true
  exit 1
fi

SUCCESS=true
echo "WireMesh controller is running."
if [[ -n "${PUBLIC_URL}" ]]; then
  echo "Native HTTPS / Agent endpoint: ${PUBLIC_URL}"
else
  echo "Native HTTPS / Agent endpoint: retained from the existing controller identity"
fi
if [[ -n "${PROXY_LISTEN}" ]]; then
  echo "Local HTTP reverse-proxy upstream (UI/admin only): http://${PROXY_LISTEN}"
fi
echo "Data directory: ${DATA_DIR}"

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
PUBLIC_HOST_EXPLICIT=false
if [[ -n "${PUBLIC_HOST}" ]]; then PUBLIC_HOST_EXPLICIT=true; fi
PROXY_LISTEN="${WIREMESH_PROXY_LISTEN:-}"
PROXY_LISTEN_EXPLICIT=false
if [[ -n "${WIREMESH_PROXY_LISTEN:-}" ]]; then PROXY_LISTEN_EXPLICIT=true; fi
ADMIN_PASS="${WIREMESH_ADMIN_PASSWORD:-}"
ADMIN_PASS_EXPLICIT=false
if [[ -n "${WIREMESH_ADMIN_PASSWORD:-}" ]]; then ADMIN_PASS_EXPLICIT=true; fi
REPO="${WIREMESH_GITHUB_REPO:-FengYuchen1314/anylink}"
VERSION="${WIREMESH_VERSION:-latest}"
SERVICE_USER="${WIREMESH_SERVICE_USER:-wiremesh-control}"
SERVICE_USER_EXPLICIT=false
if [[ -n "${WIREMESH_SERVICE_USER:-}" ]]; then SERVICE_USER_EXPLICIT=true; fi
ALLOW_UNVERIFIED="${WIREMESH_ALLOW_UNVERIFIED:-false}"
ASSET_DIR="${WIREMESH_ASSET_DIR:-}"
CONTROL_BIN="${WIREMESH_CONTROL_BIN:-}"
HAS_TTY=false
if [[ -r /dev/tty && -w /dev/tty ]]; then HAS_TTY=true; fi
WIZARD_ACTIVE=false
VALIDATION_ERROR=""
NORMALIZED_PUBLIC_URL=""
NORMALIZED_PROXY_LISTEN=""
PROMPT_REPLY=""

validate_public_url() {
  local raw="$1" url host port="" lower
  VALIDATION_ERROR=""
  NORMALIZED_PUBLIC_URL=""
  url="${raw%/}"
  if [[ "${url}" =~ ^https://\[([^]]+)\](:([0-9]+))?$ ]]; then
    host="${BASH_REMATCH[1]}"
    port="${BASH_REMATCH[3]}"
  elif [[ "${url}" =~ ^https://([^/:]+)(:([0-9]+))?$ ]]; then
    host="${BASH_REMATCH[1]}"
    port="${BASH_REMATCH[3]}"
  else
    VALIDATION_ERROR="use https://host:port with no path, query, credentials, or fragment"
    return 1
  fi
  if [[ -n "${port}" ]] && (( 10#${port} < 1 || 10#${port} > 65535 )); then
    VALIDATION_ERROR="port must be between 1 and 65535"
    return 1
  fi
  lower="${host,,}"
  case "${lower}" in
    localhost|*.localhost|0.0.0.0|::|*%*)
      VALIDATION_ERROR="host must be a stable address reachable by every Agent"
      return 1
      ;;
    example.com|*.example.com|example.net|*.example.net|example.org|*.example.org|*.example|*.invalid|*.test|192.0.2.*|198.51.100.*|203.0.113.*|2001:db8:*)
      VALIDATION_ERROR="documentation/example public addresses are not allowed; enter the server's real IP or DNS name"
      return 1
      ;;
  esac
  NORMALIZED_PUBLIC_URL="${url}"
}

validate_proxy_listen() {
  local value="$1" port=""
  VALIDATION_ERROR=""
  NORMALIZED_PROXY_LISTEN=""
  if [[ -z "${value}" ]]; then return 0; fi
  if [[ "${value}" =~ ^127\.0\.0\.1:([0-9]+)$ ]]; then
    port="${BASH_REMATCH[1]}"
  elif [[ "${value}" =~ ^localhost:([0-9]+)$ ]]; then
    port="${BASH_REMATCH[1]}"
  elif [[ "${value}" =~ ^\[::1\]:([0-9]+)$ ]]; then
    port="${BASH_REMATCH[1]}"
  else
    VALIDATION_ERROR="HTTP reverse-proxy upstream must use 127.0.0.1, localhost, or [::1]"
    return 1
  fi
  if (( 10#${port} < 1 || 10#${port} > 65535 )); then
    VALIDATION_ERROR="proxy port must be between 1 and 65535"
    return 1
  fi
  NORMALIZED_PROXY_LISTEN="${value}"
}

validate_admin_password() {
  local value="$1" lower
  VALIDATION_ERROR=""
  if (( ${#value} < 12 )); then
    VALIDATION_ERROR="administrator password must contain at least 12 characters"
    return 1
  fi
  if (( ${#value} > 1024 )) || [[ "${value}" == *$'\n'* || "${value}" == *$'\r'* ]]; then
    VALIDATION_ERROR="administrator password is too long or contains a line break"
    return 1
  fi
  lower="${value,,}"
  case "${lower}" in
    admin|password|wiremesh|change-me|changeme|replace-with-a-strong-password)
      VALIDATION_ERROR="placeholder administrator passwords are not allowed"
      return 1
      ;;
  esac
}

prompt_yes_no() {
  local prompt="$1" default="$2" answer
  while true; do
    if [[ "${default}" == "yes" ]]; then
      printf '%s [Y/n] ' "${prompt}" >/dev/tty
    else
      printf '%s [y/N] ' "${prompt}" >/dev/tty
    fi
    IFS= read -r answer </dev/tty || return 1
    answer="${answer,,}"
    case "${answer}" in
      y|yes) PROMPT_REPLY=yes; return 0 ;;
      n|no) PROMPT_REPLY=no; return 0 ;;
      "") PROMPT_REPLY="${default}"; return 0 ;;
      *) printf 'Please answer yes or no.\n' >/dev/tty ;;
    esac
  done
}

prompt_public_url() {
  local suggested="$1" answer
  while true; do
    printf '\nNative HTTPS/mTLS URL used by Agents' >/dev/tty
    if [[ -n "${suggested}" ]]; then
      printf ' [%s]' "${suggested}" >/dev/tty
    fi
    printf ': ' >/dev/tty
    IFS= read -r answer </dev/tty || return 1
    if [[ -z "${answer}" ]]; then answer="${suggested}"; fi
    if validate_public_url "${answer}"; then
      PUBLIC_URL="${NORMALIZED_PUBLIC_URL}"
      return 0
    fi
    printf 'Invalid public URL: %s.\n' "${VALIDATION_ERROR}" >/dev/tty
  done
}

prompt_proxy_listen() {
  prompt_yes_no "Enable a loopback HTTP upstream for nginx/Caddy UI proxying?" no
  if [[ "${PROMPT_REPLY}" != yes ]]; then
    PROXY_LISTEN=""
    return 0
  fi
  local answer
  while true; do
    printf 'Loopback HTTP listen address [127.0.0.1:8080]: ' >/dev/tty
    IFS= read -r answer </dev/tty || return 1
    answer="${answer:-127.0.0.1:8080}"
    if validate_proxy_listen "${answer}"; then
      PROXY_LISTEN="${NORMALIZED_PROXY_LISTEN}"
      return 0
    fi
    printf 'Invalid proxy address: %s.\n' "${VALIDATION_ERROR}" >/dev/tty
  done
}

prompt_admin_password() {
  local confirm_pass attempts=0
  while (( attempts < 3 )); do
    attempts=$((attempts + 1))
    printf '\nWireMesh administrator password: ' >/dev/tty
    IFS= read -r -s ADMIN_PASS </dev/tty || return 1
    printf '\nConfirm administrator password: ' >/dev/tty
    IFS= read -r -s confirm_pass </dev/tty || return 1
    printf '\n' >/dev/tty
    if [[ "${ADMIN_PASS}" != "${confirm_pass}" ]]; then
      printf 'Passwords do not match.\n' >/dev/tty
      continue
    fi
    if validate_admin_password "${ADMIN_PASS}"; then
      unset confirm_pass
      return 0
    fi
    printf 'Invalid password: %s.\n' "${VALIDATION_ERROR}" >/dev/tty
  done
  echo "Too many invalid administrator password attempts." >&2
  return 1
}

detect_public_host() {
  local candidate=""
  if [[ -n "${PUBLIC_HOST}" ]]; then return 0; fi
  if command -v ip >/dev/null 2>&1; then
    candidate="$(ip -o -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1; i<=NF; i++) if ($i == "src") {print $(i+1); exit}}')"
  fi
  if [[ -z "${candidate}" ]]; then
    for candidate in $(hostname -I 2>/dev/null || true); do
      case "${candidate}" in 127.*|::1) continue ;; esac
      break
    done
  fi
  if [[ -z "${candidate}" ]]; then
    candidate="$(hostname -f 2>/dev/null || true)"
  fi
  if [[ "${candidate}" != "localhost" ]]; then PUBLIC_HOST="${candidate}"; fi
}

confirm_interactive_install() {
  local effective_public_url="${PUBLIC_URL:-${SAVED_PUBLIC_URL:-retained from existing identity}}"
  printf '\nInstallation summary\n' >/dev/tty
  printf '  Native mTLS / Agent endpoint:  %s\n' "${effective_public_url}" >/dev/tty
  printf '  Local HTTPS listen address:     %s\n' "${LISTEN_ADDR}" >/dev/tty
  if [[ -n "${PROXY_LISTEN}" ]]; then
    printf '  Local HTTP UI upstream:         http://%s\n' "${PROXY_LISTEN}" >/dev/tty
  else
    printf '  Local HTTP UI upstream:         disabled\n' >/dev/tty
  fi
  printf '  Data directory:                 %s\n\n' "${DATA_DIR}" >/dev/tty
  prompt_yes_no "Continue with installation?" yes
  if [[ "${PROMPT_REPLY}" != yes ]]; then
    echo "Installation cancelled."
    exit 0
  fi
}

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
HAD_EXISTING_STATE=false
CREATED_SERVICE_GROUP=false
CREATED_SERVICE_USER=false
OLD_BIN="${TMP}/wiremesh-control.old"
OLD_UNIT="${TMP}/wiremesh-control.service.old"
OLD_DATA_UNIT="${TMP}/wiremesh-control.data-unit.old"
STATE_BACKUP_DIR="${TMP}/controller-state"
STATE_FILES=(
  identity/identity.json identity/control.crt.pem identity/control.key.pem identity/admin.json
  control.db
  assets/wiremesh-bootstrap-linux-amd64 assets/wiremesh-bootstrap-linux-arm64
  assets/wiremesh-agent-linux-amd64 assets/wiremesh-agent-linux-arm64
  assets/releases/stable.json
)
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
    if [[ "${HAD_EXISTING_STATE}" == true ]]; then
      local relative backup target
      for relative in "${STATE_FILES[@]}"; do
        backup="${STATE_BACKUP_DIR}/${relative}"
        target="${DATA_DIR}/${relative}"
        if [[ -f "${backup}" ]]; then
          install -d -m 700 "$(dirname "${target}")" || true
          cp -p -- "${backup}" "${target}" || true
        else
          rm -f -- "${target}"
        fi
      done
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
SAVED_PUBLIC_URL=""
IDENTITY_FILE="${DATA_DIR}/identity/identity.json"
if [[ -f "${IDENTITY_FILE}" ]]; then
  INITIALIZED=true
  identity_port="$(sed -nE 's/^[[:space:]]*"listen_port"[[:space:]]*:[[:space:]]*([0-9]+).*/\1/p' "${IDENTITY_FILE}" | head -n1)"
  identity_host="$(sed -nE 's/^[[:space:]]*"listen_host"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "${IDENTITY_FILE}" | head -n1)"
  SAVED_PUBLIC_URL="$(sed -nE 's/^[[:space:]]*"public_url"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "${IDENTITY_FILE}" | head -n1)"
  if [[ -z "${SAVED_PUBLIC_URL}" && -n "${identity_host}" && -n "${identity_port}" ]]; then
    if [[ "${identity_host}" == *:* && "${identity_host}" != \[*\] ]]; then identity_host="[${identity_host}]"; fi
    SAVED_PUBLIC_URL="https://${identity_host}:${identity_port}"
  fi
  if [[ "${LISTEN_PORT_EXPLICIT}" != true ]]; then
    if [[ -n "${identity_port}" ]]; then LISTEN_PORT="${identity_port}"; fi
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

if [[ "${INITIALIZED}" != true ]]; then
  if [[ -z "${PUBLIC_URL}" ]]; then
    legacy_host="${WIREMESH_LISTEN_HOST:-}"
    if [[ -n "${legacy_host}" && "${legacy_host}" != "0.0.0.0" && "${legacy_host}" != "::" ]]; then
      PUBLIC_HOST="${legacy_host}"
      PUBLIC_HOST_EXPLICIT=true
    fi
    detect_public_host
    suggested_url=""
    if [[ -n "${PUBLIC_HOST}" ]]; then
      suggested_host="${PUBLIC_HOST}"
      if [[ "${suggested_host}" == *:* && "${suggested_host}" != \[*\] ]]; then
        suggested_host="[${suggested_host}]"
      fi
      suggested_url="https://${suggested_host}:${LISTEN_PORT}"
      if ! validate_public_url "${suggested_url}"; then suggested_url=""; fi
    fi
    if [[ "${HAS_TTY}" == true ]]; then
      WIZARD_ACTIVE=true
      printf '\nWireMesh interactive controller setup\n' >/dev/tty
      printf 'The public URL must be the real DNS name or IP reachable by every Agent.\n' >/dev/tty
      printf 'It must route directly to WireMesh native HTTPS/mTLS; do not use a UI reverse proxy, CDN, or TLS-terminating port.\n' >/dev/tty
      prompt_public_url "${suggested_url}"
    elif [[ "${PUBLIC_HOST_EXPLICIT}" == true && -n "${suggested_url}" ]]; then
      PUBLIC_URL="${suggested_url}"
      PUBLIC_URL_EXPLICIT=true
    else
      echo "Non-interactive installation requires WIREMESH_PUBLIC_URL=https://real-host:${LISTEN_PORT}." >&2
      exit 1
    fi
  elif ! validate_public_url "${PUBLIC_URL}"; then
    echo "Invalid WIREMESH_PUBLIC_URL: ${VALIDATION_ERROR}." >&2
    exit 1
  else
    PUBLIC_URL="${NORMALIZED_PUBLIC_URL}"
  fi

  if [[ -z "${ADMIN_PASS}" ]]; then
    if [[ "${HAS_TTY}" != true ]]; then
      echo "Non-interactive installation requires WIREMESH_ADMIN_PASSWORD." >&2
      exit 1
    fi
    WIZARD_ACTIVE=true
    prompt_admin_password
  elif ! validate_admin_password "${ADMIN_PASS}"; then
    echo "Invalid WIREMESH_ADMIN_PASSWORD: ${VALIDATION_ERROR}." >&2
    exit 1
  fi

  if [[ "${WIZARD_ACTIVE}" == true && "${PROXY_LISTEN_EXPLICIT}" != true ]]; then
    prompt_proxy_listen
  elif ! validate_proxy_listen "${PROXY_LISTEN}"; then
    echo "Invalid WIREMESH_PROXY_LISTEN: ${VALIDATION_ERROR}." >&2
    exit 1
  else
    PROXY_LISTEN="${NORMALIZED_PROXY_LISTEN}"
  fi
  if [[ "${WIZARD_ACTIVE}" == true ]]; then confirm_interactive_install; fi
else
  if [[ "${PUBLIC_URL_EXPLICIT}" == true ]]; then
    if ! validate_public_url "${PUBLIC_URL}"; then
      echo "Invalid WIREMESH_PUBLIC_URL: ${VALIDATION_ERROR}." >&2
      exit 1
    fi
    PUBLIC_URL="${NORMALIZED_PUBLIC_URL}"
    if [[ -n "${SAVED_PUBLIC_URL}" && "${PUBLIC_URL}" != "${SAVED_PUBLIC_URL}" ]]; then
      echo "Repairing native Agent endpoint: ${SAVED_PUBLIC_URL} -> ${PUBLIC_URL}"
      echo "The new endpoint must route TCP directly to WireMesh native HTTPS/mTLS, without TLS termination."
    fi
  elif [[ -n "${SAVED_PUBLIC_URL}" ]] && ! validate_public_url "${SAVED_PUBLIC_URL}"; then
    if [[ "${HAS_TTY}" != true ]]; then
      echo "Existing controller has an unsafe public URL (${SAVED_PUBLIC_URL}); rerun interactively or set WIREMESH_PUBLIC_URL to the real endpoint." >&2
      exit 1
    fi
    WIZARD_ACTIVE=true
    printf '\nWireMesh controller upgrade and repair\n' >/dev/tty
    printf 'Existing public URL %s is not a usable real Agent endpoint.\n' "${SAVED_PUBLIC_URL}" >/dev/tty
    PUBLIC_HOST=""
    detect_public_host
    suggested_url=""
    if [[ -n "${PUBLIC_HOST}" ]]; then
      suggested_host="${PUBLIC_HOST}"
      if [[ "${suggested_host}" == *:* && "${suggested_host}" != \[*\] ]]; then suggested_host="[${suggested_host}]"; fi
      suggested_url="https://${suggested_host}:${LISTEN_PORT}"
      if ! validate_public_url "${suggested_url}"; then suggested_url=""; fi
    fi
    prompt_public_url "${suggested_url}"
  else
    # Preserve the established advertised endpoint during upgrades. Changing it
    # requires an explicit WIREMESH_PUBLIC_URL so auto-detection cannot strand agents.
    PUBLIC_URL=""
  fi
  if ! validate_proxy_listen "${PROXY_LISTEN}"; then
    echo "Invalid WIREMESH_PROXY_LISTEN: ${VALIDATION_ERROR}." >&2
    exit 1
  fi
  PROXY_LISTEN="${NORMALIZED_PROXY_LISTEN}"
  if [[ "${ADMIN_PASS_EXPLICIT}" == true ]]; then
    if ! validate_admin_password "${ADMIN_PASS}"; then
      echo "Invalid WIREMESH_ADMIN_PASSWORD: ${VALIDATION_ERROR}." >&2
      exit 1
    fi
    echo "Existing controller detected; the administrator password will be rotated after a successful upgrade."
  elif [[ "${HAS_TTY}" == true ]]; then
    prompt_yes_no "Reset the WireMesh administrator password during this upgrade?" no
    if [[ "${PROMPT_REPLY}" == yes ]]; then
      WIZARD_ACTIVE=true
      prompt_admin_password
    else
      ADMIN_PASS=""
    fi
  else
    ADMIN_PASS=""
  fi
  if [[ "${WIZARD_ACTIVE}" == true ]]; then confirm_interactive_install; fi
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
if [[ "${INITIALIZED}" == true ]]; then
  install -d -m 700 "${STATE_BACKUP_DIR}"
  for relative in "${STATE_FILES[@]}"; do
    source_path="${DATA_DIR}/${relative}"
    if [[ -f "${source_path}" ]]; then
      install -d -m 700 "$(dirname "${STATE_BACKUP_DIR}/${relative}")"
      cp -p -- "${source_path}" "${STATE_BACKUP_DIR}/${relative}"
    fi
  done
  HAD_EXISTING_STATE=true
fi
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

#!/usr/bin/env bash
# WireMesh uninstall script. Runtime state is removed; persistent data is kept
# unless --purge is explicitly requested.
set -euo pipefail

MODE="controller"
PURGE=false
ASSUME_YES=false
CONTROL_DATA_DIR="${WIREMESH_CONTROL_DATA_DIR:-${WIREMESH_DATA_DIR:-/var/lib/wiremesh-control}}"
AGENT_DATA_DIR="${WIREMESH_AGENT_DATA_DIR:-${WIREMESH_DATA_DIR:-/var/lib/wiremesh}}"
CONTROL_SERVICE_USER="${WIREMESH_SERVICE_USER:-}"

if [[ -f /etc/systemd/system/wiremesh-control.service ]]; then
  if [[ -z "${WIREMESH_CONTROL_DATA_DIR:-}" && -z "${WIREMESH_DATA_DIR:-}" ]]; then
    saved="$(sed -nE 's/.*"--data-dir"[[:space:]]+"([^"]+)".*/\1/p' /etc/systemd/system/wiremesh-control.service | head -n1)"
    if [[ -n "${saved}" ]]; then CONTROL_DATA_DIR="${saved}"; fi
  fi
  if [[ -z "${CONTROL_SERVICE_USER}" ]]; then
    CONTROL_SERVICE_USER="$(sed -nE 's/^User=([^[:space:]]+).*/\1/p' /etc/systemd/system/wiremesh-control.service | head -n1)"
  fi
fi
if [[ -f /etc/systemd/system/wiremesh-agent.service && -z "${WIREMESH_AGENT_DATA_DIR:-}" && -z "${WIREMESH_DATA_DIR:-}" ]]; then
  saved="$(sed -nE 's/.*"--data-dir"[[:space:]]+"([^"]+)".*/\1/p' /etc/systemd/system/wiremesh-agent.service | head -n1)"
  if [[ -n "${saved}" ]]; then AGENT_DATA_DIR="${saved}"; fi
fi
CONTROL_SERVICE_USER="${CONTROL_SERVICE_USER:-wiremesh-control}"
if [[ ! "${CONTROL_SERVICE_USER}" =~ ^[a-z_][a-z0-9_-]{0,30}$ ]]; then
  echo "Refusing invalid controller service user: ${CONTROL_SERVICE_USER}" >&2
  exit 1
fi
DELETE_CONTROL_USER=false
DELETE_CONTROL_GROUP=false
if [[ -f "${CONTROL_DATA_DIR}/identity/service-user-created" ]] && [[ "$(<"${CONTROL_DATA_DIR}/identity/service-user-created")" == "${CONTROL_SERVICE_USER}" ]]; then
  DELETE_CONTROL_USER=true
fi
if [[ -f "${CONTROL_DATA_DIR}/identity/service-group-created" ]] && [[ "$(<"${CONTROL_DATA_DIR}/identity/service-group-created")" == "${CONTROL_SERVICE_USER}" ]]; then
  DELETE_CONTROL_GROUP=true
fi

usage() {
  echo "Usage: uninstall.sh {controller|agent|all} [--purge] [--yes]" >&2
}

for arg in "$@"; do
  case "${arg}" in
    controller|agent|all) MODE="${arg}" ;;
    --purge) PURGE=true ;;
    --yes|-y) ASSUME_YES=true ;;
    --help|-h) usage; exit 0 ;;
    *) usage; exit 2 ;;
  esac
done

if [[ "$(id -u)" -ne 0 ]]; then
  echo "WireMesh uninstall must run as root (use sudo)." >&2
  exit 1
fi

stop_unit() {
  local unit="$1"
  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now "${unit}" >/dev/null 2>&1 || true
  fi
  rm -f -- "/etc/systemd/system/${unit}"
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload >/dev/null 2>&1 || true
    systemctl reset-failed "${unit}" >/dev/null 2>&1 || true
  fi
}

safe_purge_dir() {
  local requested="$1" kind="$2" resolved owned=false
  if [[ -L "${requested}" ]]; then
    echo "Refusing to purge symbolic-link data path: ${requested}" >&2
    return 1
  fi
  resolved="$(readlink -m -- "${requested}")"
  case "${resolved}" in
    /|/bin|/boot|/dev|/etc|/home|/lib|/lib64|/opt|/proc|/root|/run|/sbin|/srv|/sys|/tmp|/usr|/var|/var/lib)
      echo "Refusing to purge unsafe path: ${resolved}" >&2
      return 1
      ;;
  esac
  if [[ "${resolved}" != /* || "${resolved}" == "" ]]; then
    echo "Refusing to purge non-absolute path: ${requested}" >&2
    return 1
  fi
  if [[ ! -e "${resolved}" ]]; then
    echo "Data directory already absent: ${resolved}"
    return 0
  fi
  case "${kind}" in
    controller)
      [[ -f "${resolved}/identity/identity.json" || -f "${resolved}/.wiremesh-control-partial-init" || -f "${resolved}/systemd/wiremesh-control.service" ]] && owned=true
      ;;
    agent)
      [[ -f "${resolved}/identity.json" || -f "${resolved}/systemd/wiremesh-agent.service" ]] && owned=true
      ;;
    *) echo "Refusing unknown purge kind: ${kind}" >&2; return 1 ;;
  esac
  if [[ "${owned}" != true ]]; then
    echo "Refusing to purge directory without WireMesh ${kind} state: ${resolved}" >&2
    return 1
  fi
  rm -rf -- "${resolved}"
  echo "Purged ${resolved}"
}

uninstall_controller() {
  echo "=== Uninstalling WireMesh controller ==="
  stop_unit wiremesh-control.service
  rm -f -- /usr/local/bin/wiremesh-control
  if [[ "${PURGE}" == true ]]; then
    safe_purge_dir "${CONTROL_DATA_DIR}" controller
    if [[ "${DELETE_CONTROL_USER}" == true ]] && command -v userdel >/dev/null 2>&1 && id "${CONTROL_SERVICE_USER}" >/dev/null 2>&1; then
      userdel "${CONTROL_SERVICE_USER}" >/dev/null 2>&1 || true
    fi
    if [[ "${DELETE_CONTROL_GROUP}" == true ]] && command -v groupdel >/dev/null 2>&1 && getent group "${CONTROL_SERVICE_USER}" >/dev/null 2>&1; then
      groupdel "${CONTROL_SERVICE_USER}" >/dev/null 2>&1 || true
    fi
  elif [[ -d "${CONTROL_DATA_DIR}" ]]; then
    echo "Preserved controller data: ${CONTROL_DATA_DIR}"
  fi
  echo "Controller uninstalled."
}

uninstall_agent() {
  echo "=== Uninstalling WireMesh agent ==="
  stop_unit wiremesh-agent.service
  # Remove live network state even when persistent identity/config is retained.
  if command -v nft >/dev/null 2>&1 && nft list table inet wiremesh >/dev/null 2>&1; then
    nft delete table inet wiremesh >/dev/null 2>&1 || true
  fi
  if command -v ip >/dev/null 2>&1 && ip link show wgmesh0 >/dev/null 2>&1; then
    ip link delete dev wgmesh0 >/dev/null 2>&1 || true
  fi
  restore_sysctl_value "${AGENT_DATA_DIR}/state/original-ip-forward" /proc/sys/net/ipv4/ip_forward
  rm -f -- /usr/local/bin/wiremesh-agent /usr/local/bin/wiremesh-bootstrap
  if [[ "${PURGE}" == true ]]; then
    safe_purge_dir "${AGENT_DATA_DIR}" agent
  elif [[ -d "${AGENT_DATA_DIR}" ]]; then
    echo "Preserved agent data: ${AGENT_DATA_DIR}"
  fi
  echo "Agent uninstalled."
}

restore_sysctl_value() {
  local source="$1" target="$2" value
  if [[ ! -f "${source}" || ! -w "${target}" ]]; then return 0; fi
  value="$(tr -d '[:space:]' <"${source}")"
  if [[ "${value}" =~ ^[0-9]+$ ]]; then
    printf '%s\n' "${value}" >"${target}" || true
  fi
}

if [[ "${PURGE}" == true && "${ASSUME_YES}" != true ]]; then
  if [[ ! -r /dev/tty ]]; then
    echo "--purge requires an interactive terminal or --yes." >&2
    exit 1
  fi
  printf 'Permanently delete WireMesh data for mode %s? [y/N] ' "${MODE}" >/dev/tty
  read -r answer </dev/tty
  [[ "${answer}" == "y" || "${answer}" == "Y" ]] || { echo "Cancelled."; exit 1; }
fi

case "${MODE}" in
  controller) uninstall_controller ;;
  agent) uninstall_agent ;;
  all)
    uninstall_agent
    uninstall_controller
    ;;
esac

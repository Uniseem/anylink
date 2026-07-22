#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
INSTALLER="${ROOT}/release/install-control.sh"

# Load only the pure configuration and prompt helpers. The installer begins
# platform and root checks at the uname guard below this prelude.
eval "$(sed '/^if \[\[ "$(uname -s)" != "Linux" \]\]; then$/,$d' "${INSTALLER}")"

fail() {
  echo "install-control_test: $*" >&2
  exit 1
}

assert_public_url_valid() {
  validate_public_url "$1" || fail "expected valid public URL $1: ${VALIDATION_ERROR}"
}

assert_public_url_invalid() {
  if validate_public_url "$1"; then
    fail "expected invalid public URL $1"
  fi
}

assert_proxy_valid() {
  validate_proxy_listen "$1" || fail "expected valid proxy $1: ${VALIDATION_ERROR}"
}

assert_proxy_invalid() {
  if validate_proxy_listen "$1"; then
    fail "expected invalid proxy $1"
  fi
}

assert_password_valid() {
  validate_admin_password "$1" || fail "expected valid password: ${VALIDATION_ERROR}"
}

assert_password_invalid() {
  if validate_admin_password "$1"; then
    fail "expected invalid password"
  fi
}

assert_public_url_valid "https://10.20.30.40:8443"
assert_public_url_valid "https://mesh.company.internal:443"
assert_public_url_valid "https://[2001:4860:4860::8888]:8443"
[[ "${NORMALIZED_PUBLIC_URL}" == "https://[2001:4860:4860::8888]:8443" ]] || fail "IPv6 URL was not normalized"

assert_public_url_invalid "http://10.20.30.40:8443"
assert_public_url_invalid "https://control.example.com:8443"
assert_public_url_invalid "https://203.0.113.10:8443"
assert_public_url_invalid "https://0.0.0.0:8443"
assert_public_url_invalid "https://localhost:8443"
assert_public_url_invalid "https://10.20.30.40:70000"
assert_public_url_invalid "https://10.20.30.40:8443/api"

assert_proxy_valid ""
assert_proxy_valid "127.0.0.1:8080"
assert_proxy_valid "localhost:8080"
assert_proxy_valid "[::1]:8080"
assert_proxy_invalid "0.0.0.0:8080"
assert_proxy_invalid "10.20.30.40:8080"
assert_proxy_invalid "127.0.0.1:70000"

assert_password_valid "correct-horse-battery-staple"
assert_password_invalid "short"
assert_password_invalid "change-me"
assert_password_invalid "replace-with-a-strong-password"

echo "install-control validation tests passed"

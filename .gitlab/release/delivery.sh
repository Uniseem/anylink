#!/bin/sh
# Keep the normal job artifact small enough for the GitLab HTTP ingress.
set -eu
operation=$1
shift
registry="$CI_API_V4_URL/projects/$CI_PROJECT_ID/packages/generic/ci-delivery"
ensure_curl() {
  if command -v curl >/dev/null 2>&1; then return; fi
  if command -v apk >/dev/null 2>&1; then apk add --no-cache curl
  else apt-get update -qq && apt-get install -y curl; fi
}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [ "$operation" = receive ]; then
  for manifest in .delivery/*/parts.sha256; do
    test -f "$manifest" || continue
    ensure_curl
    parent=$(dirname "$manifest")
    id=$(cat "$parent/job")
    case "$id" in ''|*[!0-9]*) exit 1;; esac
    test "$(cat "$parent/commit")" = "$CI_COMMIT_SHA"
    test "$(cat "$parent/tag")" = "${CI_COMMIT_TAG:-$RELEASE_TAG}"
    dest="$work/$id"
    mkdir "$dest"
    while read -r hash file; do
      printf '%s\n' "$file" | grep -Eq '^part[0-9]{5}$'
      curl --fail --silent --show-error --retry 2 --header "JOB-TOKEN: $CI_JOB_TOKEN" \
        "$registry/$id/$file" -o "$dest/$file"
      echo "$hash  $dest/$file" | sha256sum -c -
    done < "$manifest"
    cat "$dest"/part* | tar -xzf -
  done
  exit
fi
test "$operation" = send
out=".delivery/$CI_JOB_ID"
mkdir -p "$out"
printf '%s' "$CI_JOB_ID" > "$out/job"
printf '%s' "$CI_COMMIT_SHA" > "$out/commit"
printf '%s' "${CI_COMMIT_TAG:-$RELEASE_TAG}" > "$out/tag"
size=$(du -sk "$@" | awk '{s+=$1} END{print s+0}')
if [ "$size" -lt 73728 ]; then exit; fi
ensure_curl
tar -czf "$work/delivery.tgz" "$@"
# Use fixed names for reproducible reassembly; these are job-local outputs.
if command -v apk >/dev/null 2>&1; then apk add --no-cache coreutils; fi
split -b 50331648 -d -a 5 "$work/delivery.tgz" "$work/part"
for part in "$work"/part*; do
  file=$(basename "$part")
  curl --fail --silent --show-error --retry 2 --header "JOB-TOKEN: $CI_JOB_TOKEN" \
    --upload-file "$part" "$registry/$CI_JOB_ID/$file" -o /dev/null
  printf '%s  %s\n' "$(sha256sum "$part" | cut -d' ' -f1)" "$file" >> "$out/parts.sha256"
done
# Exclude the large paths from the job ZIP only after all parts were accepted.
for item in "$@"; do mv "$item" "$work/"; done

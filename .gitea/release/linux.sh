set -eu
export RELEASE_TAG="${CI_COMMIT_TAG:-${RELEASE_TAG:-}}"
printf '%s\n' "$RELEASE_TAG" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9_.-]{0,110}$' || exit 2
set -eo pipefail
export VERSION="$RELEASE_TAG"
mkdir -p dist
COMMIT="$(git rev-parse --short HEAD)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X github.com/FengYuchen1314/anylink/internal/buildinfo.Version=${VERSION} -X github.com/FengYuchen1314/anylink/internal/buildinfo.Commit=${COMMIT} -X github.com/FengYuchen1314/anylink/internal/buildinfo.BuildTime=${BUILD_TIME}"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-control-linux-amd64 ./cmd/wiremesh-control
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-agent-linux-amd64 ./cmd/wiremesh-agent
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-bootstrap-linux-amd64 ./cmd/wiremesh-bootstrap
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-control-linux-arm64 ./cmd/wiremesh-control
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-agent-linux-arm64 ./cmd/wiremesh-agent
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="${LDFLAGS}" -o dist/wiremesh-bootstrap-linux-arm64 ./cmd/wiremesh-bootstrap
cp release/install-control.sh dist/install-control.sh
cp release/uninstall.sh dist/uninstall.sh
(cd dist && sha256sum wiremesh-* install-control.sh uninstall.sh > SHA256SUMS)
mv dist release-files
test -n "$(find release-files -type f -size +0c -print -quit)"

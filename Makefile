# WireMesh build (T00)

VERSION ?= 0.0.0-dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS = -s -w \
	-X github.com/FengYuchen1314/anylink/internal/buildinfo.Version=$(VERSION) \
	-X github.com/FengYuchen1314/anylink/internal/buildinfo.Commit=$(COMMIT) \
	-X github.com/FengYuchen1314/anylink/internal/buildinfo.BuildTime=$(BUILD_TIME)

BINS = wiremesh-control wiremesh-agent wiremesh-bootstrap
GOOS ?= linux
GOARCH ?= amd64

.PHONY: all build test lint migrate clean dist

all: test build

test:
	go test ./...

lint:
	golangci-lint run ./...

build: $(BINS)

$(BINS):
	GOOS=$(GOOS) GOARCH=$(GOARCH) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$@ ./cmd/$@

dist: build
	@mkdir -p dist
	@for b in $(BINS); do cp bin/$$b dist/$$b-$(GOOS)-$(GOARCH); done

migrate:
	@echo "T02: apply migrations from migrations/ (not implemented yet)"
	@test -f migrations/001_init.sql

clean:
	rm -rf bin dist

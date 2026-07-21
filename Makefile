# Anylink T00 build skeleton.
# Reproducible builds require fixed VERSION, COMMIT, BUILD_TIME via ldflags.

MODULE      := anylink
VERSION     ?= 0.0.0-dev
COMMIT      ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
BUILD_TIME  ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
DIST        ?= dist

LDFLAGS := -s -w \
	-X anylink/internal/buildinfo.Version=$(VERSION) \
	-X anylink/internal/buildinfo.Commit=$(COMMIT) \
	-X anylink/internal/buildinfo.BuildTime=$(BUILD_TIME)

CMDS := anylink anylink-launcher anylink-bootstrap anylink-sign
PLATFORMS := linux/amd64 linux/arm64

.PHONY: all test race lint build sbom repro-check pack clean

pack: sbom
	@mkdir -p $(DIST)/package
	@cp $(DIST)/anylink-linux-amd64 $(DIST)/anylink-linux-arm64 \
		$(DIST)/anylink-launcher-linux-amd64 $(DIST)/anylink-launcher-linux-arm64 \
		$(DIST)/anylink-bootstrap-linux-amd64 $(DIST)/anylink-bootstrap-linux-arm64 \
		$(DIST)/anylink-sign-linux-amd64 $(DIST)/anylink-sign-linux-arm64 \
		$(DIST)/sbom.spdx.json $(DIST)/package/ 2>/dev/null || true
	@printf '%s\n' \
		'Anylink v1 install package (T16)' \
		'Binaries: anylink, anylink-launcher, anylink-bootstrap, anylink-sign' \
		'Platforms: linux-amd64, linux-arm64' \
		'SBOM: sbom.spdx.json' \
		> $(DIST)/package/README.txt
	@echo "package staged at $(DIST)/package"

all: test build

test:
	go test ./...

race:
	go test -race ./...

lint:
	golangci-lint run ./...

build:
	@mkdir -p $(DIST)
	@for cmd in $(CMDS); do \
		for plat in $(PLATFORMS); do \
			os=$${plat%/*}; arch=$${plat#*/}; \
			out="$(DIST)/$${cmd}-$${os}-$${arch}"; \
			echo "GOOS=$$os GOARCH=$$arch -> $$out"; \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
				go build -trimpath -ldflags "$(LDFLAGS)" -o "$$out" ./cmd/$$cmd; \
		done; \
	done

# Prefer syft when available; otherwise emit go version -m for each binary.
sbom: build
	@if command -v syft >/dev/null 2>&1; then \
		syft dir:. -o spdx-json=$(DIST)/sbom.spdx.json; \
	else \
		echo "syft not installed; writing go version -m SBOM fallback"; \
		: > $(DIST)/sbom.go-version-m.txt; \
		for f in $(DIST)/anylink-linux-amd64 \
			$(DIST)/anylink-launcher-linux-amd64 \
			$(DIST)/anylink-bootstrap-linux-amd64 \
			$(DIST)/anylink-sign-linux-amd64; do \
			echo "===== $$f =====" >> $(DIST)/sbom.go-version-m.txt; \
			go version -m "$$f" >> $(DIST)/sbom.go-version-m.txt; \
		done; \
		printf '%s\n' \
			'{' \
			'  "spdxVersion": "SPDX-2.3",' \
			'  "dataLicense": "CC0-1.0",' \
			'  "SPDXID": "SPDXRef-DOCUMENT",' \
			'  "name": "anylink",' \
			'  "documentNamespace": "https://anylink.local/spdx/t00",' \
			'  "creationInfo": {"created": "$(BUILD_TIME)", "creators": ["Tool: anylink-makefile-fallback"]},' \
			'  "comment": "Fallback SBOM; see sbom.go-version-m.txt. Install syft for full SPDX.",' \
			'  "filesAnalyzed": false,' \
			'  "packages": [{"SPDXID":"SPDXRef-Package-anylink","name":"anylink","downloadLocation":"NOASSERTION","versionInfo":"$(VERSION)"}]' \
			'}' > $(DIST)/sbom.spdx.json; \
	fi

repro-check:
	@mkdir -p $(DIST)/repro-a $(DIST)/repro-b
	@$(MAKE) build DIST=$(DIST)/repro-a VERSION=$(VERSION) COMMIT=$(COMMIT) BUILD_TIME=$(BUILD_TIME)
	@$(MAKE) build DIST=$(DIST)/repro-b VERSION=$(VERSION) COMMIT=$(COMMIT) BUILD_TIME=$(BUILD_TIME)
	@fail=0; \
	for f in $(DIST)/repro-a/*; do \
		base=$$(basename "$$f"); \
		ha=$$(sha256sum "$$f" | awk '{print $$1}'); \
		hb=$$(sha256sum "$(DIST)/repro-b/$$base" | awk '{print $$1}'); \
		if [ "$$ha" != "$$hb" ]; then \
			echo "MISMATCH $$base: $$ha vs $$hb"; fail=1; \
		else \
			echo "OK $$base $$ha"; \
		fi; \
	done; \
	exit $$fail

clean:
	rm -rf $(DIST)

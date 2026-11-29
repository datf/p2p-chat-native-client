GO ?= go
VERSION ?= dev
TARGET_GOOS ?= $(shell $(GO) env GOOS)
TARGET_GOARCH ?= $(shell $(GO) env GOARCH)
RELEASE_DIST := dist/release

.PHONY: all build build-headless test test-short race vet fmt-check vendor-android release-bin clean

all: build build-headless test-short

build:
	CGO_ENABLED=1 $(GO) build -trimpath -o p2p-chat-native-client .

build-headless:
	CGO_ENABLED=0 $(GO) build -trimpath -o p2p-chat-native-client-headless ./cmd/headless

test:
	$(GO) test -count=1 ./...

test-short:
	$(GO) test -short -count=1 ./...

race:
	$(GO) test -race -short -count=1 ./internal/session ./internal/store ./internal/debuglog ./internal/media ./internal/control

vet:
	$(GO) vet ./...

fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "ERROR: unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

vendor-android:
	$(GO) mod vendor
	@sed -i '/\/\/go:linkname zoneCache/d' vendor/github.com/wlynxg/anet/interface_android.go 2>/dev/null || true

release-bin:
	@set -eu; \
	os="$(TARGET_GOOS)"; arch="$(TARGET_GOARCH)"; \
	ext=""; ldflags="-s -w"; \
	if [ "$$os" = "windows" ]; then ext=".exe"; ldflags="-s -w -H=windowsgui"; fi; \
	base="p2p-chat-native-client-$(VERSION)-$$os-$$arch"; \
	stage="$(RELEASE_DIST)/stage-$$os-$$arch/$$base"; \
	rm -rf "$(RELEASE_DIST)/stage-$$os-$$arch"; \
	mkdir -p "$$stage"; \
	CGO_ENABLED=1 GOOS="$$os" GOARCH="$$arch" $(GO) build -trimpath -ldflags="$$ldflags" -o "$$stage/p2p-chat-native-client$$ext" .; \
	cp README.md "$$stage/"; \
	if [ "$$os" = "windows" ]; then \
		if command -v zip >/dev/null 2>&1; then \
			(cd "$(RELEASE_DIST)/stage-$$os-$$arch" && zip -q -r "../$$base.zip" "$$base"); \
		elif command -v 7z >/dev/null 2>&1; then \
			(cd "$(RELEASE_DIST)/stage-$$os-$$arch" && 7z a -tzip -bso0 -bsp0 "../$$base.zip" "$$base"); \
		else \
			powershell.exe -NoProfile -Command "Compress-Archive -Path '$(RELEASE_DIST)/stage-$$os-$$arch/$$base' -DestinationPath '$(RELEASE_DIST)/$$base.zip' -Force"; \
		fi; \
	else \
		tar -C "$(RELEASE_DIST)/stage-$$os-$$arch" -czf "$(RELEASE_DIST)/$$base.tar.gz" "$$base"; \
	fi; \
	rm -rf "$(RELEASE_DIST)/stage-$$os-$$arch"

clean:
	rm -f p2p-chat-native-client p2p-chat-native-client-headless *.test
	rm -rf build/ dist/ fyne-cross/ vendor/

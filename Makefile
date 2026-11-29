GO ?= go
FYNE ?= $(shell command -v fyne 2>/dev/null || echo $(shell $(GO) env GOPATH)/bin/fyne)
VERSION ?= dev
APP_BUILD ?= 1
TARGET_GOOS ?= $(shell $(GO) env GOOS)
TARGET_GOARCH ?= $(shell $(GO) env GOARCH)
RELEASE_DIST := dist/release

.PHONY: all build build-headless test test-short race vet fmt-check vendor-android release-package release-bin clean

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

release-package:
	@set -eu; \
	os="$(TARGET_GOOS)"; arch="$(TARGET_GOARCH)"; \
	app_ver="$${VERSION#v}"; app_ver="$${app_ver%%-*}"; \
	case "$$app_ver" in \
		[0-9]*.[0-9]*) ;; \
		*) app_ver="0.1.0" ;; \
	esac; \
	mkdir -p "$(RELEASE_DIST)"; \
	if [ "$$os" = "linux" ]; then \
		rm -f Cotilla.tar.xz; \
		CGO_ENABLED=1 GOOS=linux GOARCH="$$arch" $(FYNE) package -os linux -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		mv Cotilla.tar.xz "$(RELEASE_DIST)/p2p-chat-native-client-$(VERSION)-linux-$$arch.tar.xz"; \
	elif [ "$$os" = "darwin" ] && [ "$$arch" = "universal" ]; then \
		rm -rf Cotilla.app "$(RELEASE_DIST)/stage-darwin"; \
		mkdir -p "$(RELEASE_DIST)/stage-darwin"; \
		CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 $(FYNE) package -os darwin -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		exec_name="$$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' Cotilla.app/Contents/Info.plist)"; \
		cp "Cotilla.app/Contents/MacOS/$$exec_name" "$(RELEASE_DIST)/stage-darwin/bin-arm64"; \
		rm -rf Cotilla.app; \
		CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 CGO_CFLAGS="-arch x86_64" CGO_LDFLAGS="-arch x86_64" $(FYNE) package -os darwin -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		cp "Cotilla.app/Contents/MacOS/$$exec_name" "$(RELEASE_DIST)/stage-darwin/bin-amd64"; \
		lipo -create "$(RELEASE_DIST)/stage-darwin/bin-arm64" "$(RELEASE_DIST)/stage-darwin/bin-amd64" -output "Cotilla.app/Contents/MacOS/$$exec_name"; \
		chmod +x "Cotilla.app/Contents/MacOS/$$exec_name"; \
		lipo -info "Cotilla.app/Contents/MacOS/$$exec_name"; \
		codesign --force --deep --sign - Cotilla.app; \
		ditto -c -k --sequesterRsrc --keepParent Cotilla.app "$(RELEASE_DIST)/p2p-chat-native-client-$(VERSION)-darwin-universal.zip"; \
		rm -rf Cotilla.app "$(RELEASE_DIST)/stage-darwin"; \
	elif [ "$$os" = "darwin" ]; then \
		rm -rf Cotilla.app; \
		CGO_ENABLED=1 GOOS=darwin GOARCH="$$arch" $(FYNE) package -os darwin -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		ditto -c -k --sequesterRsrc --keepParent Cotilla.app "$(RELEASE_DIST)/p2p-chat-native-client-$(VERSION)-darwin-$$arch.zip"; \
		rm -rf Cotilla.app; \
	elif [ "$$os" = "windows" ]; then \
		base="p2p-chat-native-client-$(VERSION)-windows-$$arch"; \
		stage="$(RELEASE_DIST)/stage-windows-$$arch/$$base"; \
		rm -rf Cotilla.exe "$(RELEASE_DIST)/stage-windows-$$arch"; \
		CGO_ENABLED=1 GOOS=windows GOARCH="$$arch" $(FYNE) package -os windows -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		mkdir -p "$$stage"; \
		mv Cotilla.exe "$$stage/Cotilla.exe"; \
		cp README.md "$$stage/"; \
		if command -v zip >/dev/null 2>&1; then \
			(cd "$(RELEASE_DIST)/stage-windows-$$arch" && zip -q -r "../$$base.zip" "$$base"); \
		elif command -v 7z >/dev/null 2>&1; then \
			(cd "$(RELEASE_DIST)/stage-windows-$$arch" && 7z a -tzip -bso0 -bsp0 "../$$base.zip" "$$base"); \
		else \
			powershell.exe -NoProfile -Command "Compress-Archive -Path '$(RELEASE_DIST)/stage-windows-$$arch/$$base' -DestinationPath '$(RELEASE_DIST)/$$base.zip' -Force"; \
		fi; \
		rm -rf "$(RELEASE_DIST)/stage-windows-$$arch"; \
	else \
		echo "Unsupported TARGET_GOOS=$$os" >&2; exit 1; \
	fi

release-bin: release-package

clean:
	rm -f p2p-chat-native-client p2p-chat-native-client-headless Cotilla.tar.xz Cotilla.exe Cotilla.apk *.test
	rm -rf Cotilla.app build/ dist/ fyne-cross/ vendor/

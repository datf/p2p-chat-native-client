GO ?= go
FYNE ?= $(shell command -v fyne 2>/dev/null || echo $(shell $(GO) env GOPATH)/bin/fyne)
VERSION ?= $(shell grep -m1 '^Version' FyneApp.toml 2>/dev/null | cut -d'"' -f2)
ifeq ($(strip $(VERSION)),)
VERSION := dev
endif
LDFLAGS := -X github.com/datf/p2p-chat-native-client/internal/session.AppVersion=$(VERSION)
APP_BUILD ?= 1
TARGET_GOOS ?= $(shell $(GO) env GOOS)
TARGET_GOARCH ?= $(shell $(GO) env GOARCH)
RELEASE_DIST := dist/release

.PHONY: all build build-headless test test-short race vet fmt-check demo demo-validate vendor-android check-android-tools package-android release-package release-bin clean

all: build build-headless test-short

build:
	CGO_ENABLED=1 CGO_CFLAGS_ALLOW='-fno-strict-overflow' $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o p2p-chat-native-client .

build-headless:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o p2p-chat-native-client-headless ./cmd/headless

test:
	$(GO) env -w CGO_CFLAGS_ALLOW='-fno-strict-overflow'
	$(GO) test -count=1 ./...

test-short:
	$(GO) env -w CGO_CFLAGS_ALLOW='-fno-strict-overflow'
	$(GO) test -short -count=1 ./...

race:
	$(GO) env -w CGO_CFLAGS_ALLOW='-fno-strict-overflow'
	$(GO) test -race -count=1 ./internal/session ./internal/store ./internal/debuglog ./internal/media ./internal/control

vet:
	$(GO) env -w CGO_CFLAGS_ALLOW='-fno-strict-overflow'
	$(GO) vet ./...

fmt-check:
	@unformatted="$$(gofmt -l . | grep -v '^vendor/' || true)"; \
	if [ -n "$$unformatted" ]; then \
		echo "ERROR: unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

## demo: capture headless Fyne screenshots and generate GitHub-ready docs/demo.svg
demo:
	CGO_ENABLED=1 CGO_CFLAGS_ALLOW='-fno-strict-overflow' $(GO) run ./cmd/demogen -out-dir docs

demo-validate:
	CGO_ENABLED=1 CGO_CFLAGS_ALLOW='-fno-strict-overflow' $(GO) run ./cmd/demogen -validate-only docs/demo.svg

vendor-android:
	$(GO) mod vendor
	@sed -i '/\/\/go:linkname zoneCache/d' vendor/github.com/wlynxg/anet/interface_android.go 2>/dev/null || true

CONTAINER_ENGINE ?= $(shell command -v podman 2>/dev/null || command -v docker 2>/dev/null)
FYNE_CROSS ?= $(shell command -v fyne-cross 2>/dev/null || echo $(shell $(GO) env GOPATH)/bin/fyne-cross)
ANDROID_KEYSTORE ?= release.keystore
ANDROID_KEYSTORE_PASS ?= cotilla123
ANDROID_KEY_ALIAS ?= cotilla
ANDROID_KEY_PASS ?= $(ANDROID_KEYSTORE_PASS)

check-android-tools:
	@command -v $(GO) >/dev/null 2>&1 || (echo "Error: go is not installed." && exit 1)
	@test -n "$(CONTAINER_ENGINE)" || (echo "Error: podman or docker is required for fyne-cross." && exit 1)
	@test -x "$(FYNE_CROSS)" || command -v fyne-cross >/dev/null 2>&1 || (echo "Installing fyne-cross..." && $(GO) install github.com/fyne-io/fyne-cross@latest)

$(ANDROID_KEYSTORE):
	keytool -genkeypair -v -keystore $(ANDROID_KEYSTORE) \
		-alias $(ANDROID_KEY_ALIAS) -keyalg RSA -keysize 2048 -validity 10000 \
		-storepass $(ANDROID_KEYSTORE_PASS) -keypass $(ANDROID_KEY_PASS) \
		-dname "CN=Cotilla, OU=Dev, O=Cotilla, L=Local, S=Local, C=US"

package-android: check-android-tools vendor-android $(ANDROID_KEYSTORE)
	$(FYNE_CROSS) android -app-id net.datf.cotilla -name Cotilla -release \
		-keystore $(ANDROID_KEYSTORE) -keystore-pass $(ANDROID_KEYSTORE_PASS) \
		-key-name $(ANDROID_KEY_ALIAS) -key-pass $(ANDROID_KEY_PASS) \
		-tags nocgo
	@mkdir -p $(RELEASE_DIST)
	@if [ -f fyne-cross/dist/android/Cotilla.apk ]; then \
		cp fyne-cross/dist/android/Cotilla.apk $(RELEASE_DIST)/Cotilla.apk; \
		echo "Built $(RELEASE_DIST)/Cotilla.apk"; \
	fi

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
	elif [ "$$os" = "darwin" ]; then \
		stage="$(RELEASE_DIST)/stage-darwin-$$arch"; \
		rm -rf Cotilla.app "$$stage"; \
		mkdir -p "$$stage"; \
		CGO_ENABLED=1 $(FYNE) build -os "darwin/$$arch" -release -o "$$stage/Cotilla"; \
		$(FYNE) package -os darwin -release -exe "$$stage/Cotilla" -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		if command -v dylibbundler >/dev/null 2>&1; then \
			dylibbundler -od -b \
				-x "Cotilla.app/Contents/MacOS/Cotilla" \
				-d "Cotilla.app/Contents/Frameworks" \
				-p "@executable_path/../Frameworks/"; \
		fi; \
		otool -L "Cotilla.app/Contents/MacOS/Cotilla"; \
		codesign --force --deep --sign - Cotilla.app; \
		ditto -c -k --sequesterRsrc --keepParent Cotilla.app "$(RELEASE_DIST)/p2p-chat-native-client-$(VERSION)-darwin-$$arch.zip"; \
		rm -rf Cotilla.app "$$stage"; \
	elif [ "$$os" = "windows" ]; then \
		base="p2p-chat-native-client-$(VERSION)-windows-$$arch"; \
		stage="$(RELEASE_DIST)/stage-windows-$$arch/$$base"; \
		rm -rf Cotilla.exe "$(RELEASE_DIST)/stage-windows-$$arch"; \
		CGO_ENABLED=1 GOOS=windows GOARCH="$$arch" $(FYNE) package -os windows -release -app-version "$$app_ver" -app-build "$(APP_BUILD)"; \
		mkdir -p "$$stage"; \
		mv Cotilla.exe "$$stage/Cotilla.exe"; \
		cp README.md "$$stage/"; \
		mingw_bin="$$(dirname "$$(command -v pkg-config 2>/dev/null || true)")"; \
		if [ -n "$$mingw_bin" ] && [ -d "$$mingw_bin" ]; then \
			for dll in "$$mingw_bin"/libopus-*.dll "$$mingw_bin"/libvpx-*.dll "$$mingw_bin"/libgcc_s_seh-1.dll "$$mingw_bin"/libstdc++-6.dll "$$mingw_bin"/libwinpthread-1.dll; do \
				[ -f "$$dll" ] && cp "$$dll" "$$stage/"; \
			done; \
		fi; \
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

SHELL := /bin/bash

# Host builds stay in bin/ (every script and doc uses bin/term); cross builds
# live in bin/<goos>-<goarch>/ so a host build cannot overwrite a binary meant
# for another machine.
BIN_DIR := bin
BINARY := $(BIN_DIR)/term
GL_BINARY := $(BIN_DIR)/term-gl
HEADLESS_BINARY := $(BIN_DIR)/term-headless
PKG := ./...
GO ?= go

# Build identity stamped into the binary. A tagged build reports the tag; an
# untagged checkout reports dev. Packaging can override VERSION, COMMIT and
# BUILD_DATE for reproducible artifacts.
VERSION ?= $(shell git describe --tags --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell if [ -n "$$SOURCE_DATE_EPOCH" ]; then date -u -r "$$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || date -u -d "@$$SOURCE_DATE_EPOCH" '+%Y-%m-%dT%H:%M:%SZ'; else date -u '+%Y-%m-%dT%H:%M:%SZ'; fi)
VERSION_LDFLAGS := -X github.com/kiltum/term/internal/version.Version=$(VERSION) -X github.com/kiltum/term/internal/version.Commit=$(COMMIT) -X github.com/kiltum/term/internal/version.Date=$(BUILD_DATE)

# macOS packaging. The bundle is unsigned by default; sign/notarize need an
# Apple Developer identity and keychain profile.
OUT_DIR ?= dist
APP = $(OUT_DIR)/term.app
BUNDLE_ID ?= dev.kiltum.term
BUILD_NUMBER ?= 1
MACOS_MIN ?= 13.0
# DIAG=1 builds the diagnostic variant: SIGUSR1 writes all goroutine stacks to
# $TMPDIR/term-stack-<pid>.txt and -version names the build "diag". `package`
# stays the clean user build; `local` turns it on, and `make package DIAG=1`
# produces a diagnostic bundle for a tester who must capture a hang.
DIAG ?=
# cgo builds otherwise take the build machine's macOS version as their
# deployment target (a Tahoe-built bundle refused to start on Sonoma). Keep the
# GUI binaries compatible with LSMinimumSystemVersion. The flags are explicit
# because the Go build cache keys on CGO_CFLAGS, not on
# MACOSX_DEPLOYMENT_TARGET: without them cached objects built on a newer macOS
# are reused and ld warns that they target (e.g.) 26.0 while linking for 13.0.
export MACOSX_DEPLOYMENT_TARGET ?= $(MACOS_MIN)
ifeq ($(shell $(GO) env GOOS),darwin)
CGO_CFLAGS += -mmacosx-version-min=$(MACOS_MIN)
CGO_LDFLAGS += -mmacosx-version-min=$(MACOS_MIN)
export CGO_CFLAGS CGO_LDFLAGS
endif
ARCHS ?= arm64 amd64
CODESIGN_IDENTITY ?=
NOTARY_PROFILE ?=

# Locate tools installed by `make tools`, falling back to PATH.
TOOLBIN := $(shell $(GO) env GOBIN)
ifeq ($(TOOLBIN),)
TOOLBIN := $(shell $(GO) env GOPATH)/bin
endif
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo $(TOOLBIN)/golangci-lint)
GOFUMPT ?= $(shell command -v gofumpt 2>/dev/null || echo $(TOOLBIN)/gofumpt)
GOIMPORTS ?= $(shell command -v goimports 2>/dev/null || echo $(TOOLBIN)/goimports)
BENCHSTAT ?= $(shell command -v benchstat 2>/dev/null || echo $(TOOLBIN)/benchstat)
NFPM ?= $(shell command -v nfpm 2>/dev/null || echo $(TOOLBIN)/nfpm)

# Tool versions are pinned here and mirrored in .github/workflows/ci.yml.
# Keep them exact: `make tools` and CI must install the same binaries.
GOLANGCI_LINT_VERSION ?= v2.15.0
GOFUMPT_VERSION ?= v0.12.0
GOIMPORTS_VERSION ?= v0.52.0
BENCHSTAT_VERSION ?= v0.0.0-20261009192801-be2c69fb417e
NFPM_VERSION ?= v2.49.0

# `make build` and `make run` need only Go and the C toolchain. The targets
# that use the pinned developer tools fail with this hint instead of a shell
# "No such file or directory". tools land in GOBIN/GOPATH/bin, which is where
# the variables above look, so no PATH change is needed.
define require_tool
	@test -x "$(1)" || { echo "$(notdir $(1)) not found: run 'make tools' once"; exit 1; }
endef

# Package directories of this module. go list skips nested modules, so the
# vendored tuitest checkout under tests/ is not reformatted or linted here.
PKGDIRS := $(shell $(GO) list -f '{{.Dir}}' ./...)

.PHONY: all build build-gui build-headless linux linux-ui linux-packages deb rpm dist run test test-race bench bench-record bench-compare vet lint fmt fmt-check fuzz-short fuzz-all conformance esctest2 vtdiff vtdiff-random hyperlink-demo package local sign notarize icons tools clean clean-cache

all: fmt-check vet test build linux

build: build-gui build-headless

build-gui: build-gui-metal build-gui-gl

build-gui-metal:
	@mkdir -p $(@D)
	$(GO) build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o $(BINARY) ./cmd/term

# OpenGL build of the UI for macOS VMs without Metal. The main binary execs it
# next to itself when MTLCreateSystemDefaultDevice fails, or with -opengl.
build-gui-gl:
	@if [ "$$(uname -s)" = Darwin ]; then \
		mkdir -p $(BIN_DIR) && \
		$(GO) build -trimpath -tags nometal -ldflags "$(VERSION_LDFLAGS)" -o $(GL_BINARY) ./cmd/term; \
	fi

# Pure Go, CGO disabled: the core, worker and SSH proxy only. Use this on a
# remote Linux host with no X11/Wayland or desktop libraries.
build-headless:
	@mkdir -p $(@D)
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o $(HEADLESS_BINARY) ./cmd/term-headless

# Cross-compile the headless companion for Linux servers:
# bin/linux-<arch>/term-headless. Both common architectures by default; pass
# LINUX_ARCHS=arm64 to build a single one.
LINUX_ARCHS ?= amd64 arm64
linux:
	@for arch in $(LINUX_ARCHS); do \
		mkdir -p $(BIN_DIR)/linux-$$arch && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch \
			$(GO) build -trimpath -ldflags "$(VERSION_LDFLAGS)" \
			-o $(BIN_DIR)/linux-$$arch/term-headless ./cmd/term-headless || exit 1; \
	done
	@echo built: $(foreach arch,$(LINUX_ARCHS),$(BIN_DIR)/linux-$(arch)/term-headless)

# Build the Gio UI for Linux on this host. Needs a C toolchain and the
# X11/Wayland/EGL development packages (docs/LINUX.md); CGO is required.
linux-ui:
	@if [ "$$($(GO) env GOOS)" != linux ]; then \
		echo "linux-ui needs a Linux host with X11/Wayland/EGL development packages"; exit 1; \
	fi
	@mkdir -p $(BIN_DIR)/linux-$$($(GO) env GOARCH)
	CGO_ENABLED=1 GOOS=linux GOARCH=$$($(GO) env GOARCH) \
		$(GO) build -trimpath -ldflags "$(VERSION_LDFLAGS)" \
		-o $(BIN_DIR)/linux-$$($(GO) env GOARCH)/term ./cmd/term

# Build .deb and .rpm packages with nfpm (pin: make tools). The headless
# packages cross-build anywhere; the UI package is included only with UI=1 and
# only when its Linux binary exists (linux-ui runs automatically on a Linux host
# unless UI=0).
#   make linux-packages              both formats, headless + host UI on Linux
#   make deb / make rpm              one format
#   UI=0 make linux-packages         headless only (works from macOS)
#   LINUX_ARCHS=amd64 make deb       one architecture
LINUX_OUT_DIR ?= $(OUT_DIR)/linux
FORMATS ?= deb rpm
UI ?= $(if $(filter linux,$(shell $(GO) env GOOS)),1,0)
linux-packages: linux
	@if [ "$(UI)" = 1 ]; then $(MAKE) linux-ui; fi
	$(call require_tool,$(NFPM))
	VERSION="$(VERSION)" COMMIT="$(COMMIT)" BUILD_DATE="$(BUILD_DATE)" \
		BIN_DIR="$(BIN_DIR)" OUT_DIR="$(LINUX_OUT_DIR)" UI="$(UI)" \
		FORMATS="$(FORMATS)" LINUX_ARCHS="$(LINUX_ARCHS)" \
		NFPM="$(NFPM)" ./packaging/package-linux.sh

deb: FORMATS := deb
deb: linux-packages
rpm: FORMATS := rpm
rpm: linux-packages

# Everything a tester needs for this version in OUT_DIR: the macOS universal
# zip plus the Linux .deb/.rpm packages. Previous zip/Linux artifacts are
# cleared so the directory only holds this build. On a Linux host the UI
# package is included too; on macOS only the headless packages can be
# cross-built.
ifeq ($(shell $(GO) env GOOS),darwin)
DIST_DEPS := package linux-packages
else
DIST_DEPS := linux-packages
endif
dist:
	rm -rf "$(LINUX_OUT_DIR)" "$(OUT_DIR)"/term-*-macos.zip "$(OUT_DIR)"/term-notarize.zip
	$(MAKE) $(DIST_DEPS)
ifeq ($(shell $(GO) env GOOS),darwin)
	@echo "note: Linux UI packages need a Linux host (make linux-ui); only term-headless packages are included"
endif
	@echo "artifacts in $(OUT_DIR):"
	@find $(OUT_DIR) -maxdepth 2 -type f \( -name '*.zip' -o -name '*.deb' -o -name '*.rpm' \) -print | sort

# Universal .app bundle plus dist/term-<version>-macos.zip. Unsigned; use sign
# and notarize when a Developer ID identity and notary profile are configured.
package:
	VERSION="$(VERSION)" COMMIT="$(COMMIT)" BUILD_DATE="$(BUILD_DATE)" \
	BUNDLE_ID="$(BUNDLE_ID)" BUILD_NUMBER="$(BUILD_NUMBER)" \
	MACOS_MIN="$(MACOS_MIN)" ARCHS="$(ARCHS)" OUT_DIR="$(OUT_DIR)" GO="$(GO)" \
	DIAG="$(DIAG)" ./packaging/package-macos.sh

# Regenerate the app-icon assets on the macOS icon grid (needs ImageMagick).
icons:
	./icon/generate.sh

# Build the bundle and install it for local use. This is the diagnostic build:
# SIGUSR1 dumps goroutine stacks (see docs/DEBUGGING.md) and -version says
# "diag". It is packaged into dist-local/ so the clean user artifact in dist/
# is not overwritten. Quit the running app first; replacing a bundle under a
# live process leaves the old window on the old code.
INSTALL_DIR ?= /Applications
local: OUT_DIR := dist-local
local: DIAG := 1
local: package
	@mkdir -p "$(INSTALL_DIR)" || { echo "cannot create $(INSTALL_DIR); run with sudo or set INSTALL_DIR"; exit 1; }
	@test -w "$(INSTALL_DIR)" || { echo "$(INSTALL_DIR) is not writable; run with sudo or set INSTALL_DIR"; exit 1; }
	rm -rf "$(INSTALL_DIR)/term.app"
	ditto "$(APP)" "$(INSTALL_DIR)/term.app"
	@echo "installed $(INSTALL_DIR)/term.app (diagnostic build; -version shows diag)"

sign: package
	@test -n "$(CODESIGN_IDENTITY)" || { echo "set CODESIGN_IDENTITY='Developer ID Application: ...' (or '-' for ad-hoc)"; exit 1; }
	@for bin in "$(APP)/Contents/MacOS/term-gl" "$(APP)/Contents/MacOS/term-headless"; do \
		codesign --force --options runtime $(if $(filter -,$(CODESIGN_IDENTITY)),,--timestamp) --sign "$(CODESIGN_IDENTITY)" "$$bin" || exit 1; \
	done
	codesign --force --options runtime $(if $(filter -,$(CODESIGN_IDENTITY)),,--timestamp) --sign "$(CODESIGN_IDENTITY)" "$(APP)"
	codesign --verify --deep --strict --verbose=2 "$(APP)"

notarize: sign
	@test -n "$(NOTARY_PROFILE)" || { echo "set NOTARY_PROFILE to a notarytool keychain profile (xcrun notarytool store-credentials)"; exit 1; }
	ditto -c -k --keepParent "$(APP)" "$(OUT_DIR)/term-notarize.zip"
	xcrun notarytool submit "$(OUT_DIR)/term-notarize.zip" --keychain-profile "$(NOTARY_PROFILE)" --wait
	xcrun stapler staple "$(APP)"
	xcrun stapler validate "$(APP)"
	@# The zips made before stapling do not carry the ticket; replace the
	@# distribution zip with the stapled bundle.
	ditto -c -k --keepParent "$(APP)" "$(OUT_DIR)/term-$(VERSION)-macos.zip"

run:
	$(GO) run ./cmd/term

test:
	$(GO) test $(PKG)

test-race:
	$(GO) test -race $(PKG)

bench:
	$(GO) test -run '^$$' -bench . -benchmem $(PKG)

# Record a benchstat-compatible baseline for the current host. The file is
# keyed by GOOS/GOARCH; commit it when the change is deliberate.
BENCH_COUNT ?= 6
BENCH_FILE ?= benchmarks/$(shell $(GO) env GOOS)-$(shell $(GO) env GOARCH).txt
bench-record:
	BENCH_COUNT=$(BENCH_COUNT) BENCH_FILE=$(BENCH_FILE) ./benchmarks/record.sh

# Compare the recorded baseline with a fresh run (or another file):
#   make bench-record BENCH_FILE=/tmp/new.txt
#   benchstat $(BENCH_FILE) /tmp/new.txt
bench-compare:
	@test -n "$(BENCH_NEW)" || { echo "set BENCH_NEW=<new baseline file>"; exit 1; }
	@test -x "$(BENCHSTAT)" || { echo "benchstat not found: run make tools"; exit 1; }
	$(BENCHSTAT) $(BENCH_FILE) $(BENCH_NEW)

vet:
	$(GO) vet $(PKG)

lint:
	$(call require_tool,$(GOLANGCI_LINT))
	$(GOLANGCI_LINT) run

fmt:
	$(call require_tool,$(GOFUMPT))
	$(call require_tool,$(GOIMPORTS))
	$(GOFUMPT) -w $(PKGDIRS)
	$(GOIMPORTS) -w $(PKGDIRS)

# Match the formatters enabled in .golangci.yml. gofumpt is stricter than
# gofmt, so a clean gofumpt run also covers plain gofmt.
fmt-check:
	$(call require_tool,$(GOFUMPT))
	$(call require_tool,$(GOIMPORTS))
	@files=$$($(GOFUMPT) -l $(PKGDIRS)); if [ -n "$$files" ]; then echo "gofumpt wants changes:"; echo "$$files"; exit 1; fi
	@files=$$($(GOIMPORTS) -l $(PKGDIRS)); if [ -n "$$files" ]; then echo "goimports wants changes:"; echo "$$files"; exit 1; fi

# Short bounded fuzz run over the parser target (see docs/TESTING.md).
FUZZTIME ?= 30s
fuzz-short:
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzParser -fuzztime $(FUZZTIME)

# All fuzz targets, one bounded run each. `go test -fuzz` accepts one target
# per invocation, so they run serially.
fuzz-all:
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzParser -fuzztime $(FUZZTIME)
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzOSC -fuzztime $(FUZZTIME)
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzDCS -fuzztime $(FUZZTIME)
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzAPC -fuzztime $(FUZZTIME)
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzSixel -fuzztime $(FUZZTIME)
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzProgramStatus -fuzztime $(FUZZTIME)
	$(GO) test ./internal/protocol -run '^$$' -fuzz FuzzDecodeMessage -fuzztime $(FUZZTIME)
	$(GO) test ./internal/protocol -run '^$$' -fuzz FuzzDecodeClientMessage -fuzztime $(FUZZTIME)
	$(GO) test ./internal/protocol -run '^$$' -fuzz FuzzDecodeWorkerMessage -fuzztime $(FUZZTIME)
	$(GO) test ./internal/themes -run '^$$' -fuzz FuzzSniffContent -fuzztime $(FUZZTIME)
	$(GO) test ./internal/themes -run '^$$' -fuzz FuzzParseContent -fuzztime $(FUZZTIME)
	$(GO) test ./internal/themes -run '^$$' -fuzz FuzzParseBplist -fuzztime $(FUZZTIME)
	$(GO) test ./internal/search -run '^$$' -fuzz FuzzFind -fuzztime $(FUZZTIME)
	$(GO) test ./internal/config -run '^$$' -fuzz FuzzDecode -fuzztime $(FUZZTIME)

# Print OSC 8 links for an interactive hyperlink check (see docs/SMOKE.md).
hyperlink-demo:
	sh tests/hyperlink-demo.sh

conformance:
	$(GO) test ./vt/... -run 'TestConformance' -v

# Requires the esctest2 checkout under tests/esctest2.
esctest2:
	$(GO) run ./tests/esctest2run -per-class

# Differential tests of vt against tuitest's emulator. tests/tuitest is a
# separate module with its own dependency graph (see docs/TESTING.md).
vtdiff:
	cd tests/tuitest && $(GO) test -run '^TestVTAgreement$$' .

# Randomized discovery sweep; failures are minimized and reported. Known
# reference-emulator divergences are skipped with a log line.
vtdiff-random:
	cd tests/tuitest && TERM_VTDIFF_ITER=1000 $(GO) test -run '^TestVTRandomized$$' .

# Tool versions are pinned above and mirrored in CI; never use @latest.
tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install golang.org/x/tools/cmd/goimports@$(GOIMPORTS_VERSION)
	$(GO) install golang.org/x/perf/cmd/benchstat@$(BENCHSTAT_VERSION)
	$(GO) install github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION)

clean:
	rm -rf bin dist dist-local
	# Binaries from an ad-hoc `go build ./cmd/...` land in the repository root.
	rm -f term term-gl term-headless

# The Go build cache is shared by every project on the machine and costs time
# to refill, so `clean` leaves it alone. Correct compiler flags already
# invalidate the entries that matter; this target is for a guaranteed cold
# build when diagnosing a bad cache.
clean-cache:
	$(GO) clean -cache

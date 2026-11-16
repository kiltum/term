SHELL := /bin/bash

BINARY := bin/term
PKG := ./...
GO ?= go

# Locate tools installed by `make tools`, falling back to PATH.
TOOLBIN := $(shell $(GO) env GOBIN)
ifeq ($(TOOLBIN),)
TOOLBIN := $(shell $(GO) env GOPATH)/bin
endif
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo $(TOOLBIN)/golangci-lint)
GOFUMPT ?= $(shell command -v gofumpt 2>/dev/null || echo $(TOOLBIN)/gofumpt)
GOIMPORTS ?= $(shell command -v goimports 2>/dev/null || echo $(TOOLBIN)/goimports)

# Tool versions are pinned here and mirrored in .github/workflows/ci.yml.
# Keep them exact: `make tools` and CI must install the same binaries.
GOLANGCI_LINT_VERSION ?= v2.15.0
GOFUMPT_VERSION ?= v0.12.0
GOIMPORTS_VERSION ?= v0.52.0

# Package directories of this module. go list skips nested modules, so the
# vendored tuitest checkout under tests/ is not reformatted or linted here.
PKGDIRS := $(shell $(GO) list -f '{{.Dir}}' ./...)

.PHONY: all build run test test-race bench vet lint fmt fmt-check fuzz-short fuzz-all conformance esctest2 vtdiff vtdiff-random hyperlink-demo tools clean

all: fmt-check vet test build

build:
	$(GO) build -trimpath -o $(BINARY) ./cmd/term

run:
	$(GO) run ./cmd/term

test:
	$(GO) test $(PKG)

test-race:
	$(GO) test -race $(PKG)

bench:
	$(GO) test -run '^$$' -bench . -benchmem $(PKG)

vet:
	$(GO) vet $(PKG)

lint:
	$(GOLANGCI_LINT) run

fmt:
	$(GOFUMPT) -w $(PKGDIRS)
	$(GOIMPORTS) -w $(PKGDIRS)

# Match the formatters enabled in .golangci.yml. gofumpt is stricter than
# gofmt, so a clean gofumpt run also covers plain gofmt.
fmt-check:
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
	$(GO) test ./internal/themes -run '^$$' -fuzz FuzzSniffContent -fuzztime $(FUZZTIME)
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

clean:
	rm -rf bin

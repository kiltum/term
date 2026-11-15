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

.PHONY: all build run test test-race bench vet lint fmt fmt-check fuzz-short conformance esctest2 tools clean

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
	$(GOFUMPT) -w .
	$(GO) fmt $(PKG)

fmt-check:
	@files=$$(gofmt -l .); if [ -n "$$files" ]; then echo "unformatted files:"; echo "$$files"; exit 1; fi

# Short fuzz run; the parser target lands in M1.
fuzz-short:
	$(GO) test ./vt/... -run '^$$' -fuzz FuzzParser -fuzztime 30s

conformance:
	$(GO) test ./vt/... -run 'TestConformance' -v

# Requires the esctest2 checkout under tests/esctest2.
esctest2:
	$(GO) run ./tests/esctest2run -per-class

# Tool versions are pinned by go.mod once `go get -tool` is adopted in M1.
tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	$(GO) install mvdan.cc/gofumpt@latest

clean:
	rm -rf bin

SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

GO ?= go
DIST_DIR := dist
LDFLAGS := -s -w
GOFLAGS := -trimpath
ARCHES := arm64 amd64

.PHONY: help build build-all vet test clean

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*##"; printf "Usage: make <target>\n\nTargets:\n"} /^[a-zA-Z0-9_-]+:.*##/ { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build baymi for native OS/arch
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/baymi ./cmd/baymi

build-all: ## Cross-compile static baymi binaries for linux/arm64 and linux/amd64
	@for arch in $(ARCHES); do \
		mkdir -p $(DIST_DIR)/linux-$$arch; \
		echo "  BUILD linux/$$arch baymi"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$$arch/baymi ./cmd/baymi || exit 1; \
	done

vet: ## Run go vet for linux/arm64, linux/amd64, and darwin/arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) vet ./...
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) vet ./...
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) vet ./...

test: ## Run unit tests with race detector
	$(GO) test -race -count=1 ./...

clean: ## Remove built binaries
	rm -rf $(DIST_DIR)

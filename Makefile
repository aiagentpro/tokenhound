# TokenHound developer tasks. POSIX shell recipes only, so every target works on
# macOS, Linux and Windows (Git Bash).

SHELL := /bin/sh

GO                    ?= go
GOLANGCI_LINT         ?= golangci-lint
GOLANGCI_LINT_VERSION := v2.15.0
GORELEASER            ?= goreleaser
GORELEASER_VERSION    := v2.20.2
FUZZTIME              ?= 30s
# Minimum statement coverage (percent) of each core package, see cover-core.
COVER_MIN             ?= 85
# The race detector needs cgo: on by default only when cgo is enabled.
RACE                  ?= $(if $(filter 1,$(shell $(GO) env CGO_ENABLED)),-race,)
EXE                   := $(shell $(GO) env GOEXE)

.DEFAULT_GOAL := help

.PHONY: help ci cross build test lint lint-selftest dash-lint registry-test registry-ids leak-test skill-lint self-scan fuzz cover cover-core cover-library snapshot tools release-tools

help: ## List the available targets
	@echo "Usage: make <target>"
	@echo
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /|/' | awk -F'|' '{ printf "  %-14s %s\n", $$1, $$2 }'

ci: ## Run every CI gate locally (use before merging into dev; GitHub CI runs only for main)
	$(MAKE) build lint lint-selftest dash-lint cross test registry-test registry-ids leak-test skill-lint self-scan cover-core cover-library
	$(GO) mod tidy -diff
	$(GO) mod verify

cross: ## Vet and compile tests for Linux and Windows from this machine
	GOOS=linux $(GO) vet ./...
	GOOS=windows $(GO) vet ./...
	GOOS=windows $(GO) test -count=1 -exec=true ./... >/dev/null

build: ## Build bin/tokenhound for this platform
	$(GO) build -trimpath -o bin/tokenhound$(EXE) ./cmd/tokenhound

test: ## Run all unit tests (with -race by default)
	$(GO) test $(RACE) ./...

lint: ## Run golangci-lint (architecture rules) and the errtext checker
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { echo "golangci-lint not found; run 'make tools'"; exit 2; }
	$(GOLANGCI_LINT) run ./...
	$(GO) run ./tools/errtextlint ./...

lint-selftest: ## Prove every forbidigo and depguard rule fires on its fixture
	GOLANGCI_LINT=$(GOLANGCI_LINT) sh scripts/lint-selftest.sh

dash-lint: ## Fail on em dash, en dash and ellipsis characters in tracked files
	$(GO) run ./tools/dashlint

registry-test: ## Validate the registry, generate test keys and run golden detection tests
	$(GO) test -cover ./internal/registry/... ./tools/testkeys/...

registry-ids: ## Fail if a released provider or detector id was removed or renamed
	$(GO) run ./tools/registryids

leak-test: ## Fail if any reporter or debug log prints more of a key than its redacted form
	$(GO) test -count=1 -run '^TestLeak' ./internal/cli/ ./internal/engine/ ./internal/mcpserver/ ./internal/netx/ ./tools/testkeys/leakcheck/ ./tests/action/

skill-lint: ## Check the agent skill's commands, flags and MCP tools against the binary
	$(GO) test -count=1 -run '^TestSkill' ./internal/cli/

self-scan: ## Scan this repository and fail on any unsuppressed finding
	mkdir -p bin && $(GO) run ./cmd/tokenhound scan . --no-verify --format json -o bin/self-scan.json && $(GO) run ./tools/selfscan bin/self-scan.json

fuzz: ## Run each fuzz target for FUZZTIME (default 30s)
	GO=$(GO) FUZZTIME=$(FUZZTIME) sh scripts/fuzz.sh

cover: ## Print per-package test coverage
	$(GO) test -cover -coverprofile=coverage.out ./...

cover-core: ## Fail if a core package has less than COVER_MIN percent test coverage (default 85)
	$(GO) run ./tools/covercore -min $(COVER_MIN)

cover-library: ## Fail if the public root package has less than COVER_MIN percent coverage (default 85)
	GO=$(GO) COVER_MIN=$(COVER_MIN) sh scripts/cover-library.sh

snapshot: ## Build snapshot binaries for 6 targets into dist/ (no publish)
	@command -v $(GORELEASER) >/dev/null 2>&1 || { echo "goreleaser not found; run 'make release-tools'"; exit 2; }
	$(GORELEASER) release --snapshot --clean

tools: ## Install the pinned golangci-lint into GOBIN
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

release-tools: ## Install the pinned goreleaser into GOBIN (for snapshot)
	$(GO) install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)

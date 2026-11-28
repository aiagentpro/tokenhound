# TokenHound developer tasks. POSIX shell recipes only, so every target works on
# macOS, Linux and Windows (Git Bash).

SHELL := /bin/sh

GO                    ?= go
GOLANGCI_LINT         ?= golangci-lint
GOLANGCI_LINT_VERSION := v2.15.0
GORELEASER            ?= goreleaser
GORELEASER_VERSION    := v2.20.2
ACTIONLINT            ?= actionlint
ACTIONLINT_VERSION    := v1.7.12
NODE                  ?= node
PYTHON                ?= python3
DOCKER                ?= docker
FUZZTIME              ?= 30s
# Benchmark summary bench-sync pulls: the benchmark directory (its newest
# results/<date>/summary.json) or a published summary.json.
BENCH_SUMMARY         ?= benchmark
# Minimum statement coverage (percent) of each core package, see cover-core.
COVER_MIN             ?= 85
# The race detector needs cgo: on by default only when cgo is enabled.
RACE                  ?= $(if $(filter 1,$(shell $(GO) env CGO_ENABLED)),-race,)
EXE                   := $(shell $(GO) env GOEXE)

.DEFAULT_GOAL := help

.PHONY: help ci community-check docs-walkthrough examples-test social-preview bench-sync bench-check bench-test bench-reproduce cross build test test-benchmark no-benchmark-tag no-benchmark-tag-selftest lint lint-selftest dash-lint registry-test registry-ids leak-test skill-lint self-scan threat-model-check fuzz cover cover-core cover-library snapshot workflow-check release-check channel-check go-install-check npm-test npm-install-test pypi-test pypi-install-test docker-smoke tools release-tools fuzz-list fuzz-selftest readme-gen readme-check link-check demo-env-selftest launch-render launch-check e2e-adoption checklist-check

help: ## List the available targets
	@echo "Usage: make <target>"
	@echo
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /|/' | awk -F'|' '{ printf "  %-18s %s\n", $$1, $$2 }'

ci: ## Run every CI gate locally, fast and nightly tiers (use before merging into dev; GitHub CI runs only for main)
	$(MAKE) build lint lint-selftest fuzz-selftest dash-lint cross test test-benchmark e2e-adoption no-benchmark-tag-selftest registry-test registry-ids leak-test skill-lint self-scan threat-model-check checklist-check bench-check bench-test cover-core cover-library workflow-check community-check examples-test go-install-check npm-test pypi-test readme-check link-check demo-env-selftest launch-check
	@if command -v $(GORELEASER) >/dev/null 2>&1; then $(MAKE) release-check; else echo "release-check skipped: goreleaser not found (make release-tools)"; fi
	@if command -v $(GORELEASER) >/dev/null 2>&1 && command -v $(NODE) >/dev/null 2>&1; then $(MAKE) npm-install-test; else echo "npm-install-test skipped: needs goreleaser and node (release-check leaves bin/release/ for it)"; fi
	@if command -v $(GORELEASER) >/dev/null 2>&1 && command -v $(PYTHON) >/dev/null 2>&1 && command -v uvx >/dev/null 2>&1; then $(MAKE) pypi-install-test; else echo "pypi-install-test skipped: needs goreleaser, python3 and uvx (release-check leaves bin/release/ for it)"; fi
	@if command -v $(GORELEASER) >/dev/null 2>&1; then $(MAKE) docker-smoke; else echo "docker-smoke skipped: needs goreleaser (release-check leaves bin/release/ for it)"; fi
	$(GO) mod tidy -diff
	$(GO) mod verify

bench-sync: ## Pull the newest published summary under benchmark/results/ (or BENCH_SUMMARY=<summary.json>) into docs/benchmark/results.json and regenerate the README block
	$(GO) run ./tools/benchsync -summary "$(BENCH_SUMMARY)"

bench-check: ## Fail if the README benchmark block differs from what docs/benchmark/results.json generates
	$(GO) run ./tools/benchsync -check

bench-test: ## Benchmark (benchmark/, its own module): gofmt, vet, unit tests and the TokenHound self-scan (make -C benchmark ci)
	$(MAKE) -C benchmark ci

bench-reproduce: ## Rerun the benchmark at the newest published seed and require every number to match (needs Docker; make -C benchmark reproduce)
	$(MAKE) -C benchmark reproduce

readme-gen: ## Regenerate the README badges, demo, surfaces, providers and install-matrix blocks (the benchmark block is bench-sync's)
	$(GO) run ./tools/readmegen

readme-check: ## Fail on README block drift, section order, quickstart, prevention claims beyond docs/hooks/policy.md, a key-shaped string in the README or demo log, or an oversized demo GIF
	$(GO) run ./tools/readmegen -check

link-check: ## Fail on a broken relative link or #anchor in any tracked Markdown file (offline; external URLs are not checked)
	$(GO) run ./tools/linkcheck

launch-render: ## Render docs/launch/ (write-up, remembers post, video script, drafts, share card) from templates, results.json and the registry
	$(GO) run ./tools/genremembers
	GO=$(GO) $(GO) run ./tools/launchrender

launch-check: ## Fail on docs/launch/ drift, an unsourced number, a claim beyond docs/hooks/policy.md, a key-shaped string, a dash or a draft rule
	$(GO) run ./tools/genremembers -check
	GO=$(GO) $(GO) run ./tools/launchrender -check
	$(GO) run ./tools/dashlint $$(find docs/launch -type f -name '*.md' -o -type f -name '*.tmpl' -o -type f -name '*.yaml')

demo-env-selftest: ## Prove scripts/demo-env.sh seeds the demo sandbox from env keys and prints no key (generated test keys only)
	GO=$(GO) sh scripts/demo-env-selftest.sh

cross: ## Vet and compile tests (and the e2e adoption suite) for Linux and Windows from this machine
	GOOS=linux $(GO) vet ./...
	GOOS=windows $(GO) vet ./...
	GOOS=windows $(GO) test -count=1 -exec=true ./... >/dev/null
	GOOS=windows $(GO) vet -tags e2e ./e2e/...

build: ## Build bin/tokenhound for this platform
	$(GO) build -trimpath -o bin/tokenhound$(EXE) ./cmd/tokenhound

test: ## Run all unit tests (with -race by default)
	$(GO) test $(RACE) ./...

e2e-adoption: ## Run the v1.0 adoption suite: one end-to-end test per adoption-blocker promise (e2e/adoption, build tag e2e)
	$(GO) vet -tags e2e ./e2e/...
	$(GO) test -count=1 -tags e2e ./e2e/adoption/

test-benchmark: ## Run all unit tests of the benchmark build (-tags benchmark: verify answers from ground truth)
	$(GO) test -tags benchmark ./...

no-benchmark-tag: ## Fail if a binary under bin/release/ is a benchmark build (run make snapshot first)
	GO=$(GO) sh scripts/no-benchmark-tag.sh bin/release

no-benchmark-tag-selftest: ## Build a default and a benchmark binary and prove no-benchmark-tag tells them apart
	GO=$(GO) sh scripts/no-benchmark-tag-selftest.sh

lint: ## Run golangci-lint (architecture rules, default, benchmark and e2e builds) and the errtext checker
	@command -v $(GOLANGCI_LINT) >/dev/null 2>&1 || { echo "golangci-lint not found; run 'make tools'"; exit 2; }
	$(GOLANGCI_LINT) run ./...
	$(GOLANGCI_LINT) run --build-tags benchmark ./...
	$(GOLANGCI_LINT) run --build-tags e2e ./e2e/...
	$(GO) run ./tools/errtextlint ./...
	GOFLAGS=-tags=benchmark $(GO) run ./tools/errtextlint ./...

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

self-scan: ## Scan this repository and its git history and fail on any unsuppressed finding
	mkdir -p bin && $(GO) run ./cmd/tokenhound scan . --history --no-verify --format json -o bin/self-scan.json && $(GO) run ./tools/selfscan bin/self-scan.json

community-check: ## Check issue forms, labels, CITATION.cff, CODEOWNERS, PR template, examples and the social preview; run their self-tests
	$(GO) run ./tools/communitycheck
	$(GO) test -count=1 ./tools/communitycheck/ ./tools/internal/labels/ ./tools/labelsync/ ./tools/issueguard/ ./tools/socialpreview/
	$(GO) run ./tools/socialpreview -check
	sh scripts/repo-settings-selftest.sh
	@if command -v uvx >/dev/null 2>&1; then uvx "cffconvert==$$(sh scripts/tool-pins.sh cffconvert)" --validate -i CITATION.cff; else echo "cffconvert skipped: uvx not found (CI runs cffconvert --validate)"; fi

docs-walkthrough: ## Run CONTRIBUTING.md "Add a provider in 10 minutes" for a throwaway provider in a scratch copy (under 10 minutes)
	GO=$(GO) sh scripts/docs-walkthrough.sh

examples-test: ## Test the examples and run the Go library example on generated fixtures
	$(GO) test -count=1 ./examples/...
	GO=$(GO) sh scripts/examples-run.sh

social-preview: ## Render docs/media/social-preview.png (1280x640) from the share card fonts
	$(GO) run ./tools/socialpreview

threat-model-check: ## Fail if docs/threat-model.md cites a test, CI job, lint rule or file that does not exist
	$(GO) run ./tools/threatmodelcheck

checklist-check: ## Fail if docs/release/v1-checklist.md misses a PRD blocker or NFR, or a row's test, job or file does not exist
	$(GO) run ./tools/checklistcheck

fuzz: ## Run each fuzz target for FUZZTIME (default 30s; CI fuzz-short uses 20s per target)
	GO=$(GO) FUZZTIME=$(FUZZTIME) sh scripts/fuzz.sh

fuzz-selftest: ## Prove scripts/fuzz.sh fails a target go test cannot fuzz (build tag, wrong signature)
	GO=$(GO) sh scripts/fuzz-selftest.sh

fuzz-list: ## List every fuzz target as "<package dir> <FuzzName>" (run one with sh scripts/fuzz.sh <dir> <name>)
	@GO=$(GO) sh scripts/fuzz.sh --list

cover: ## Print per-package test coverage
	$(GO) test -cover -coverprofile=coverage.out ./...

cover-core: ## Fail if a core package has less than COVER_MIN percent test coverage (default 85)
	$(GO) run ./tools/covercore -min $(COVER_MIN)

cover-library: ## Fail if the public root package has less than COVER_MIN percent coverage (default 85)
	GO=$(GO) COVER_MIN=$(COVER_MIN) sh scripts/cover-library.sh

snapshot: ## Build snapshot archives and SBOMs for 6 targets into bin/release/ (no publish, no signing)
	@command -v $(GORELEASER) >/dev/null 2>&1 || { echo "goreleaser not found; run 'make release-tools'"; exit 2; }
	$(GORELEASER) release --snapshot --clean --skip=publish,sign

workflow-check: ## Lint workflows: actions pinned by SHA, least-privilege permissions, release, post-publish and CI tier script self-tests (plus actionlint if installed)
	$(GO) run ./tools/workflowcheck
	sh scripts/reproducible-build-selftest.sh
	sh scripts/tap-publish-selftest.sh
	sh scripts/tag-signature-selftest.sh
	sh scripts/tool-pins.sh npm && sh scripts/tool-pins.sh twine && sh scripts/tool-pins.sh check-wheel-contents
	sh scripts/tool-pins-selftest.sh
	sh scripts/docker-smoke-selftest.sh
	GO=$(GO) sh scripts/post-publish-install-selftest.sh
	sh scripts/ci-changes-selftest.sh
	sh scripts/nightly-issue-selftest.sh
	@if command -v $(ACTIONLINT) >/dev/null 2>&1; then $(ACTIONLINT); else echo "actionlint skipped: not found (make release-tools)"; fi

release-check: ## goreleaser check, build the 6 binaries twice (digests must match), no-benchmark-tag, then channel-check
	@command -v $(GORELEASER) >/dev/null 2>&1 || { echo "goreleaser not found; run 'make release-tools'"; exit 2; }
	$(GORELEASER) check
	GORELEASER=$(GORELEASER) sh scripts/reproducible-build.sh local
	$(MAKE) no-benchmark-tag
	$(MAKE) channel-check

channel-check: ## Check bin/release/'s Homebrew cask and rendered Scoop manifest against checksums.txt (run make snapshot first)
	$(GO) run ./tools/channelcheck bin/release

go-install-check: ## go install ./cmd/tokenhound and fail if version prints dev, none or unknown
	GO=$(GO) sh scripts/go-install-check.sh

npm-test: ## Run the npm launcher, build and publish tests (skipped when node is absent)
	@if command -v $(NODE) >/dev/null 2>&1; then $(NODE) --test dist/npm/test/*.test.mjs; else echo "npm-test skipped: node not found (Node 18 or later runs dist/npm tests)"; fi

npm-install-test: ## Build, pack and install the npm packages from bin/release/ (run make snapshot first)
	sh scripts/npm-e2e.sh bin/release

pypi-test: ## Run the PyPI wheel builder and launcher tests (skipped when python3 is absent)
	@if command -v $(PYTHON) >/dev/null 2>&1; then $(PYTHON) -m unittest discover dist/pypi/tests; else echo "pypi-test skipped: python3 not found (Python 3.9 or later runs dist/pypi tests)"; fi

pypi-install-test: ## Build, check and install the PyPI wheels from bin/release/ (run make snapshot first; needs uv)
	PYTHON=$(PYTHON) sh scripts/pypi-e2e.sh bin/release

docker-smoke: ## Build the container image from bin/release/ and smoke-test it (run make snapshot first; skipped when Docker is absent)
	@if command -v $(DOCKER) >/dev/null 2>&1 && $(DOCKER) info >/dev/null 2>&1; then DOCKER=$(DOCKER) GO=$(GO) sh scripts/docker-smoke.sh local bin/release; else echo "docker-smoke skipped: Docker not found or its daemon is not running"; fi

tools: ## Install the pinned golangci-lint into GOBIN
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

release-tools: ## Install the pinned goreleaser and actionlint into GOBIN (syft for SBOMs is separate)
	$(GO) install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)
	$(GO) install github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)

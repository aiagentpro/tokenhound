# agent-leak-benchmark. Everything generated goes to build/ (gitignored).
#
#   make corpus SEED=20261113          generate the corpus and ground truth
#   make bench  SEED=20261113          corpus, then run, normalize, fairness, score
#   make test                          unit tests
#   make ci                            lint, unit tests and the TokenHound self-scan
#
# TokenHound is fetched as a Go module at the commit pinned in tools.lock. While
# the repository is private, Go needs GOPRIVATE and git credentials for it.

SEED      ?= 20261113
SCALE     ?= full
# Longest a single container run may take; a full corpus needs well under a minute.
TOOL_TIMEOUT ?= 20m
GOPRIVATE ?= github.com/aiagentpro/*
export GOPRIVATE

BENCH := go run ./cmd/bench

.PHONY: corpus bench run normalize fairness score test e2e lint selfscan ci clean

corpus:
	$(BENCH) corpus --seed $(SEED) --scale $(SCALE)

# One recipe so the steps run in order even under make -j.
bench:
	$(BENCH) corpus --seed $(SEED) --scale $(SCALE)
	$(BENCH) run --tool-timeout $(TOOL_TIMEOUT)
	$(BENCH) normalize
	$(BENCH) fairness --tool-timeout $(TOOL_TIMEOUT)
	$(BENCH) score

run:
	$(BENCH) run --tool-timeout $(TOOL_TIMEOUT)

normalize:
	$(BENCH) normalize

fairness:
	$(BENCH) fairness --tool-timeout $(TOOL_TIMEOUT)

score:
	$(BENCH) score

test:
	go test ./...

# The whole bench on a small corpus through the Go test harness (needs Docker).
e2e:
	BENCH_E2E=1 go test ./cmd/bench -run TestEndToEndSmall -count=1 -v

lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmt needed"; exit 1; }
	go vet ./...

selfscan:
	$(BENCH) selfscan

ci: lint test selfscan

clean:
	rm -rf build

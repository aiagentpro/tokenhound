# The agent leak benchmark (benchmark/ of the tokenhound repository). Run every
# target from this directory (make -C benchmark <target>). Everything generated
# goes to build/ (gitignored).
#
#   make corpus SEED=20261113          generate the corpus and ground truth
#   make bench  SEED=20261113          corpus, then run, normalize, fairness, score
#   make publish                       full bench at the published seed, then write
#                                      results/<date>/summary.json and RESULTS.md
#   make reproduce                     clean regenerate at the newest published
#                                      summary's seed; every number must match it
#   make agent-baseline AGENT=claude-code   (or AGENT=codex) the coding-agent baseline:
#                                      the bench at SEED, then the agent headless in a
#                                      container on the corpus; needs ANTHROPIC_API_KEY
#                                      (or OPENAI_API_KEY) exported, exits 2 without it
#   make publish-baseline AGENT=claude-code  results/<date>/baseline-<agent>.json and RESULTS.md
#   make test                          unit tests
#   make ci                            lint, unit tests and the TokenHound self-scan
#
# TokenHound is built from this checkout: the tree of the tokenhound commit pinned
# in tools.lock (it must be in the history of HEAD) is exported with git archive
# and built from there. No module download and no credentials. A shallow clone
# needs git fetch --unshallow first.

# The seed every published run uses (results/<date>/summary.json).
PUBLISHED_SEED := 20261113
SEED      ?= $(PUBLISHED_SEED)
SCALE     ?= full
# Longest a single container run may take; a full corpus needs well under a minute.
TOOL_TIMEOUT ?= 20m
# Coding-agent baseline caps (recorded in the result).
MAX_TURNS     ?= 60
AGENT_TIMEOUT ?= 30m
# Model override; empty uses the model pinned in tools.lock.
MODEL ?=

BENCH := go run ./cmd/bench

.PHONY: corpus bench run normalize fairness score publish reproduce agent-baseline publish-baseline test e2e lint selfscan ci clean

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

# A full run at the published seed, then the leak-checked results/<date>/summary.json
# and RESULTS.md (nothing is written if the leak check fails). Commit both.
publish:
	$(MAKE) bench SEED=$(PUBLISHED_SEED) SCALE=full
	$(BENCH) publish --seed $(PUBLISHED_SEED)

# From a clean build directory (the same as make clean), regenerate the corpus and
# rerun every tool at the newest published summary's seed and scale, then require
# the corpus hash and every number to equal that summary (exit 1 naming the first
# differing field).
reproduce: clean
	seed=$$($(BENCH) published --field seed) && scale=$$($(BENCH) published --field scale) && \
		$(MAKE) bench SEED=$$seed SCALE=$$scale
	$(BENCH) compare
	@echo "reproduce: coding-agent baselines are skipped (live agent runs are not reproducible; see METHOD.md)"

# The key check runs first and exits 2 before anything is built or started; then
# the bench (the corpus and TokenHound's reference run), then the agent.
agent-baseline:
	@test -n "$(AGENT)" || { echo "set AGENT=claude-code or AGENT=codex"; exit 2; }
	$(BENCH) agent-baseline --agent $(AGENT) --preflight
	$(MAKE) bench SEED=$(SEED) SCALE=$(SCALE)
	$(BENCH) agent-baseline --agent $(AGENT) --max-turns $(MAX_TURNS) --timeout $(AGENT_TIMEOUT) $(if $(MODEL),--model $(MODEL))

publish-baseline:
	@test -n "$(AGENT)" || { echo "set AGENT=claude-code or AGENT=codex"; exit 2; }
	$(BENCH) publish-baseline --agent $(AGENT) --seed $(PUBLISHED_SEED) $(if $(ALLOW_FAILED),--allow-failed)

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

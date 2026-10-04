GO ?= go
export CGO_ENABLED := 0

BDD_TAGS ?= ~@consumer-external

.PHONY: client bench-browser stemmers all install fmt lint spec-check test check build bdd browser differential fuzz cross-build assets release-check verify clean

all: check

install:
	$(GO) mod download

fmt:
	git ls-files --cached --others --exclude-standard '*.go' | xargs -r gofmt -w

lint:
	@test -z "$$(git ls-files --cached --others --exclude-standard '*.go' | xargs -r gofmt -l)" || { echo 'Go files need gofmt'; exit 1; }
	$(GO) vet ./...

spec-check:
	$(GO) run ./cmd/spec-check -root .

test:
	$(GO) test ./...

check: lint spec-check test

# Replace blockers with real suites and assertions, never success stubs.
build differential fuzz cross-build assets release-check:
	@echo 'BLOCKED: $@ is not implemented. Scaffold checks are not search acceptance evidence.' >&2
	@exit 1

# Runs every selected standalone scenario in strict mode. Undefined, pending and
# skipped steps fail. Narrow BDD_TAGS only for focused development runs.
bdd:
	TSURI_BDD_TAGS='$(BDD_TAGS)' $(GO) test -tags bdd -count=1 -v ./tests/bdd

# Runs the browser scenarios in headless Chromium (TSURI-012). Set
# TSURI_CHROME or PLAYWRIGHT_BROWSERS_PATH when Chromium is not on PATH.
BROWSER_TAGS ?= @SC-001,@SC-003,@SC-004,@SC-006,@SC-022
browser:
	TSURI_BDD_TAGS='$(BROWSER_TAGS)' $(GO) test -tags bdd -count=1 -v ./tests/bdd -run TestFeatures

# Maintainer-only: regenerate Snowball stemmers. See internal/stem/README.md.
stemmers:
	@test -n "$(SNOWBALL_SRC)" || { echo 'Set SNOWBALL_SRC to an unpacked, built Snowball v3.0.0 tree' >&2; exit 1; }
	cp $(SNOWBALL_SRC)/go/among.go $(SNOWBALL_SRC)/go/env.go $(SNOWBALL_SRC)/go/util.go internal/stem/snowball/
	for l in english portuguese; do $(SNOWBALL_SRC)/snowball $(SNOWBALL_SRC)/algorithms/$$l.sbl -go -gop $$l -gor gitea.local/rcarmo/tsuri/internal/stem/snowball -o internal/stem/$$l/$$l; done
	gofmt -w internal/stem

# client rebuilds client/dist with TinyGo; commit the result.
client:
	$(GO) run ./cmd/client-build

# bench-browser measures the client in headless Chromium with the profile
# in docs/decisions/browser-benchmark.json, agreed or not.
BENCH_REPORT ?= .artifacts/browser-report.json
bench-browser:
	@mkdir -p $(dir $(BENCH_REPORT))
	TSURI_BENCH_REPORT=$(abspath $(BENCH_REPORT)) $(GO) test -tags bdd -count=1 -timeout 60m -run TestBrowserBenchmark -v ./tests/bdd

verify: check bdd browser differential fuzz cross-build assets release-check

clean:
	@echo 'No generated build output yet; nothing removed.'

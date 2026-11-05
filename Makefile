.DEFAULT_GOAL := all
GO ?= go
export CGO_ENABLED := 0

# Maintainer caches/scratch only; published data and installed browsers persist.
TSURI_INHERITED_TMPDIR := $(if $(filter undefined,$(origin TSURI_INHERITED_TMPDIR)),$(TMPDIR),$(TSURI_INHERITED_TMPDIR))
export TSURI_INHERITED_TMPDIR
TSURI_TMP_ROOT := $(shell sh tools/workpaths.sh '$(CURDIR)')
ifeq ($(strip $(TSURI_TMP_ROOT)),)
$(error Unable to resolve Tsuri temporary root)
endif
export TSURI_TMP_ROOT
export TMPDIR := $(TSURI_TMP_ROOT)/tests
export GOTMPDIR := $(TSURI_TMP_ROOT)/build
export GOCACHE := $(TSURI_TMP_ROOT)/cache/go-build
export GOMODCACHE := $(TSURI_TMP_ROOT)/cache/go-mod
export XDG_CACHE_HOME := $(TSURI_TMP_ROOT)/cache/xdg
export TINYGOCACHE := $(TSURI_TMP_ROOT)/cache/tinygo
export TMP := $(TMPDIR)
export TEMP := $(TMPDIR)
export BUN_INSTALL_CACHE_DIR := $(TSURI_TMP_ROOT)/cache/bun
export TSURI_BUILD_DIR := $(TSURI_TMP_ROOT)/build
PLAYWRIGHT_BROWSERS_PATH ?= $(if $(wildcard /workspace/bin/pw-browsers),/workspace/bin/pw-browsers,$(TSURI_TMP_ROOT)/cache/playwright)
export PLAYWRIGHT_BROWSERS_PATH

.PHONY: temp-dirs cache-policy cache-policy-test harness-cleanup-test assertion-driver-test capture-input-test
HARNESS := bash tools/run-harness.sh
PROFILE_HARNESS := TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) profile build
temp-dirs:
	@mkdir -p $(TMPDIR) $(GOCACHE) $(GOMODCACHE) $(XDG_CACHE_HOME) $(TINYGOCACHE) $(BUN_INSTALL_CACHE_DIR) $(TSURI_BUILD_DIR) $(TSURI_TMP_ROOT)/logs $(TSURI_TMP_ROOT)/runs

cache-policy-test: | temp-dirs
	@sh tools/workpaths_test.sh '$(TSURI_TMP_ROOT)/tests/workpaths'

harness-cleanup-test: | temp-dirs
	@bash tools/run-harness_test.sh

assertion-driver-test: | temp-dirs
	$(HARNESS) assertion-drivers tests bun test tools/assertion-witness.test.ts tools/assertion-map.test.ts tools/gate-execution.test.ts

CAPTURE_TEST ?= .
capture-input-test: | temp-dirs
	$(HARNESS) capture-inputs tests bun test tools/capture-release.test.ts -t '$(CAPTURE_TEST)'

cache-policy: | temp-dirs
	@printf '%s\n' "TMPDIR=$$TMPDIR" "XDG_CACHE_HOME=$$XDG_CACHE_HOME" "TINYGOCACHE=$$TINYGOCACHE" "BUN_INSTALL_CACHE_DIR=$$BUN_INSTALL_CACHE_DIR" "TSURI_BUILD_DIR=$$TSURI_BUILD_DIR" "PLAYWRIGHT_BROWSERS_PATH=$$PLAYWRIGHT_BROWSERS_PATH"
	@$(GO) env GOCACHE GOMODCACHE GOTMPDIR

install lint spec-check test test-focused profile-frequent profile-validation profile-reactor worker-test bdd verify client client-force browser jspi-lifecycle jspi-parity bench-browser: | temp-dirs

BDD_TAGS ?= ~@consumer-external

.PHONY: client bench-browser stemmers all install fmt lint spec-check test test-focused profile-reactor worker-test check build bdd browser differential fuzz cross-build assets release-check verify clean

all: check

install:
	$(GO) mod download

fmt:
	git ls-files --cached --others --exclude-standard '*.go' | xargs -r gofmt -w

lint:
	@test -z "$$(git ls-files --cached --others --exclude-standard '*.go' | xargs -r gofmt -l)" || { echo 'Go files need gofmt'; exit 1; }
	$(HARNESS) native build $(GO) vet ./...

# Native uniform 10k frequent-term diagnostic; setup is excluded from timers.
# CPU/allocation profiles include fixture construction; inspect operation stacks.
.PHONY: profile-frequent
profile-frequent:
	@mkdir -p $(TSURI_TMP_ROOT)/build/profiles/frequent
	$(PROFILE_HARNESS) bash -c 'exec "$$@" -o "$$TSURI_SCRATCH_DIR/profile.test"' sh $(GO) test ./internal/browsercore -run '^TestFrequentQueryOwnership$$' -bench '^BenchmarkFrequentQuery$$' -benchtime=5x -count=3 -benchmem -cpuprofile=$(TSURI_TMP_ROOT)/build/profiles/frequent/cpu.pprof -memprofile=$(TSURI_TMP_ROOT)/build/profiles/frequent/alloc.pprof -timeout 20m -v

spec-check:
	$(HARNESS) native build $(GO) run ./cmd/spec-check -root .

# Record-tree durability tests perform thousands of fsyncs on local storage.
TEST_TIMEOUT ?= 30m

test:
	$(HARNESS) native build $(GO) test -timeout '$(TEST_TIMEOUT)' ./...

# Focused iteration does not replace test, bdd or verify.
TEST_PKGS ?= ./build ./publish ./search
TEST_RUN ?= .
test-focused:
	$(HARNESS) native build $(GO) test $(TEST_PKGS) -count=1 -timeout '$(TEST_TIMEOUT)' -run '$(TEST_RUN)'

# Source component tests use Chromium without a WASM rebuild or corpus publish.
# Profiles cover setup too; benchmark timers exclude fixture construction.
# Remove raw captures after analysis; retain commands and measured findings.
profile-reactor:
	@mkdir -p $(TSURI_TMP_ROOT)/build/profiles/reactor
	$(PROFILE_HARNESS) bash -c 'exec "$$@" -o "$$TSURI_SCRATCH_DIR/profile.test"' sh $(GO) test ./internal/browsercore -run '^$$' -bench '^BenchmarkReactor' -benchtime=200ms -count=3 -benchmem -cpuprofile=$(TSURI_TMP_ROOT)/build/profiles/reactor/cpu.pprof -memprofile=$(TSURI_TMP_ROOT)/build/profiles/reactor/alloc.pprof

# Real-WASM adapter smoke check; full browser scenarios remain separate.
browser-runtime-check:
	$(HARNESS) browser-runtime tests bun tools/browser-runtime-check.ts

worker-test:
	$(HARNESS) bdd tests $(GO) test -tags bdd ./tests/bdd -count=1 -timeout 3m -run '^TestWorkerLifecycle$$' -v

check: lint spec-check assertion-driver-test capture-input-test test

# Replace blockers with real suites and assertions, never success stubs.
FUZZ_TIME ?= 10s
fuzz:
	$(HARNESS) fuzz-format tests $(GO) test ./format -json=false -run '^$$' -fuzz '^FuzzDecodeRecord$$' -fuzztime='$(FUZZ_TIME)' -parallel=2
	$(HARNESS) fuzz-analysis tests $(GO) test ./analysis -json=false -run '^$$' -fuzz '^FuzzAnalyseText$$' -fuzztime='$(FUZZ_TIME)' -parallel=2

# tools/gate-execution.ts requires TestQueryRankingOracle,
# TestFieldMatchingAnalysedLanguages, TestFieldMatchingPhrases,
# TestFieldMatchingIsolatedFields, TestSelectionSorts and TestObjectIndependentCodecGoldens;
# browser tests are TestMultiEngineSearch, TestMultiEngineFieldSearch and TestMultiEngineReviewed.
differential:
	GO=$(GO) $(HARNESS) differential-native build bun tools/gate-execution.ts differential-native
	GO=$(GO) $(HARNESS) differential-browser tests bun tools/gate-execution.ts differential-browser

cross-build:
	GO=$(GO) $(HARNESS) cross-build build bash tools/cross-build.sh

assets:
	GO=$(GO) $(HARNESS) assets tests bun tools/gate-execution.ts assets

build: | temp-dirs
	TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) cli-build build $(GO) build -trimpath -o '$(TSURI_BUILD_DIR)/tsuri' ./cmd/tsuri

# Runs every selected standalone scenario in strict mode. Undefined, pending and
# skipped steps fail. Narrow BDD_TAGS only for focused development runs.
bdd:
	TSURI_BDD_TAGS='$(BDD_TAGS)' $(HARNESS) bdd tests $(GO) test -tags bdd -count=1 -v ./tests/bdd

# Diagnostic compiler comparison; never replaces client/dist or ratifies budgets.
TINYGO ?= tinygo
WASM_OPT ?= wasm-opt
TOOLCHAIN_BUILD ?= $(TSURI_TMP_ROOT)/build/tinygo
TOOLCHAIN_REPORT ?= $(TSURI_TMP_ROOT)/logs/tinygo-benchmark.json
.PHONY: wasm-toolchain-build wasm-toolchain-fixture wasm-toolchain-benchmark
wasm-toolchain-build: | temp-dirs
	@mkdir -p $(TOOLCHAIN_BUILD)
	$(HARNESS) native build env GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 $(GO) build -trimpath -buildmode=c-shared '-ldflags=-s -w' -tags=tsurireactorheap -o $(TOOLCHAIN_BUILD)/go-diag.wasm ./client/go-core
	$(HARNESS) native build $(TINYGO) build -target=wasip1 -buildmode=c-shared -scheduler=none -opt=2 -no-debug -tags=tsurireactorheap -o $(TOOLCHAIN_BUILD)/tinygo-o2-diag.wasm ./client/go-core
	$(HARNESS) native build $(TINYGO) build -target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -no-debug -tags=tsurireactorheap -o $(TOOLCHAIN_BUILD)/tinygo-oz-diag.wasm ./client/go-core
	$(HARNESS) native build $(WASM_OPT) -O3 --converge $(TOOLCHAIN_BUILD)/tinygo-o2-diag.wasm -o $(TOOLCHAIN_BUILD)/tinygo-o2-opt-diag.wasm

wasm-toolchain-fixture: | temp-dirs
	TSURI_TOOLCHAIN_FIXTURE=$(TOOLCHAIN_BUILD)/fixture.json TSURI_TOOLCHAIN_BUILD=$(TOOLCHAIN_BUILD) $(HARNESS) native build $(GO) test -tags bdd ./tests/bdd -count=1 -timeout 10m -run '^TestWASMToolchainFixture$$' -v

wasm-toolchain-benchmark: | temp-dirs
	$(HARNESS) browser build bun tools/wasm-toolchain-benchmark.ts $(TOOLCHAIN_BUILD)/fixture.json $(TOOLCHAIN_REPORT)

# Runs the browser scenarios in headless Chromium (TSURI-012). Set
# TSURI_CHROME or PLAYWRIGHT_BROWSERS_PATH when Chromium is not on PATH.
BROWSER_TAGS ?= @SC-001,@SC-003,@SC-004,@SC-006,@SC-022
browser:
	TSURI_BDD_TAGS='$(BROWSER_TAGS)' $(HARNESS) bdd tests $(GO) test -tags bdd -count=1 -v ./tests/bdd -run TestFeatures

# Focused browser contracts and three-engine checks. Complete BDD remains separate.
CLIENT_BROWSER_FILES := $(addprefix tests/bdd/,browser_test.go browser_steps_test.go layout_site_test.go multiengine_test.go analysis_steps_test.go extraction_world_test.go candidate_client_test.go temp_test.go worker_queue_test.go worker_lifecycle_test.go reactor_stub_test.go browser_expiry_test.go hot_browser_steps_test.go client_scenarios_test.go)
.PHONY: client-browser-check
client-browser-check: | temp-dirs
	$(HARNESS) bdd tests $(GO) test -tags=bdd,clientcheck -count=1 -timeout '$(TEST_TIMEOUT)' -v $(CLIENT_BROWSER_FILES) -run '^Test(ClientScenarios|MultiEngine(Search|FieldSearch|Reviewed)|BrowserSnapshotExpiryAfterCollection|WorkerLifecycle)$$'

# Diagnostic only: explicit candidate sources/assets, never normal release evidence.
.PHONY: jspi-lifecycle jspi-parity
jspi-lifecycle:
	@test -n "$(TSURI_TEST_WORKER_PATH)" || { echo 'Set TSURI_TEST_WORKER_PATH to the absolute candidate worker'; exit 1; }
	TSURI_TEST_WORKER_PATH='$(TSURI_TEST_WORKER_PATH)' $(HARNESS) bdd tests $(GO) test -tags 'bdd jspi' -count=1 -v ./tests/bdd -run '^TestSuspendableWorker$$'

jspi-parity:
	@test -n "$(TSURI_TEST_CLIENT_DIR)" || { echo 'Set TSURI_TEST_CLIENT_DIR to the absolute diagnostic asset directory'; exit 1; }
	TSURI_TEST_CLIENT_DIR='$(TSURI_TEST_CLIENT_DIR)' TSURI_BDD_TAGS='$(BROWSER_TAGS)' $(HARNESS) bdd tests $(GO) test -tags 'bdd jspi' -count=1 -v ./tests/bdd -run '^TestFeatures$$'

# Maintainer-only: regenerate Snowball stemmers. See internal/stem/README.md.
stemmers:
	@test -n "$(SNOWBALL_SRC)" || { echo 'Set SNOWBALL_SRC to an unpacked, built Snowball v3.0.0 tree' >&2; exit 1; }
	cp $(SNOWBALL_SRC)/go/among.go $(SNOWBALL_SRC)/go/env.go $(SNOWBALL_SRC)/go/util.go internal/stem/snowball/
	for l in english portuguese; do $(SNOWBALL_SRC)/snowball $(SNOWBALL_SRC)/algorithms/$$l.sbl -go -gop $$l -gor gitea.local/rcarmo/tsuri/internal/stem/snowball -o internal/stem/$$l/$$l; done
	gofmt -w internal/stem

# client rebuilds client/dist with pinned TinyGo/Binaryen and source provenance.
client:
	TINYGO='$(TINYGO)' WASM_OPT='$(WASM_OPT)' TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) client build $(GO) run ./cmd/client-build

# bench-browser measures the client in headless Chromium with the profile
# in docs/decisions/browser-benchmark.json, agreed or not.
BENCH_REPORT ?= $(TSURI_TMP_ROOT)/runs/browser-report.json
bench-browser:
	@mkdir -p $(dir $(BENCH_REPORT))
	TSURI_HARNESS_EXCLUSIVE=1 TSURI_BENCH_REPORT=$(abspath $(BENCH_REPORT)) $(HARNESS) benchmark tests $(GO) test -tags bdd -count=1 -timeout 60m -run TestBrowserBenchmark -v ./tests/bdd

.PHONY: refcorpus-tools refcorpus-measure
PAGES ?= 1000
METRICS_REPORT ?= $(TSURI_TMP_ROOT)/runs/refcorpus-report.json
REFCORPUS_OPS ?= body:1,body:10,body:100,meta:1,tag:1,add:1,remove:1,noop:1
REFCORPUS_FLAGS ?=
refcorpus-tools: | temp-dirs
	TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) refcorpus-build build $(GO) build -o '$(TSURI_BUILD_DIR)/refcorpus' ./cmd/refcorpus
	TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) refcorpus-build build $(GO) build -o '$(TSURI_BUILD_DIR)/tsuri-measure' ./cmd/tsuri

refcorpus-measure: refcorpus-tools
	@work=$$(mktemp -d '$(TSURI_TMP_ROOT)/runs/refcorpus.XXXXXX'); \
	TSURI_HARNESS_EXCLUSIVE=1 $(HARNESS) refcorpus tests '$(TSURI_BUILD_DIR)/refcorpus' measure \
	  --tsuri '$(TSURI_BUILD_DIR)/tsuri-measure' --pages '$(PAGES)' --work "$$work" \
	  --ops '$(REFCORPUS_OPS)' --report '$(METRICS_REPORT)' $(REFCORPUS_FLAGS)

RELEASE_REPORT ?= tests/release-report.json
release-check: | temp-dirs
	$(HARNESS) native build $(GO) run ./cmd/release-check -root . -report '$(RELEASE_REPORT)'

verify: check bdd browser differential fuzz cross-build assets release-check

clean:
	@echo 'No generated build output yet; nothing removed.'

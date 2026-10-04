GO ?= go
export CGO_ENABLED := 0

BDD_TAGS ?= ~@consumer-external

.PHONY: all install fmt lint spec-check test check build bdd browser differential fuzz cross-build assets release-check verify clean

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
build browser differential fuzz cross-build assets release-check:
	@echo 'BLOCKED: $@ is not implemented. Scaffold checks are not search acceptance evidence.' >&2
	@exit 1

# Runs every selected standalone scenario in strict mode. Undefined, pending and
# skipped steps fail. Narrow BDD_TAGS only for focused development runs.
bdd:
	TSURI_BDD_TAGS='$(BDD_TAGS)' $(GO) test -tags bdd -count=1 -v ./tests/bdd

verify: check bdd browser differential fuzz cross-build assets release-check

clean:
	@echo 'No generated build output yet; nothing removed.'

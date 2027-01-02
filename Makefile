# Use released dependencies even when a developer has a local go.work.
export GOWORK := off
export GOFLAGS := -mod=readonly

AFFECTED ?= go run ./cmd/affected
SUBMODULES := tui examples/chordharp examples/customcomponent

.PHONY: test test-core test-race test-all test-submodules lint repo-lint coverage

test:
	$(AFFECTED) -- go test -short

# CI runs the CLI, extensions, browser simulation and tree checks separately.
test-core:
	COVER_SCOPE=core $(AFFECTED) -exclude 'gofastr-native/(cmd/gofastr-native$$|extension(/|$$)|internal/simtest$$|internal/repocheck$$)' -- scripts/coverage-floors.sh

test-race:
	$(AFFECTED) -match 'gofastr-native/(behavior$$|nativeui$$|render/nativeframe$$|mobilehost$$|extension/rtc/files$$|examples/devicefeatures/featuresnative$$|device/audio(/|$$))' -- go test -race -count=1 -timeout=10m

coverage:
	scripts/coverage-floors.sh

repo-lint:
	go test -count=1 ./internal/repocheck

lint: repo-lint
	@set -e; files=$$(gofmt -l .); test -z "$$files" || { printf "%s\n" "$$files"; exit 1; }
	go vet ./...
	@set -e; for mod in $(SUBMODULES); do (cd "$$mod" && go vet ./...); done

test-submodules:
	@set -e; for mod in $(SUBMODULES); do (cd "$$mod" && go test -count=1 ./...); done

test-all: test-submodules
	go test -count=1 -timeout=12m ./...
	node --test render/webview/*.test.cjs

.PHONY: security mod-verify vulncheck secret-scan
security: mod-verify secret-scan vulncheck

mod-verify:
	@set -e; for mod in . $(SUBMODULES); do (cd "$$mod" && go mod download && go mod verify); done

secret-scan:
	go test -count=1 -run '^TestTreeIsClean$$' ./internal/repocheck

vulncheck:
	@set -e; for mod in . $(SUBMODULES); do (cd "$$mod" && govulncheck ./...); done

.PHONY: quality dupl gocognit scannererr test-reads-audit
quality: dupl gocognit scannererr

scannererr:
	@set -eu; \
	if [ -n "$${VETTOOL:-}" ] && [ -x "$${VETTOOL}" ]; then \
		go vet -vettool="$${VETTOOL}" -scannererr ./...; \
	else \
		dir=$$(mktemp -d); trap 'rm -rf "$$dir"' EXIT; \
		go build -o "$$dir/vettool" github.com/DonaldMurillo/gofastr/cmd/vettool; \
		go vet -vettool="$$dir/vettool" -scannererr ./...; \
	fi

dupl gocognit:
	python3 scripts/quality.py $@

test-reads-audit:
	scripts/test-reads-audit.sh

.PHONY: bench-smoke fuzz mutate upgrade-fixtures
bench-smoke:
	go test -run '^$$' -bench . -benchtime=1x ./nativeui ./render/nativeframe ./examples/logexplorer
	cd tui && go test -run '^$$' -bench . -benchtime=1x ./cell ./uni
	cd examples/customcomponent && go test -run '^$$' -bench . -benchtime=1x ./chart

FUZZTIME ?= 15s
fuzz:
	go test ./nativeui -run '^$$' -fuzz '^FuzzViewPatchRoundTrip$$' -fuzztime=$(FUZZTIME)
	go test ./cmd/mergegate -run '^$$' -fuzz '^FuzzParseShell$$' -fuzztime=$(FUZZTIME)
	go test ./extension/blockeditor -run '^$$' -fuzz '^FuzzMarkdownKeepsText$$' -fuzztime=$(FUZZTIME)
	cd tui && go test ./input -run '^$$' -fuzz '^FuzzDecoder$$' -fuzztime=$(FUZZTIME)
	cd tui && go test ./uni -run '^$$' -fuzz '^FuzzUnits$$' -fuzztime=$(FUZZTIME)

mutate:
	python3 scripts/mutate.py

upgrade-fixtures:
	scripts/upgrade-fixtures.sh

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
	$(AFFECTED) -exclude 'gofastr-native/(cmd/gofastr-native$$|extension(/|$$)|internal/simtest$$|internal/repocheck$$)' -- scripts/coverage-floors.sh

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

.PHONY: quality dupl gocognit test-reads-audit
quality: dupl gocognit

dupl gocognit:
	python3 scripts/quality.py $@

test-reads-audit:
	scripts/test-reads-audit.sh

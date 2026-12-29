SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := build
MAKEFLAGS += --no-builtin-rules

VERSION ?= $(shell (git describe --tags --always --dirty 2>/dev/null || echo dev) | sed 's/^v//')
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
GO_LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)
GO_BUILD := CGO_ENABLED=0 go build -trimpath -tags nomsgpack -ldflags '$(GO_LDFLAGS)'

SQLC := go tool -modfile=tools/sqlc/go.mod sqlc
DEADCODE := go tool -modfile=tools/deadcode/go.mod deadcode
GOLANGCI_LINT := go tool -modfile=tools/golangci-lint/go.mod golangci-lint
GO_TEST_RACE ?= -race
GO_TEST_FLAGS := $(GO_TEST_RACE) -timeout 12m $(if $(COVER),-coverprofile=coverage.out -covermode=atomic)
GO_TEST_PKGS ?= ./...
WEB_TEST_FLAGS := $(if $(COVER),--coverage)

.PHONY: build server cli harness harness-deps web web-deps ee ee-web ee-web-deps release-assets generate test test-go test-ee test-ee-go test-ee-web test-web test-harness test-scripts test-benchmarks lint lint-go lint-web lint-web-types lint-web-eslint lint-web-knip lint-web-doctor lint-web-format lint-harness lint-ee lint-ee-go lint-ee-web lint-deploy ci audit demo demo-build demo-search demo-code demo-down demo-reset demo-check demo-fault demo-fault-reset helm-kind helm-kind-down replicas-up replicas-down replicas-check loadtest bench e2e e2e-warm e2e-up e2e-browser e2e-all golden mutate tidy-check panel-check generate-check quick clean

build: web
	$(MAKE) server cli harness

server:
	$(GO_BUILD) -o bin/observebase-server ./cmd/observebase-server

cli:
	$(GO_BUILD) -o bin/observebase ./cmd/observebase

web-deps:
	cd web && bun install --frozen-lockfile

harness-deps:
	cd harness && bun install --frozen-lockfile

harness: harness-deps
	cd harness && bun build --compile --minify --define HARNESS_VERSION='"$(VERSION)"' src/main.ts --outfile ../bin/observebase-harness

web: web-deps
	cd web && bun run build
	cd web && bun run size:check

ee-web-deps: web-deps
	ln -sfn ../../web/node_modules ee/web/node_modules

ee-web: ee-web-deps
	cd web && bun scripts/build-panel-app.mjs
	cd ee/web && bun run build

ee: ee-web
	cd ee && $(GO_BUILD) -o ../bin/observebase-ee ./cmd/observebase-ee

release-assets: web ee-web harness-deps third-party-licenses
	cd harness && for target in amd64:x64 arm64:arm64; do \
		bun build --compile --minify --target="bun-linux-$${target#*:}" --define HARNESS_VERSION='"$(VERSION)"' \
			src/main.ts --outfile "../bin/release/linux_$${target%:*}/observebase-harness"; \
	done

generate: web-deps
	$(SQLC) generate
	go test ./internal/surface ./internal/agent/tools ./internal/config -run ReferenceIsCurrent -update
	cd web && bun run spec:generate
	cd web && bun run api:generate

test: test-go test-ee test-web test-harness test-scripts test-benchmarks

test-go:
	go test $(GO_TEST_FLAGS) $(GO_TEST_PKGS)
	$(if $(COVER),go tool cover -func=coverage.out | tail -1)
	$(if $(COVER),scripts/coverage-floor.sh coverage.out)

test-ee:
	@if [ -f ee/go.mod ]; then $(MAKE) test-ee-go test-ee-web; fi

test-ee-go:
	cd ee && go test $(GO_TEST_FLAGS) ./...
	$(if $(COVER),scripts/coverage-floor.sh ee/coverage.out ee/coverage-floors.tsv)

test-ee-web: ee-web-deps
	cd ee/web && bun run test

test-web: web-deps
	cd web && bun run test $(WEB_TEST_FLAGS)

test-harness: harness-deps
	cd harness && bun run test $(if $(COVER),--coverage)

test-scripts:
	@set -e; for test in scripts/*-test.sh; do bash "$$test"; done

test-benchmarks:
	uv run --locked --project benchmarks pytest benchmarks/tests
	uv run --locked --project benchmarks/orca pytest benchmarks/orca/tests

lint: lint-go lint-ee lint-web lint-harness lint-deploy

lint-go:
	$(GOLANGCI_LINT) config verify
	$(GOLANGCI_LINT) fmt --diff $$(git ls-files '*.go' ':!ee' | cut -d/ -f1 | sort -u)
	$(GOLANGCI_LINT) run ./...
	$(SQLC) diff
	found=$$($(DEADCODE) -test ./...); [ -z "$$found" ] || { echo "$$found"; exit 1; }

lint-web: lint-web-types lint-web-eslint lint-web-knip lint-web-doctor lint-web-format

lint-web-types: web-deps
	cd web && bun run typecheck
	cd web && bun run spec:check
	cd web && bun run api:check

lint-web-eslint: web-deps
	cd web && bun run lint

lint-web-knip: web-deps
	cd web && bun run knip

lint-web-doctor: web-deps
	cd web && bun run doctor

lint-web-format: web-deps
	cd web && bun run format:check

lint-harness: harness-deps
	cd harness && bun run typecheck
	cd harness && bun run lint
	cd harness && bun run format:check

lint-ee:
	@if [ -f ee/go.mod ]; then $(MAKE) lint-ee-go lint-ee-web; fi

lint-ee-go:
	cd ee && go mod tidy -diff
	cd ee && go tool -modfile=$(CURDIR)/tools/golangci-lint/go.mod golangci-lint fmt --diff
	cd ee && go tool -modfile=$(CURDIR)/tools/golangci-lint/go.mod golangci-lint run ./...
	cd ee && found=$$(go tool -modfile=$(CURDIR)/tools/deadcode/go.mod deadcode -test ./...); [ -z "$$found" ] || { echo "$$found"; exit 1; }

lint-ee-web: ee-web-deps
	cd ee/web && bun run typecheck
	cd ee/web && bun run lint
	cd ee/web && bun run format:check

lint-deploy:
	scripts/helm-check.sh

MUTATE_PKGS ?= ./pkg/spec
mutate:
	@set -e; tree=$$(mktemp -d); trap 'rm -rf "$$tree"' EXIT; \
	git ls-files -z --cached --others --exclude-standard | tar --null --ignore-failed-read -T - -cf - 2>/dev/null | tar -xf - -C "$$tree"; \
	cd "$$tree"; for pkg in $(MUTATE_PKGS); do \
		echo "== $$pkg"; \
		go tool -modfile=tools/gremlins/go.mod gremlins unleash --workers 4 --timeout-coefficient 20 "$$pkg" | grep -E '^(Killed|Lived|Not covered|Timed out|Not viable|Test efficacy|Mutator coverage)'; \
	done

golden:
	go test ./pkg/grafana -run 'TestCorpusGoldens|TestOptionMapIsCurrent' -update

tidy-check:
	go mod tidy -diff

panel-check:
	OBSERVEBASE_REQUIRE_BUILT_PANEL=1 go test -short -count=1 -run TestTheEmbeddedPanelIsTheBuiltOne ./internal/server/mcp

generate-check:
	scripts/unchanged-by.sh $(MAKE) generate

quick:
	scripts/quick-check.sh

ci:
	$(MAKE) COVER=1 lint test tidy-check audit
	$(MAKE) build
	$(MAKE) panel-check
	$(MAKE) generate-check

.PHONY: third-party-licenses
third-party-licenses: web-deps harness-deps
	go run ./tools/thirdparty -out bin

audit: third-party-licenses
	go tool -modfile=tools/govulncheck/go.mod govulncheck ./...
	@if [ -f ee/go.mod ]; then cd ee && go tool -modfile=$(CURDIR)/tools/govulncheck/go.mod govulncheck ./...; fi
	cd web && bun audit --prod
	cd web && bun audit --audit-level=high
	cd harness && bun audit --prod
	cd harness && bun audit --audit-level=high

demo:
	scripts/astronomy.sh up --published

demo-build:
	VERSION=$(VERSION) COMMIT=$(COMMIT) scripts/astronomy.sh up

demo-search:
	VERSION=$(VERSION) COMMIT=$(COMMIT) scripts/astronomy.sh up --search

demo-code:
	VERSION=$(VERSION) COMMIT=$(COMMIT) scripts/astronomy.sh up --code

demo-down:
	scripts/astronomy.sh down

demo-reset:
	scripts/astronomy.sh down --volumes

demo-check:
	scripts/astronomy.sh check

demo-fault:
	scripts/astronomy.sh flag $(FLAG) $(VARIANT)

demo-fault-reset:
	scripts/astronomy.sh flag-reset

helm-kind:
	scripts/helm-kind.sh up
	scripts/helm-kind.sh check

helm-kind-down:
	scripts/helm-kind.sh down

replicas-up:
	scripts/replicas.sh up

replicas-down:
	scripts/replicas.sh down

replicas-check:
	scripts/replicas.sh down
	scripts/replicas.sh up
	scripts/replicas.sh check

loadtest:
	scripts/replicas.sh down
	scripts/replicas.sh up
	scripts/replicas.sh stop 2
	@failed=0; set -e; \
	scripts/replicas.sh load servers1-workers8 || failed=1; \
	scripts/replicas.sh start 2; \
	scripts/replicas.sh load servers2-workers8 || failed=1; \
	scripts/replicas.sh workers 2; \
	scripts/replicas.sh load --only agent servers2-workers2 || failed=1; \
	scripts/replicas.sh workers 16; \
	scripts/replicas.sh load --only agent servers2-workers16 || failed=1; \
	exit $$failed

bench:
	scripts/bench.sh

e2e:
	scripts/e2e.sh

e2e-warm:
	scripts/e2e.sh warm

e2e-up:
	scripts/e2e.sh up

e2e-browser: web-deps
	scripts/e2e.sh browser

e2e-all:
	scripts/e2e.sh
	$(MAKE) e2e-browser

clean:
	rm -rf bin web/dist web/dist-panel web/playwright-report web/test-results web/coverage coverage.out
	find internal/server/webdist -mindepth 1 ! -name .gitkeep -delete
	find internal/server/mcp/panelapp -mindepth 1 ! -name .gitkeep -delete

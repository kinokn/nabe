.DEFAULT_GOAL := help

GO ?= go
GOOS ?= linux
GOARCH ?= amd64
VERSION ?= dev
export GO GOOS GOARCH VERSION
export TMPDIR := $(CURDIR)/.tmp/tooling
export TMP := $(TMPDIR)
export TEMP := $(TMPDIR)

.PHONY: help deps dev fmt lint test coverage race check build package package-offline smoke-test release preview clean tooling

help:
	@printf '%s\n' \
	  'make deps         Check the compatibility of local development tools' \
	  'make dev          Build, prepare .dev/, and start the TUI' \
	  'make fmt          Format Go source files' \
	  'make lint         Check Go formatting and run go vet' \
	  'make test         Run Go tests' \
	  'make coverage     Run tests and write build/coverage.out' \
	  'make race         Run tests with the race detector (requires CGO and a C compiler)' \
	  'make check        Run lint, tests, coverage, and race detection' \
	  'make build        Build the binary in build/bin/' \
	  'make package      Assemble a lightweight package in build/package/nabe/' \
	  'make package-offline   Assemble a personal offline archive in build/offline/' \
	  'make smoke-test   Check a portable package in isolation' \
	  'make release VERSION=0.1.0   Build and verify the archive for Git tag v0.1.0' \
	  'make preview VERSION=0.1.0   Build a local preview archive in dist/preview/' \
	  'make clean        Remove build/ intermediates'

tooling:
	@mkdir -p -- "$(TMPDIR)"

deps: build
	@bash scripts/deps.sh

dev: build
	@bash scripts/dev.sh $(ARGS)

fmt: tooling
	gofmt -w cmd configs internal third_party

lint: tooling
	@files=$$(gofmt -l cmd configs internal third_party) && \
	  { [ -z "$$files" ] || { printf 'Run make fmt for:\n%s\n' "$$files" >&2; exit 1; }; }
	@for script in scripts/*.sh; do bash -n "$$script" || exit; done
	@files=$$(git -c core.quotePath=false ls-files -ci --exclude-standard) && \
	  { [ -z "$$files" ] || { printf 'Ignored files in Git:\n%s\n' "$$files" >&2; exit 1; }; }
	CGO_ENABLED=0 GOOS= GOARCH= "$(GO)" vet ./...

test: tooling
	CGO_ENABLED=0 GOOS= GOARCH= "$(GO)" test ./...

coverage: tooling
	@mkdir -p -- build
	CGO_ENABLED=0 GOOS= GOARCH= "$(GO)" test -coverprofile=build/coverage.out ./...
	@"$(GO)" tool cover -func=build/coverage.out > build/coverage.txt
	@tail -n 1 build/coverage.txt

race: tooling
	CGO_ENABLED=1 GOOS= GOARCH= "$(GO)" test -race ./...

check: lint coverage race

build: tooling
	@bash scripts/build.sh

package: build
	@bash scripts/package.sh package

package-offline: deps
	@bash scripts/package.sh offline

smoke-test: package
	@bash scripts/package.sh smoke-test

release: tooling
	@bash scripts/build.sh validate-release
	+$(MAKE) check
	+$(MAKE) build
	@bash scripts/package.sh release

preview: tooling
	@bash scripts/build.sh validate-preview
	+$(MAKE) check
	+$(MAKE) build
	@bash scripts/package.sh preview

clean:
	@bash scripts/package.sh clean

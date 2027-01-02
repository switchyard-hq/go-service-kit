# go-service-kit developer commands. `make help` lists them.
# Needs a POSIX shell: on Windows, Git Bash or WSL.

SHELL := sh
GO    ?= go
COMMA := ,

# ---- Settings: override on the command line, e.g. make test RACE=-race ------

# Lowest total test coverage allowed, in percent.
COVER_MIN ?= 90
# Set to -race to run tests with the race detector (needs cgo and a C compiler).
RACE ?=
# Packages with integration tests (//go:build integration).
INTEGRATION_PKGS = $(sort $(dir $(shell grep -rl --include='*_test.go' '^//go:build integration' .)))

.PHONY: help all fmt tidy lint test test-integration cover clean

# ---- Everyday ---------------------------------------------------------------

help: ## List the targets.
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | sed 's/:.*## /\t/'

all: clean tidy lint test test-integration cover ## Everything a PR needs (needs Docker).

# ---- Code -------------------------------------------------------------------

fmt: ## Format the code.
	golangci-lint fmt

tidy: ## Tidy go.mod and go.sum.
	$(GO) mod tidy

lint: ## Run every linter, test files included.
	golangci-lint run --build-tags=integration

# ---- Tests ------------------------------------------------------------------

test: ## Unit tests; coverage data in coverage/unit.
	@rm -rf coverage/unit && mkdir -p coverage/unit
	$(GO) test $(RACE) -cover -coverpkg=./... ./... -args -test.gocoverdir="$(CURDIR)/coverage/unit"

test-integration: ## Integration tests (needs Docker); coverage data in coverage/integration.
	@rm -rf coverage/integration && mkdir -p coverage/integration
	$(GO) test $(RACE) -tags=integration -cover -coverpkg=./... $(INTEGRATION_PKGS) -args -test.gocoverdir="$(CURDIR)/coverage/integration"

cover: ## Merge the unit and integration coverage data; fail under COVER_MIN percent.
	$(GO) tool covdata textfmt -o coverage/coverage.out \
		-i=coverage/unit$(if $(wildcard coverage/integration/*),$(COMMA)coverage/integration)
	@$(GO) tool cover -func=coverage/coverage.out | tail -n 1 | awk -v min=$(COVER_MIN) \
		'{ total = $$NF + 0; print "coverage " total "% (minimum " min "%)"; exit total < min }'

clean: ## Remove coverage output.
	rm -rf coverage

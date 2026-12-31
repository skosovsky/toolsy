export GOWORK := off
export PATH := $(CURDIR)/.tools/bin:$(CURDIR)/.tools/go/bin:$(PATH)
.DEFAULT_GOAL := test
MANIFESTS := $(shell find . -type d \( -name '.*' ! -name '.' -o -name vendor \) -prune -o -type f -name go.mod -print || echo DISCOVERY_FAILED)
ifneq ($(filter DISCOVERY_FAILED,$(MANIFESTS)),)
$(error module discovery failed)
endif
ifeq ($(filter ./go.mod,$(MANIFESTS)),)
$(error module discovery missed root go.mod)
endif
MODULES := $(sort $(patsubst ./%,%,$(patsubst %/go.mod,%,$(MANIFESTS))))
ifeq ($(strip $(MODULES)),)
$(error empty module inventory)
endif
ifdef RELEASE_MODULES
ifneq ($(strip $(MODULES)),$(strip $(RELEASE_MODULES)))
$(error release module inventory changed)
endif
endif

.PHONY: test test-integration test-e2e test-live cover bench fuzz
.PHONY: lint fix modules vuln release-abandon
.PHONY: release-patch release release-inspect release-resume release-finish

# Record discovery and test events per module, including skips.
## make test               Run race tests
## make test-integration   Run integration tests (Docker required)
## make test-e2e           Run end-to-end tests (Go Proxy required)
## make test-live          Run live tests (may incur charges)
## make cover              Collect module coverage
## make bench              Run benchmarks
## make fuzz               Fuzz each target for 30 seconds
test test-integration test-e2e test-live cover bench fuzz:
	@for module in $(MODULES); do \
		printf '\n[%s] %s\n' "$@" "$$module"; \
		reaper=; \
		if [ "$$module" = adapters/sandbox/host ] && command -v tini >/dev/null; then reaper="tini -s --"; fi; \
		(cd "$$module" && $$reaper python3 "$(CURDIR)/scripts/profile.py" "$(patsubst test-%,%,$@)") || exit $$?; \
	done

VULN_DB := https://vuln.go.dev
## make vuln               Scan dependencies with govulncheck
vuln:
	@info=$$(govulncheck -db "$(VULN_DB)" -version) || exit $$?; \
	printf '%s\n' "$$info"; \
	printf '%s\n' "$$info" | grep -Fxq 'Scanner: govulncheck@v1.11.0' && \
	printf '%s\n' "$$info" | grep -Eq '^DB updated: [0-9]{4}-' || exit 1
	@for module in $(MODULES); do \
		printf '\n[vuln] %s\n' "$$module"; \
		(cd "$$module" && govulncheck -db "$(VULN_DB)" ./...) || exit $$?; \
	done

# Check formatting and lint without modifying files.
## make lint               Check formatting and lint
lint:
	@golangci-lint config verify
	@for module in $(MODULES); do \
		printf '\n[lint] %s\n' "$$module"; \
		(cd "$$module" && golangci-lint fmt --diff && golangci-lint run --allow-serial-runners ./...) || exit $$?; \
	done

# Apply Go fixes, formatting and automatic lint fixes.
## make fix                Apply Go and linter fixes in place
fix:
	@for module in $(MODULES); do \
		printf '\n[fix] %s\n' "$$module"; \
		(cd "$$module" && go fix ./... && golangci-lint fmt && golangci-lint run --fix ./...) || exit $$?; \
	done

# List all discovered modules used by tests and releases.
## make modules            List modules
modules:
	@printf '%s\n' $(MODULES)

# Prepare and publish the next patch release after confirmation.
## make release-patch      Prepare patch release and confirm publication
release-patch:
	@./scripts/release.sh patch '$(RELEASE_SOURCE)'

# Prepare a breaking release; v2+ requires an import-path migration.
## make release            Prepare breaking release and confirm publication
release:
	@./scripts/release.sh break '$(RELEASE_SOURCE)'

# Inspect the saved release and remote refs.
## make release-inspect    Inspect release state
release-inspect:
	@./scripts/release.sh inspect

# Resume the saved release without changing its version or candidate.
## make release-resume     Resume the saved release
release-resume:
	@./scripts/release.sh resume

# Archive a successfully published and verified release.
## make release-finish     Archive verified release
release-finish:
	@./scripts/release.sh finish

## make release-abandon    Abandon an unpublished candidate
release-abandon:
	@./scripts/release.sh abandon

.PHONY: setup build vet fmt check help
## make setup              Install pinned tools and module dependencies
setup:
	@bash scripts/setup.sh

## make build              Compile every module
## make vet                Run go vet
## make fmt                Format Go sources in place
build vet fmt:
	@for module in $(MODULES); do \
		printf '\n[%s] %s\n' "$@" "$$module"; \
		(cd "$$module" && go $@ $(if $(filter build,$@),-o /dev/null) ./...) || exit $$?; \
		if [ "$@" = fmt ]; then (cd "$$module" && golangci-lint fmt) || exit $$?; fi; \
	done

## make check              Run build, vet, lint and race tests
check: build vet lint test

## make help               List commands
help:
	@awk '/^## / {sub(/^## /,""); print}' Makefile

.PHONY: ci-local check-published
## make ci-local           Run ci.yml on committed HEAD for PR, main and tag
ci-local:
	@bash scripts/local-ci.sh

## make check-published    Test minimum and current peers against released Toolsy
check-published:
	@python3 scripts/check-published.py

.PHONY: check-local
## make check-local        Run make check on the trusted working tree via native act
check-local:
	@bash scripts/check-local.sh

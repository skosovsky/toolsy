export GOWORK := off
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
test test-integration test-e2e test-live cover bench fuzz:
	@for module in $(MODULES); do \
		printf '\n[%s] %s\n' "$@" "$$module"; \
		(cd "$$module" && python3 "$(CURDIR)/scripts/profile.py" "$(patsubst test-%,%,$@)") || exit $$?; \
	done

VULN_DB := https://vuln.go.dev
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
lint:
	@golangci-lint config verify
	@for module in $(MODULES); do \
		printf '\n[lint] %s\n' "$$module"; \
		(cd "$$module" && golangci-lint fmt --diff && golangci-lint run --allow-serial-runners ./...) || exit $$?; \
	done

# Apply Go fixes, formatting and automatic lint fixes.
fix:
	@for module in $(MODULES); do \
		printf '\n[fix] %s\n' "$$module"; \
		(cd "$$module" && go fix ./... && golangci-lint fmt && golangci-lint run --fix ./...) || exit $$?; \
	done

# List all discovered modules used by tests and releases.
modules:
	@printf '%s\n' $(MODULES)

# Prepare and publish the next patch release after confirmation.
release-patch:
	@./scripts/release.sh patch '$(RELEASE_SOURCE)'

# Prepare a breaking release; v2+ requires an import-path migration.
release:
	@./scripts/release.sh break '$(RELEASE_SOURCE)'

# Inspect the saved release and remote refs.
release-inspect:
	@./scripts/release.sh inspect

# Resume the saved release without changing its version or candidate.
release-resume:
	@./scripts/release.sh resume

# Archive a successfully published and verified release.
release-finish:
	@./scripts/release.sh finish

release-abandon:
	@./scripts/release.sh abandon

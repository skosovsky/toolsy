export GOWORK := off
MODULES := $(sort $(patsubst ./%,%,$(shell find . -type d \( -name '.*' ! -name '.' -o -name vendor \) -prune -o -type f -name go.mod -exec dirname {} \;)))

.PHONY: test test-integration test-e2e test-live cover bench fuzz
.PHONY: lint fix modules vuln release-abandon
.PHONY: release-patch release release-inspect release-resume release-finish

# Record discovery and test events per module, including skips.
test test-integration test-e2e test-live:
	@for module in $(MODULES); do \
		printf '\n[%s] %s\n' "$@" "$$module"; \
		(cd "$$module" && python3 "$(CURDIR)/scripts/profile.py" "$(patsubst test-%,%,$@)") || exit $$?; \
	done

vuln:
	@info=$$(govulncheck -version) || exit $$?; \
	printf '%s\n' "$$info"; \
	printf '%s\n' "$$info" | grep -Fxq 'Scanner: govulncheck@v1.8.0' && \
	printf '%s\n' "$$info" | grep -Eq '^DB updated: [0-9]{4}-' || exit 1
	@for module in $(MODULES); do \
		printf '\n[vuln] %s\n' "$$module"; \
		(cd "$$module" && govulncheck ./...) || exit $$?; \
	done

COVER_PROFILE ?= coverage.out
# Write coverage.out and print coverage for each module.
cover:
	@for module in $(MODULES); do \
		printf '\n[cover] %s\n' "$$module"; \
		(cd "$$module" && go test -json -count=1 -coverprofile="$(COVER_PROFILE)" ./... && go tool cover -func="$(COVER_PROFILE)") || exit $$?; \
	done

# Run benchmarks with allocation statistics.
bench:
	@for module in $(MODULES); do \
		printf '\n[bench] %s\n' "$$module"; \
		(cd "$$module" && go test -json -run='^$$' -bench=. -benchmem ./...) || exit $$?; \
	done

# Fuzz each discovered target for 30 seconds.
fuzz:
	@for module in $(MODULES); do \
		printf '\n[fuzz] %s\n' "$$module"; \
		(cd "$$module" || exit $$?; \
			packages=$$(go list -tags=fuzz ./...) || exit $$?; \
			for package in $$packages; do \
				names=$$(go test -tags=fuzz -list='^Fuzz' "$$package") || exit $$?; \
				printf '%s\n' "$$names" | while IFS= read -r name; do \
					case "$$name" in Fuzz*) ;; *) continue;; esac; \
					case "$$name" in *[[:space:]]*) continue;; esac; \
					go test -json -tags=fuzz -run='^$$' -fuzz="^$${name}$$" -fuzztime=30s -timeout=90s "$$package" || exit $$?; \
				done || exit $$?; \
			done) || exit $$?; \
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

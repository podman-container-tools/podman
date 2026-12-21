# Maintainer targets; see "Maintaining dependencies" in CONTRIBUTING.md.  Nothing here commits or pushes.
.PHONY: deps deps-check deps-update deps-audit test test-race vet

# The weekly refresh: update everything, report what is left, run the gates; exits non-zero if any of them failed.
deps:
	scripts/deps.sh all

# Read-only report; exits non-zero if anything needs attention.
deps-check:
	scripts/deps.sh check

# Set the go directive to the oldest supported Go minor (at the lowest patch the dependencies need), update all dependencies and GitHub Actions.
deps-update:
	scripts/deps.sh update

# Exits non-zero unless everything that differs from BASE (default origin/master), committed or not, is nothing but dependency versions. Run it after committing the refresh.
deps-audit:
	scripts/deps.sh audit $(BASE)

vet:
	go vet ./...

# Total procs for the two lanes; defaults to what suits a 36-core machine, capped at this machine's cores. Lower it with `make test TEST_PROCS=8`.
TEST_PROCS ?= $(shell n=$$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo 4); echo $$(( n < 16 ? n : 16 )))

test:
	scripts/test-lanes.sh $(TEST_PROCS) 1/2 "./gexec ./internal" --
	go test ./...

test-race:
	go run github.com/onsi/ginkgo/v2/ginkgo -r -p --race
	go test ./...

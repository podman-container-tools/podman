# default task since it's first
.PHONY: all
all:  vet test

# Total procs for the two lanes; defaults to what suits a 36-core machine, capped at this machine's cores. Lower it with `make test TEST_PROCS=8`.
TEST_PROCS ?= $(shell n=$$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo 4); echo $$(( n < 20 ? n : 20 )))

.PHONY: test
test:
	scripts/test-lanes.sh $(TEST_PROCS) 4/5 "./integration" -- -randomize-all -keep-going

.PHONY: vet
vet:
	go vet ./...

.PHONY: deps-check
deps-check:
	scripts/deps.sh check

.PHONY: deps-update
deps-update:
	scripts/deps.sh update

# The weekly refresh: update, then check, then the gates; exits non-zero if any of them failed.  Does not commit or push.
.PHONY: deps
deps:
	scripts/deps.sh all

# Exits non-zero unless everything that differs from BASE (default origin/master), committed or not, is nothing but dependency versions. Run it after committing the refresh.
.PHONY: deps-audit
deps-audit:
	scripts/deps.sh audit $(BASE)

# Maintainer targets; see "Maintaining dependencies" in CONTRIBUTING.md.  Nothing here commits or pushes.
.PHONY: deps deps-check deps-update deps-audit test vet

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

test:
	go run github.com/onsi/ginkgo/v2/ginkgo -r -p --race
	go test ./...

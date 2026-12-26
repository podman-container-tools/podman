# Contributing to Ginkgo

Your contributions to Ginkgo are essential for its long-term maintenance and improvement.

- Please **open an issue first** - describe what problem you are trying to solve and give the community a forum for input and feedback ahead of investing time in writing code!
- Ensure adequate test coverage:
    - When adding to the Ginkgo library, add unit and/or integration tests (under the `integration` folder).
    - When adding to the Ginkgo CLI, note that there are very few unit tests.  Please add an integration test.
- Run `make` or:
  - Install ginkgo locally via `go install ./...`
  - Make sure all the tests succeed via `ginkgo -r -p` (`make test` runs the suites as two concurrent `ginkgo` lanes sharing a budget of `TEST_PROCS` procs - lower it with `make test TEST_PROCS=8`)
  - Vet your changes via `go vet ./...`
- Update the documentation. Ginkgo uses `godoc` comments and documentation in `docs/index.md`.  You can run `bundle && bundle exec jekyll serve` in the `docs` directory to preview your changes.

Thanks for supporting Ginkgo!

## Maintaining dependencies

Ginkgo supports the Go releases Go itself supports - the two newest - so the `go` directive in `go.mod` is the older of the two, at the lowest patch release the dependencies need, as `1.N.x` (the list comes from https://go.dev/dl/?mode=json).  Dependencies are kept at their latest releases; there is no Dependabot.

- `make deps-check` is a read-only report: stale direct dependencies, the `go` directive, `govulncheck`, and outdated GitHub Actions (needs an authenticated `gh`).  It exits non-zero if anything needs attention.
- `make deps-update` sets the `go` directive, updates every module (`go get -u ./... && go get -u -t ./... && go mod tidy`) and the actions' major versions.  It never commits.
- `make deps` runs `deps-update`, `deps-check` and the gates (vet, gofmt on changed files, `go mod tidy` no-op, unit tests, and the CI suite run).
- `make deps-audit` is run after committing the refresh.  It lists every file that differs from `origin/master` (`BASE=<ref>` picks another base), committed or not, and exits non-zero unless the change is nothing but dependency versions: `go.mod` and `go.sum`, the refs of pinned actions in the workflows, and lines added to `CHANGELOG.md`.  Its exit status decides whether the refresh may go to master without the owner.

The weekly run is `make deps`, review the diff, commit, and push when green.  A dependency whose latest release needs a newer Go minor than the oldest supported one is held back in `HELD` in `scripts/deps.sh`; the script says when that happens.  The fixture modules that do not track the root module are listed in `MODULE_EXCLUDE` in `scripts/deps.sh` with the reason.

There is one exit-code contract.  `make deps` runs `scripts/deps.sh all`: update (a failure stops the run), then check, then the gates, and it always shows the check and gate results.  It exits non-zero if any of the three failed, so a zero exit means everything passed.  A lookup that fails never reads as clean: a missing or unauthenticated `gh`, a `gh api` failure such as a rate limit, a latest release tag that is not `vN`, or `govulncheck` failing to run are all reported as needing attention.  `DEPS_SKIP_ACTIONS=1` skips the GitHub Actions section on purpose, with a note.

Modules held in `HELD` in `scripts/deps.sh`, and the "can drop the hold" reports, need a decision each week: keep the hold, or drop it and update.

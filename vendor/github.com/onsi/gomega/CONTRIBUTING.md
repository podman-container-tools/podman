# Contributing to Gomega

Your contributions to Gomega are essential for its long-term maintenance and improvement.  To make a contribution:

- Please **open an issue first** - describe what problem you are trying to solve and give the community a forum for input and feedback ahead of investing time in writing code!
- Ensure adequate test coverage:
    - Make sure to add appropriate unit tests
    - Please run all tests locally (`make test` runs the suites as two concurrent `ginkgo` lanes sharing a budget of `TEST_PROCS` procs - lower it with `make test TEST_PROCS=8` - and `make test-race` runs them all with `--race`) and make sure they go green before submitting the PR
    - Please run following linter locally `go vet ./...` and make sure output does not contain any warnings
- Update the documentation.  In addition to standard `godoc` comments Gomega has extensive documentation on the `gh-pages` branch.  If relevant, please submit a docs PR to that branch alongside your code PR.

## Maintaining dependencies

Gomega supports whichever Go releases Go itself supports (the stable releases listed at https://go.dev/dl/?mode=json - the newest two), and the `go` directive in `go.mod` is the oldest of them, at the lowest patch release the dependencies need, as `go 1.N.x`.  `scripts/deps.sh`, wrapped by the Makefile, keeps that and every dependency current:

- `make deps-check` - read-only report; exits non-zero if a direct dependency has a newer release, the `go` directive is not a patch release of the oldest supported Go, `govulncheck` finds something, or a GitHub Action in `.github/workflows` is behind its latest major.
- `make deps-update` - sets the `go` directive to `go 1.N.0`, runs `go get -u ./...`, `go get -u -t ./...` and `go mod tidy` (which raise the directive to the lowest `1.N.x` the dependencies need; a dependency that needs a newer minor is reported and must be held in `HELD`), and bumps each action to its latest major.  It does not commit, test or push.
- `make deps` - `scripts/deps.sh all`: `deps-update`, then `deps-check`, then the gates: `go vet`, `gofmt` on any Go file the run changed, `go mod tidy` is a no-op, the Ginkgo suite with `--race`, and `go test ./...`.
- `make deps-audit` - run after committing the refresh.  Lists every file that differs from `origin/master` (`BASE=<ref>` picks another base), committed or not, and exits non-zero unless the change is nothing but dependency versions: `go.mod` and `go.sum`, the refs of pinned actions in the workflows, and lines added to `CHANGELOG.md`.  Its exit status decides whether the refresh may go to master without the owner.
- `make vet`, `make test` and `make test-race` run the vet and test gates on their own.

The weekly run: `make deps`, review the diff, commit (add a `### Maintenance` entry under `## Unreleased` in `CHANGELOG.md`), and push when green.

There is one exit-code contract.  `make deps` runs `scripts/deps.sh all`: update (a failure stops the run), then check, then the gates, and it always shows the check and gate results.  It exits non-zero if any of the three failed, so a zero exit means everything passed.  A lookup that fails never reads as clean: a missing or unauthenticated `gh`, a `gh api` failure such as a rate limit, a latest release tag that is not `vN`, or `govulncheck` failing to run are all reported as needing attention.  `DEPS_SKIP_ACTIONS=1` skips the GitHub Actions section on purpose, with a note.

Modules held in `HELD` in `scripts/deps.sh`, and the "can drop the hold" reports, need a decision each week: keep the hold, or drop it and update.

If you're a committer, check out RELEASING.md to learn how to cut a release.

Thanks for supporting Gomega!

# Git hooks

Committed copies of the repo's git hooks. Git runs them from here once the clone points at this
folder:

```sh
make tools   # sqlc, golangci-lint, gitleaks at pinned versions
make hooks   # git config core.hooksPath utils/git_hooks
```

The setting lives in the shared `.git/config`, so every worktree of the clone uses it. The path is
relative, so each worktree runs its own branch's copy of the hooks, and a branch without this
folder runs none. To undo it: `git config --unset core.hooksPath`.

Skip some checks with `SKIP=<check>,<check>` (the names in the hook's output, such as
`SKIP=go-test git push`), or all of them with `--no-verify`. A missing tool fails its check
and says to run `make tools`.

## pre-commit: sub-second checks on the staged files

| Check     | Runs when            | What it does                                                                                            |
|-----------|----------------------|---------------------------------------------------------------------------------------------------------|
| `size`    | Any file staged      | Blocks staged files over 100 KB (the generated `go/go.sum` and `docs/THIRD_PARTY_NOTICES.txt` exempt). A plan that big is split with `/plan-spinoff replace`, not bypassed |
| `format`  | A `.go` file staged  | gofumpt and goimports (per `.golangci.yml`). Fixes and re-stages fully staged files; for files that also have unstaged edits, only checks the staged copy, and blocks |
| `secrets` | Any file staged      | `gitleaks` on the staged diff, with `.gitleaks.toml`. Runs after `format`, so it scans what will be committed |

## pre-push: slower checks, scoped to what the push changes

"Changed" means the files that differ between the remote's copy of each pushed branch and the
commit being pushed; for a new branch, the base is where it forked from the remote's default
branch. A tag on a commit that's already on one of the remote's branches changes nothing, such as a
release's.

| Check           | Runs when                                           | What it does                                                    |
|-----------------|-----------------------------------------------------|-----------------------------------------------------------------|
| `secrets`       | Always                                              | `gitleaks` over the pushed commits, merge diffs included (backstop for `--no-verify` commits) |
| `golangci-lint` | A `.go` file, `go/go.mod` or `go/go.sum` changed          | Linters and formatters from `.golangci.yml`, on changed lines only |
| `go-mod-tidy`   | Same                                                | `go -C go mod tidy -diff`                                             |
| `go-vet`        | Same                                                | `go -C go vet ./...`                                                  |
| `sql-check`     | Same                                                | `utils/checks/sql-check.sh`                                          |
| `sqlc-diff`     | SQL under `go/internal/store/` or `.config/sqlc/` changed | `sqlc -f .config/sqlc/sqlc.yaml diff`                   |
| `ui-check`      | A file in `ui/` changed                             | `make ui-check`: type checks the web page (needs Node)          |
| `migrations`    | A migration changed                                 | `utils/checks/migration-check.sh`: each migration down and up again, comparing schemas, on a throwaway database |

The checks other than `secrets` run on the working tree, so uncommitted changes count too; the
hook warns when there are any. Each failure prints how to fix it.

## CI: every check, on every PR

GitHub Actions runs what the hooks run, on the whole codebase rather than the changed lines, on
every PR to `main`. It's the backstop for `--no-verify` and for clones
without the hooks installed, and adds checks the hooks don't have. The workflows follow
`.github/agents.md`.

The logic of each step is a script in `utils/checks/` that uses nothing of GitHub's (`commit-range.sh` finds the commits
to check), so another CI runner can call the same ones.

`.github/workflows/check.yml`, no path filter on PRs. Three jobs: `static` runs every row below but
the tests; `test` runs the tests in six parallel jobs, one per shard of `utils/checks/test-shard.sh`;
and `check` passes only when both did, so it's the one status to look at. In each job a step that
fails doesn't stop the others, so one run reports every failure. The tests run with `-race` only
weekly, by hand (`gh workflow run check.yml --ref <branch>`) and in `make ci`.

| Step                 | Hook check it mirrors                         | Reproduce locally (repo root, after `make tools`)                              |
|----------------------|-----------------------------------------------|---------------------------------------------------------------------------------|
| Size check           | pre-commit `size`                             | `utils/checks/size-check.sh main HEAD`                                               |
| Secrets (gitleaks)   | pre-commit and pre-push `secrets`             | `utils/checks/secrets-check.sh main HEAD` |
| `make ci-static`: format | pre-commit `format`                           | `golangci-lint fmt --diff go` (fix with `golangci-lint fmt go`)                        |
| `make ci-static`: lint | pre-push `golangci-lint` (whole codebase)     | `make lint`                                                                     |
| `make ci-static`: tidy | pre-push `go-mod-tidy`                        | `go -C go mod tidy -diff`                                                             |
| `make ci-static`: verify | none                                          | `go -C go mod verify`                                                                 |
| `make ci-static`: vet | pre-push `go-vet`                             | `go -C go vet ./...`                                                                  |
| `make ci-static`: sql-check | pre-push `sql-check`                          | `utils/checks/sql-check.sh`                                                          |
| `make ci-static`: sqlc | pre-push `sqlc-diff`                          | `make check-generated`                                                          |
| `make ci-static`: migrations | pre-push `migrations`                         | `utils/checks/migration-check.sh`                                                    |
| test (`<shard>`)     | pre-push `go-test`                            | `utils/checks/test-shard.sh <shard>` (`--list` names them), `-race` to add it; all at once: `make test` |
| gad daemon under systemd | none                                    | `GAD_TEST_DAEMON=1 go -C go test -count=1 -run TestDaemonService .` (adds and removes a service; launchd on a Mac) |
| govulncheck          | none                                          | `utils/checks/vuln-check.sh` |
| gad plans validate   | none                                          | `utils/checks/plans-validate.sh` |
| Web page             | pre-push `ui-check` (type check only)         | `make ui`                                                                       |
| Cross-compile        | none                                          | `make ui && utils/release/internal/release-build.sh v0.0.0-ci tmp/dist`                                   |
| shellcheck           | none                                          | `shellcheck bin/release_cli.sh utils/release/external/install.sh utils/release/internal/release-build.sh`                                |

`make ci` runs the `make ci-static` rows and every test in one go. govulncheck fails only on a vulnerability in code gad
calls; an accepted one goes in the `ALLOWED` list of `utils/checks/vuln-check.sh` with a reason. Its scan uses the Go
version that runs it, which is go/go.mod's `toolchain` line in CI; locally, a newer installed Go
can hide a standard-library finding (`GOTOOLCHAIN=go1.26.12` pins it).

`.github/workflows/check-gh-action-security.yml` runs zizmor and actionlint on the workflows,
on PRs that touch `.github/` or `utils/release/external/action.yml`, and weekly. To run them locally, with Docker:

```sh
docker run --rm -v "$PWD":/repo:ro -w /repo ghcr.io/zizmorcore/zizmor:1.33.1 --offline .github/ utils/release/external/action.yml
docker run --rm -v "$PWD":/repo:ro -w /repo rhysd/actionlint:1.7.12 -color
```

`.github/dependabot.yml` proposes Go module and npm updates monthly and action updates quarterly. It
doesn't bump the Makefile's tool pins, the `toolchain` line, govulncheck's version (in `utils/checks/vuln-check.sh`) or the image
digests; those are bumped by hand.

The "Main - PR Only" ruleset requires `check` to pass before a PR merges.

## Secrets

`.gitleaks.toml` extends gitleaks' default rules and exempts test files and `testdata/`. For a
one-off false positive, put a `gitleaks:allow` comment on the line.

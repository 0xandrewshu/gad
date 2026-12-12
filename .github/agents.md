# GitHub Actions conventions

How the workflows in `.github/workflows/` are written. zizmor and actionlint
(`check-gh-action-security.yml`) enforce most of it on every PR that touches `.github/`.

| Workflow                         | Runs on                                       | What it checks                                                                 |
|----------------------------------|-----------------------------------------------|--------------------------------------------------------------------------------|
| `check.yml`                      | every PR to main; weekly and by hand with `-race`; a push to main that changes the dependencies or the workflow | size, gitleaks, `make ci-static`, govulncheck, `gad plans validate` on every plan, the web page and release builds; `go test` in parallel shard jobs |
| `check-gh-action-security.yml`   | PRs touching `.github/` or `utils/release/external/action.yml`, weekly, by hand | zizmor and actionlint on the workflows, zizmor on `utils/release/external/action.yml`      |
| `check-setup-action.yml`         | PRs touching `utils/release/external/action.yml`                     | runs the setup action and the gad it installs                                  |
| `release.yml`                    | a pushed tag `vX.Y.Z` or `vX.Y.Z-alpha.N`     | tests, builds and publishes a release or prerelease (`docs/releasing.md`)      |

## Pin every action by commit SHA

A tag or branch can be moved to malicious code; a commit SHA can't.

```yaml
uses: actions/checkout@v7                                                 # wrong
uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1  # right
```

- The trailing comment is the exact release tag (`# v7.0.1`), not a major alias (`# v7`):
  zizmor's `ref-version-mismatch` audit and Dependabot both read it.
- Find the SHA with `git ls-remote https://github.com/<owner>/<repo> 'refs/tags/<tag>*'`. For an
  annotated tag, pin the peeled commit (the `^{}` line), not the tag object. Confirm the SHA is on
  an upstream tag, not a commit that only exists in a fork.
- Docker images (`docker run`, `services:`, `container:`) are pinned by digest:
  `image:1.2.3@sha256:…`. Find it with `docker buildx imagetools inspect <image>:<tag>`.
- Go tools are pinned by version (`go run …@v1.10.0`, the Makefile's `*_VERSION`); the Go
  checksum database checks them.

## Defaults for every workflow

- `permissions: contents: read` at the top. Grant more per job, only where a step needs it.
- `persist-credentials: false` on every `actions/checkout`, so the token isn't left in
  `.git/config` for later steps.
- `concurrency` that cancels a PR's stale run when a newer push arrives, but never a run on main.
- `timeout-minutes` on every job.
- One job per workflow where possible: every job pays a start-up cost.
  The exceptions: `release.yml` runs npm in a job of its own, so that a compromised package
  can't reach the Go build or the token that publishes; and `check.yml` runs its tests in
  parallel shard jobs, because the wait cost more than the extra runner time.
- No path filter on a check that should become required: a filtered check stays pending on PRs
  that skip it.

## Never put `${{ }}` inside `run:`

An expression in a script is pasted in before the shell runs, so a branch name or PR title can
inject commands. Pass it through `env:` and quote the variable:

```yaml
- env:
    BASE: ${{ github.event.pull_request.base.sha }}
  run: git diff --name-only "$BASE" HEAD
```

## Suppressions

A zizmor finding that's accepted goes in `.github/zizmor.yml`, an actionlint one in
`.github/actionlint.yaml` (no such file yet). Each needs a comment with the reason.

## Run the checks locally

From the repo root, with Docker:

```bash
docker run --rm -v "$PWD":/repo:ro -w /repo ghcr.io/zizmorcore/zizmor:1.33.1 --offline .github/ utils/release/external/action.yml
docker run --rm -v "$PWD":/repo:ro -w /repo rhysd/actionlint:1.7.12 -color
```

## Verify a run with `gh`

1. Push, then list the runs of one workflow (always name it, to cut the noise):
   `gh run list --workflow check.yml`
2. Before reading logs, decide what you expect to see (a step name, an error message).
3. Read the logs: `gh run view <run-id> --log` (or `--log-failed`), and grep for it.
4. Compare what you expected with what ran.

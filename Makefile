SQLC_VERSION := v1.31.1
GOOSE_VERSION := v3.30.2
GOLANGCI_LINT_VERSION := v2.15.0
GITLEAKS_VERSION := v8.30.1

# The shared database that every checkout uses, where gad looks for it: $GAD_HOME, else
# $XDG_CONFIG_HOME/gad, else ~/.config/gad. (A db.path in the global config.toml isn't read here.)
SHARED_DB := $(or $(GAD_HOME),$(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME)/gad),$(HOME)/.config/gad)/gad.db
# Database for the db targets: $GAD_DB if set, else the shared one. Override with `make db DB=path`.
DB ?= $(or $(GAD_DB),$(SHARED_DB))
GOOSE := go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION) -dir go/internal/store/migrations sqlite3 $(DB)

# `make ui gad` must finish the page before gad embeds it, even with -j in MAKEFLAGS.
.NOTPARALLEL:

.PHONY: gad dev dev-shared ui ui-check notices tools hooks lint generate skills check-generated sql-check test test-outside test-docker check ci ci-static db db-status db-down db-redo

# The Go module is in go/; `go -C go` runs the go command there.

# Build the CLI to bin/gad. Phony so it always runs; Go's build cache keeps it fast.
gad:
	go -C go build -o ../bin/gad .

# Set up a new worktree or clone: build gad, then load every plans/*.md that the checkout's own database,
# .config/gad/gad.db, doesn't have. Every command it runs gets --db repo, so a migration that isn't
# released works without touching the config; see the page with `bin/gad serve --db repo`. Safe to run
# again. PLAN pushes only those files: `make dev PLAN="plans/a.md plans/b.md"`.
dev: gad
	@utils/make/dev-setup.sh local $(PLAN)

# The same on the database every checkout shares, ~/.config/gad/gad.db, once this checkout's migrations
# are released. A plan named in PLAN is pushed even when it's there, which brings it up to date.
dev-shared: gad
	@utils/make/dev-setup.sh global $(PLAN)

# The web page `gad serve` shows (ui/), built into go/web/dist, which the next `make gad` embeds.
# Needs Node; gad builds without it, and then serves a page saying how to build this one. To work on
# the page or gad with live reload, run `bin/gad serve`.
ui: ui/node_modules
	cd ui && npm run build

# Type check and test the web page without building it.
ui-check: ui/node_modules
	cd ui && npm run check

# The licenses of what gad contains, for the release archives. Run it after adding or removing a dependency.
notices: ui/node_modules
	@utils/release/internal/third-party-notices.sh > docs/THIRD_PARTY_NOTICES.txt.new && mv docs/THIRD_PARTY_NOTICES.txt.new docs/THIRD_PARTY_NOTICES.txt || { rm -f docs/THIRD_PARTY_NOTICES.txt.new; exit 1; }

ui/node_modules: ui/package.json ui/package-lock.json
	cd ui && npm ci
	@touch $@

# Dev tools for generate and the pre-push hook.
tools:
	go -C go install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	go -C go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	go -C go install github.com/zricethezav/gitleaks/v8@$(GITLEAKS_VERSION)

# Point git at the committed hooks in utils/git_hooks (pre-commit and pre-push; see its README).
hooks:
	git config core.hooksPath utils/git_hooks

# Lint the whole codebase (.golangci.yml). The pre-push hook lints only the lines a push changes.
lint:
	cd go && golangci-lint run ./...

generate: skills
	sqlc -f .config/sqlc/sqlc.yaml generate

# Copies .claude/skills/ to go/internal/skills/files, which `gad skills install` writes: go:embed can only reach
# inside go/. It deletes nothing: when a skill's file goes, TestCopyMatchesRepo names its copy to delete.
skills:
	@mkdir -p go/internal/skills/files
	@for d in .claude/skills/*/; do cp -R "$${d%/}" go/internal/skills/files/; done

# Fails if go/internal/store/db is out of date with the SQL.
check-generated:
	sqlc -f .config/sqlc/sqlc.yaml diff

test:
	go -C go test ./...

# The tests that compare gad with a file outside go/ (a skill, AGENTS.md, install.sh). Go's test cache only sees changes
# inside the module, so it replays an old pass when just such a file changed: these run each time.
test-outside:
	go -C go test -count=1 ./internal/mdplan ./internal/release
	go -C go test -count=1 -run '^(TestStepsMatchTheSkill|TestAgentLines)$$' ./api ./cli

# A gad server and two machines as Linux containers, each with its own hostname and checkout. Needs Docker, so ci doesn't run it. KEEP=1 leaves them running, with the page published.
test-docker:
	utils/make/docker-machines.sh

# Fails if Go code runs SQL that isn't a sqlc query constant (no string-built SQL).
sql-check:
	utils/checks/sql-check.sh

# Before a commit: every check in ci except the slow or rarely failing ones (migrations, go mod
# tidy and verify, and -race). ci runs them all, and the pre-push hook and CI most (CI's -race is weekly).
check:
	@echo "== format"; out=$$(golangci-lint fmt --diff go) || { echo "$$out"; echo "Fix: golangci-lint fmt go"; exit 1; }
	@echo "== lint"; $(MAKE) --no-print-directory lint
	@echo "== go vet"; go -C go vet ./...
	@echo "== sql-check"; utils/checks/sql-check.sh
	@echo "== sqlc diff"; $(MAKE) --no-print-directory check-generated
	@echo "== go test"; go -C go test ./...
	@echo "== tests of files outside go/"; $(MAKE) --no-print-directory test-outside

# Every check CI runs on the whole codebase (not just the changed lines, as the hooks do), with -race, fast
# ones first. Needs `make tools`. CI runs gitleaks, the size check and govulncheck as separate
# steps: they need the PR's commit range or the allowlist (.github/workflows/check.yml).
# GO_TEST_FLAGS adds flags to go test, such as -coverprofile.
ci: ci-static
	@echo "== tests of files outside go/"; $(MAKE) --no-print-directory test-outside
	@echo "== go test -race"; go -C go test -race $(GO_TEST_FLAGS) -timeout 25m ./... # on one CI runner gad/cli alone took 10 minutes

# Every check in ci but the tests: CI's static job. Its test jobs run the tests in shards
# (utils/checks/test-shard.sh).
ci-static:
	@echo "== format"; out=$$(golangci-lint fmt --diff go) || { echo "$$out"; echo "Fix: golangci-lint fmt go"; exit 1; }
	@echo "== lint"; $(MAKE) --no-print-directory lint
	@echo "== go mod tidy"; go -C go mod tidy -diff
	@echo "== go mod verify"; go -C go mod verify
	@echo "== go vet"; go -C go vet ./...
	@echo "== sql-check"; utils/checks/sql-check.sh
	@echo "== sqlc diff"; $(MAKE) --no-print-directory check-generated
	@echo "== migrations"; utils/checks/migration-check.sh

# Only an installed gad may create or change the shared database's schema: a checkout's migration may never be merged. So the targets that write refuse it.
# The same file counts too: a symlink to it (-ef), or a path whose folder resolves to its folder.
define not-shared
	@db='$(DB)'; shared='$(SHARED_DB)'; \
	real() { d=$$(cd "$$(dirname "$$1")" 2>/dev/null && pwd -P) || d=$$(dirname "$$1"); echo "$$d/$$(basename "$$1")"; }; \
	if [ "$$db" -ef "$$shared" ] || [ "$$(real "$$db")" = "$$(real "$$shared")" ]; then \
		echo "make: $$db is the shared database, and only an installed gad may create or migrate it (docs/local_gad.md, \"The database\"). For a scratch database: make $@ DB=path" >&2; exit 2; fi
endef

# Create the database, or apply any pending migrations to it.
db:
	$(not-shared)
	$(GOOSE) up

# Show which migrations have run.
db-status:
	$(GOOSE) status

# Undo the most recent migration. Destructive: undoing 00001 drops every table and its plans.
db-down:
	$(not-shared)
	$(GOOSE) down

# Undo the most recent migration and apply it again (same data loss as db-down).
db-redo:
	$(not-shared)
	$(GOOSE) redo

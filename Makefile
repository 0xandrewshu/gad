SQLC_VERSION := v1.31.1
GOOSE_VERSION := v3.30.2
GOLANGCI_LINT_VERSION := v2.15.0
GITLEAKS_VERSION := v8.30.1

# Database for the db targets: $GAD_DB if set, else this repo's .config/gad/gad.db (db.path in
# .config/gad/config.toml). Override with `make db DB=path`.
DB ?= $(or $(GAD_DB),.config/gad/gad.db)
GOOSE := go run github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION) -dir go/internal/store/migrations sqlite3 $(DB)

# `make ui gad` must finish the page before gad embeds it, even with -j in MAKEFLAGS.
.NOTPARALLEL:

.PHONY: gad dev dev-global ui ui-check tools hooks lint generate check-generated sql-check test check ci db db-status db-down db-redo

# The Go module is in go/; `go -C go` runs the go command there.

# Build the CLI to bin/gad. Phony so it always runs; Go's build cache keeps it fast.
gad:
	go -C go build -o ../bin/gad .

# Set up a new worktree or clone with its own database: build gad, then load every plans/*.md it doesn't
# have (without plans/, every plan in the plans repo that plans.repo names)
# have (a new database gets them all with `gad sync push --all`). Safe to run again.
# For only some: `make dev PLAN="plans/a.md plans/b.md"`.
dev: gad
	@scripts/dev-setup.sh local $(PLAN)

# The same with the database every checkout shares. PLAN also brings those files up to date with it.
dev-global: gad
	@scripts/dev-setup.sh global $(PLAN)

# The web page `gad serve` shows (ui/), built into go/api/dist, which the next `make gad` embeds.
# Needs Node; gad builds without it, and then serves a page saying how to build this one. To work on
# the page or gad with live reload, run `bin/gad serve`.
ui: ui/node_modules
	cd ui && npm run build

# The same build, only if it's missing or older than what it's made from: for ui/dev.js. The folders
# are listed too, since deleting a file changes only its folder's time.
UI_SOURCES := $(shell find ui/src ui/public) $(addprefix ui/,index.html package.json package-lock.json tsconfig.json vite.config.ts)
go/api/dist/index.html: $(UI_SOURCES) | ui/node_modules
	cd ui && npm run build

# Type check and test the web page without building it.
ui-check: ui/node_modules
	cd ui && npm run check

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

generate:
	sqlc generate

# Fails if go/internal/store/db is out of date with the SQL.
check-generated:
	sqlc diff

test:
	go -C go test ./...

# Fails if Go code runs SQL that isn't a sqlc query constant (no string-built SQL).
sql-check:
	scripts/sql-check.sh

check: check-generated sql-check test
	go -C go vet ./...

# Every check CI runs on the whole codebase (not just the changed lines, as the hooks do), fast
# ones first. Needs `make tools`. CI runs gitleaks, the size check and govulncheck as separate
# steps: they need the PR's commit range or the allowlist (.github/workflows/check.yml).
ci:
	@echo "== format"; out=$$(golangci-lint fmt --diff go) || { echo "$$out"; echo "Fix: golangci-lint fmt go"; exit 1; }
	@echo "== lint"; $(MAKE) --no-print-directory lint
	@echo "== go mod tidy"; go -C go mod tidy -diff
	@echo "== go mod verify"; go -C go mod verify
	@echo "== go vet"; go -C go vet ./...
	@echo "== sql-check"; scripts/sql-check.sh
	@echo "== sqlc diff"; $(MAKE) --no-print-directory check-generated
	@echo "== migrations"; scripts/migration-check.sh
	@echo "== go test -race"; go -C go test -race -timeout 25m ./... # gad/cli runs its tests one at a time: over 10 minutes on a CI runner

# Create the database, or apply any pending migrations to it.
db:
	$(GOOSE) up

# Show which migrations have run.
db-status:
	$(GOOSE) status

# Undo the most recent migration. Destructive: undoing 00001 drops every table and its plans.
db-down:
	$(GOOSE) down

# Undo the most recent migration and apply it again (same data loss as db-down).
db-redo:
	$(GOOSE) redo

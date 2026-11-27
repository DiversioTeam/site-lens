# Quality Gates

`.local-ci.toml` is the source of truth for local verification and GitHub commit status reporting.

## Required Commands

```bash
# During development (dirty worktree allowed, no GitHub writes)
local-ci run --no-github

# On a clean, committed worktree (posts local/* statuses to GitHub)
local-ci run
```

To run individual steps directly:

```bash
test -z "$(gofmt -l cmd internal pkg)"
go vet ./...
go test -race ./...
go build -o /dev/null ./cmd/site-lens
bash -n scripts/release.sh scripts/check-constraints.sh && sh -n scripts/install.sh
bash scripts/check-constraints.sh
```

## Configured Steps (`.local-ci.toml`)

| Step ID | GitHub Context | Command | Purpose |
| --- | --- | --- | --- |
| `fmt` | `local/fmt` | `test -z "$(gofmt -l cmd internal pkg)"` | Enforces canonical Go formatting across all source trees |
| `vet` | `local/vet` | `go vet ./...` | Static correctness checks (runs after `fmt`) |
| `test` | `local/test` | `go test -race ./...` | Full unit and integration test suite with Go race detector (runs after `fmt`) |
| `build` | `local/build` | `go build -o /dev/null ./cmd/site-lens` | Verifies the CLI binary compiles without dirtying the worktree |
| `scripts` | `local/scripts` | `bash -n scripts/release.sh scripts/check-constraints.sh && sh -n scripts/install.sh` | Shell syntax checks for release, constraint, and install scripts |
| `constraints` | `local/constraints` | `bash scripts/check-constraints.sh` | Mechanical architecture, attribution, and repo-hygiene checks |

When `local-ci run` finishes on a clean pushed commit, it publishes each step context plus the aggregate context `local/verify`.

## Mechanical Constraints (`scripts/check-constraints.sh`)

`scripts/check-constraints.sh` fails on any of the following:

1. AI attribution markers in commits or tracked files.
2. Tracked SQLite database files (`*.db`, `*.db-shm`, `*.db-wal`).
3. Relative Go imports (`"./..."` or `"../..."`).
4. Imports of `cmd/site-lens` from `internal/` or `pkg/`.
5. Dependency boundary violations:
   - `internal/crawl` importing `storage`, `extract`, `analysis`, `ai`, `report`, or `adapter`.
   - `internal/storage` importing `crawl`, `extract`, `analysis`, `ai`, `report`, or `adapter`.
   - `internal/cli` and `internal/admin` importing each other.
   - `internal/ai` importing `internal/analysis`.

## Test Coverage and Isolation

- All Go tests use ephemeral SQLite files (`storage.OpenTemp()` or `t.TempDir()`) and local `httptest` servers.
- Running `go test -race ./...` requires no credentials, no external network calls, and leaves no artifacts in the working tree.
- End-to-end CLI tests in `cmd/site-lens/commands_report_test.go` exercise project/site/run creation, analytics import/summary, read-only report generation, longitudinal comparison, and filtered queries.

## Release Gate

`scripts/release.sh` runs `local-ci run` as a mandatory gate before building, tagging, or publishing a GitHub release. See [docs/runbooks/release.md](../runbooks/release.md).

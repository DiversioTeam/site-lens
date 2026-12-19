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
for script in scripts/*.sh; do bash -n "$script"; done
sh -n scripts/install.sh
bash scripts/check-constraints.sh
```

### Extracted source archives

Run the direct commands above from the extracted root. The checkout
workflow uses Git history and the index. When the root has no `.git`
directory or worktree pointer, the constraints script reports that
history is unavailable and checks local files instead. It scans regular
files for attribution markers except the checker itself, and rejects
database and sidecar names even in hidden or ignored directories.
Extraction inside an unrelated repository does not authorize reading
that repository's history. The Go package boundaries apply in both modes.

Check a fresh extraction before adding local databases, dependencies or
build artifacts. A successful archive check cannot certify prior history
or omitted files. The archive check needs Bash, find and grep. Run its
offline regression tests with Git available for the temporary parent
repository fixture.

```sh
bash scripts/test-constraints.sh
shellcheck scripts/check-constraints.sh scripts/test-constraints.sh
```

## Configured Steps (`.local-ci.toml`)

| Step ID | GitHub Context | Command | Purpose |
| --- | --- | --- | --- |
| `fmt` | `local/fmt` | `test -z "$(gofmt -l cmd internal pkg)"` | Enforces canonical Go formatting across all source trees |
| `vet` | `local/vet` | `go vet ./...` | Static correctness checks (runs after `fmt`) |
| `test` | `local/test` | `go test -race ./...` | Full unit and integration test suite with Go race detector (runs after `fmt`) |
| `build` | `local/build` | `go build -o /dev/null ./cmd/site-lens` | Verifies the CLI binary compiles without dirtying the worktree |
| `scripts` | `local/scripts` | `for script in scripts/*.sh; do bash -n "$script"; done; sh -n scripts/install.sh; bash scripts/test-constraints.sh` | Shell syntax checks for all scripts plus offline constraint regression tests |
| `constraints` | `local/constraints` | `bash scripts/check-constraints.sh` | Mechanical architecture, attribution, and repo-hygiene checks |

When `local-ci run` finishes on a clean pushed commit, it publishes each step context plus the aggregate context `local/verify`.

## Mechanical Constraints (`scripts/check-constraints.sh`)

`scripts/check-constraints.sh` fails on any of the following:

1. AI attribution markers in commits or tracked files.
2. Hardcoded machine home paths (`/Users/...`, `/home/...`), private tap references, or webhook-shaped URLs in tracked files.
3. Tracked SQLite database files (`*.db`, `*.db-shm`, `*.db-wal`).
4. Relative Go imports (`"./..."` or `"../..."`).
5. Imports of `cmd/site-lens` from `internal/` or `pkg/`.
6. Dependency boundary violations:
   - `internal/crawl` importing `storage`, `extract`, `analysis`, `ai`, `report`, or `adapter`.
   - `internal/storage` importing `crawl`, `extract`, `analysis`, `ai`, `report`, or `adapter`.
   - `internal/cli` and `internal/admin` importing each other.
   - `internal/ai` importing `internal/analysis`.

## Test Coverage and Isolation

- All Go tests use ephemeral SQLite files (`storage.OpenTemp()` or `t.TempDir()`) and local `httptest` servers.
- Running `go test -race ./...` requires no credentials, no external network calls, and leaves no artifacts in the working tree.
- End-to-end CLI tests in `cmd/site-lens/commands_report_test.go` exercise project/site/run creation, analytics import/summary, read-only report generation, longitudinal comparison, and filtered queries.

## Optional browser verification

Keep the default Go suite independent of browser binaries. For changes
to the optional worker, install the pinned dependencies from the
[rendering guide](../rendering.md) and [fixture lab](../experience.md).
Run both commands on a machine that supports the Chromium sandbox.

```sh
SITE_LENS_TEST_AXE=1 npm --prefix tools/render test
npm --prefix tools/experience test
```

The first test also opens both HTML reports offline at 320, 390, 720 and
1440 CSS pixels and checks for external requests and automated WCAG
violations. Rehearse the repeated Lighthouse fixture separately when
changing its configuration or interpreting performance budgets.

## Offline review gates

The Go suite includes four review commands, synthetic private bundles,
checksum verification, attempt replay, malformed input and script escaping.
Run the [review demo](../review-demo.md) to exercise a fresh local crawl and
import. Keep the optional [answer worker](../answer-worker.md) separate from
the core suite. After its pinned installation and client generation, run
the following from the checkout.

```sh
npm --prefix tools/answers run check
npm --prefix tools/answers test
CGO_ENABLED=0 go build -mod=readonly -o /dev/null ./cmd/site-lens
```

The worker test uses a loopback fixture with scripted answers. The Go
suite also verifies recorded trials on a machine with no worker installed.

## Profiles, local review and portability

```sh
go test -race ./internal/config ./internal/review ./internal/schedule ./internal/listings ./internal/parity ./internal/ruleaudit
go test -race ./internal/adapter -run 'TestProfileReferenceCorpus|TestPortability'
python3 scripts/desk-demo.py ./site-lens
python3 scripts/portability.py --compare testdata/portability/normalized.json
```

The optional browser suite also checks keyboard-only desk filtering,
control IDs against JSON, disclosure of retest instructions and the
aggregate summary. See [the portability matrix](../portability.md) for
the longer opt-in package and graph runs. Native verification is a
separate step on each supported platform. Keep [rule evaluation](../rule-lifecycle.md)
independent of the automated build and the active scoring policy.

## Release Gate

`scripts/release.sh` runs `local-ci run` as a mandatory gate before building, tagging, or publishing a GitHub release. See [docs/runbooks/release.md](../runbooks/release.md).

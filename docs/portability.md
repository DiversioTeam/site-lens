# Portability and rollback rehearsal

Use [the offline conformance runner](../scripts/portability.py) in a
reviewed checkout with Python 3.9+, SQLite support, the Go toolchain and
cached modules. Package verification also uses the tools in the
[release runbook](runbooks/release.md). The runner sets `GOPROXY=off`
and supplies synthetic databases only. It creates a temporary directory
for builds, upgrades and restores. The resulting receipts go into a new
private directory. Omit `--out` to choose a new temporary destination.

```sh
python3 scripts/portability.py --compare testdata/portability/normalized.json
python3 scripts/portability.py --matrix --scale \
  --compare testdata/portability/normalized.json --out ./verification-receipts
```

The first command builds for the current host. The second also stages
the four release packages in a separate copy of the source tree with
`scripts/release.sh --build-only`, verifies the artifacts and installs
the matching native archive into scratch space. The regular checkout's
`dist/`, installed CLI, normal databases and release services stay
untouched. The scale step is opt-in.

### Native evidence

One local rehearsal on 11 December 2026 used Go 1.27.5 on an Apple M4 Pro
with macOS 27.3. All four archives, checksums, SBOMs and unsigned provenance
passed the local verifier. The macOS arm64 archive contained the same
executable as a direct build with matching flags. The two paths produced
identical normalized report and graph hashes. A deliberately altered
baseline triggered a nonzero exit before a passing receipt could be written.

| Release target | Built and inspected | Native install, replay and rollback | Clean-machine evidence |
|---|---|---|---|
| macOS arm64 | Yes | Passed on the development host | Pending |
| macOS amd64 | Yes | Native Intel host unavailable | Pending |
| Linux arm64 | Yes | Unavailable | Pending |
| Linux amd64 | Yes | Unavailable | Pending |

Native release qualification still requires a fresh machine per target.
Run the same checkout and pinned toolchain with `--matrix --scale` and
`--compare` on each. Save the resulting `evidence.json` and
`normalized.json` with the independent machine and checkout details.
The runner never self-certifies a clean machine. A cross-build establishes
artifact structure and target metadata only. Signing, authenticity,
browser-worker compatibility and native execution on other machines
remain separate work.

### Translated macOS replay

On 11 December 2026, a separate rehearsal built the same development
tree for `darwin/amd64` and `darwin/arm64` with Go 1.27.5 and CGO disabled.
Both single-architecture executables reported 0.1.0. The Apple silicon
host ran the x86-64 build through Rosetta. An x86-64 process reported
`sysctl.proc_translated=1`. The translated CLI also read the synthetic
quarterly rule review and reported 45 active codes.

The runner's `exercise` function used separate temporary databases on
each architecture with no previous binary. Both executions passed
read-only replay, migration, reopening and backup restore for all seven
starting shapes. All 35 file hashes matched the [receipt
pinned at that time](../testdata/portability/normalized.json). The SHA-256 of its
canonical JSON `reports` object was
`4b66a7b67c073b263cc94f85dd7a5a5feee33d54b1b381d27aa436037e1c244c`.
This check covered translated execution on the development host.
Native Intel installation, an Intel previous-reader restore, clean-host
tests and translated graph timing remain unverified.

## Upgrade and rollback

The [fixture directory](../testdata/portability/) holds SQL and a synthetic
archived report. Schema 1 reproduces the original DDL at `9950e8d`.
Two different shapes carry schema 3 in the available history. The
`2ea6b09` changes introduced heading counts and content signals. The
later shape at `6a9ee91` adds accessibility, site checks and analytics.
There was no distinct schema 2 DDL in that history. The 4–7 cases exercise
representative additive structures from this development series. They
are synthetic compatibility fixtures, with no claim that those stages
were separate public releases.

| Starting shape | Evidence exercised during the upgrade to schema 8 |
|---|---|
| 1 | UTF-8 SQL, a single text heading and an array of headings, two saved pages, a link, one stored finding and absent additive fields |
| 3 early and 3 later | Heading and content backfills, analytics and accessibility table availability |
| 4 | Response history, a header restricting snippets, explicit coverage and rule evaluation |
| 5 | HTML indexing declarations, discovery inventory and provider table compatibility |
| 6 | Typed passage evidence with ordered SHA-256 checks |
| 7 | An unavailable browser worker and a manual check requiring review |

For each shape the runner rebuilds the fixed 15 June 2025 report using
the saved rule version. It takes an SQLite backup, upgrades a copy,
reopens it a second time and restores the backup into another file.
Integrity, foreign keys, schema additions and replay are checked. The
old database stays separate. Compare the five files after normalizing
the output directory, report generation timestamp and its date. JSON
keys are sorted. Run dates, observed facts, model versions and unknowns
remain intact. The [pinned receipt](../testdata/portability/normalized.json)
contains 35 report hashes and four topology hashes. Inspect substantive
differences before replacing it. Running without `--compare` creates a
candidate receipt while still requiring migration and rollback equality.

For an explicit prior-reader check, supply `--previous /path/to/trusted/site-lens`.
The reference binary was rebuilt locally from the reviewed source at
`fda8690` with its own module files. That reader reproduced the archived
[report v1](../testdata/portability/report-v1.json) on both the original
schema 3 database and the restored copy. Its clock was normalized.
The previous binary never opens the upgraded database. Omitting this
option leaves `previous_binary_sha256` null. The normal Go suite also
decodes the archived JSON and checks the migration with fixed report
timestamps. Neither procedure reconciles real writes made after a backup.
Use the [production rollback procedure](runbooks/release.md#rollback)
for actual databases.

## Million-vertex topology exercise

The [benchmark](../internal/adapter/portability_test.go) runs the same
dominator computation used to identify required intermediates in the
[navigation graph](graph.md). Each integer represents one guide URL from
the [storage benchmark](crawl-scale.md). Every guide links to its
successor and usually also to a guide 17 positions ahead. The ring wraps.
One shortcut in 20 points to an unsaved target and therefore contributes
no resolved edge. Repeated anchors collapse to one edge. The seed has a
single outgoing path. The checker verifies every vertex's required-page
count and hashes the ordered counts as unsigned big-endian 64-bit integers.

The following two one-iteration runs used the direct build and isolated
package rehearsal on the same machine. Timings exclude fixture generation,
input measurement and digest validation. The final column counts total
allocations in bytes during the computation.

| URL identities | Resolved edges | Input heap MiB | Direct ms | Rehearsal ms | Allocated bytes |
|---:|---:|---:|---:|---:|---:|
| 1,000 | 1,950 | 0.078 | 0.092 | 0.075 | 184,016 |
| 10,000 | 19,500 | 0.781 | 0.689 | 0.802 | 2,236,832 |
| 100,000 | 195,000 | 7.641 | 7.758 | 10.254 | 25,388,368 |
| 1,000,000 | 1,950,000 | 76.31 | 77.104 | 104.032 | 254,328,960 |

A separate native test-process measurement with `/usr/bin/time -l`
recorded a 303,710,208-byte maximum resident set and 319.73 ms for the
largest calculation. It used the default test build and the same processor
and soft memory settings. Differences in load and build flags make timing
unsuitable as a pass threshold. `topology.txt` records the fresh run.
Only the result hashes are compared across hosts.

- The runner limits Go to two processors, requests a 512 MiB soft memory
  target and bounds the graph test process to 140 seconds. The benchmark
  accepts one iteration per size and caps input at a million vertices.
  This is the measured ceiling. It does not establish the point of
  resource exhaustion. Go's soft target is not a hard process limit.
- At 100,000 pages, the earlier SQLite rehearsal wrote a 155.4 MiB
  database and retained about 90.7 MiB when loading the page slice. The
  7.64 MiB topology input at the same size omits page text, URLs, anchor
  payloads, SQL rows, report structures and the queue. Those costs must
  be measured separately. No million-page production crawl, full report
  build or database was attempted.
- The graph has bounded degree. High fan-out, dense disconnected clusters,
  expensive pages, JavaScript execution and concurrent network workloads
  remain unmeasured. Existing [checkpoint limits](crawl-resume.md) and
  [content comparison limits](overlap.md) still apply. Use the
  [streamed link export](link-export.md) when the full report is too large.

## Optional clean-host rehearsal

The [manual workflow](../.github/workflows/portability.yml) has four
independent jobs using [hosted runner labels](https://docs.github.com/en/actions/reference/runners/github-hosted-runners).
It verifies the actual Go host, prepares modules, compares the same
normalized receipt on each target and runs two offline demonstrations.
A manual invocation can use hosted runner minutes. It never creates
a release or uploads a binary or report. No hosted result has been
recorded in the local matrix. Check the revision and actual runner
environment before recording independent clean-machine evidence.
The optional legacy executable check still needs a trusted native
previous build on each host.

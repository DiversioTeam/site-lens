# Public preview readiness

The development snapshot can be built and tested locally. **Publication
still needs owner decisions** about licensing, source history, branding,
support and signed releases. Public download instructions apply once an
approved release exists.

## Try the local demo

From a source checkout, use the Go toolchain in `go.mod`. If you have a
verified binary, skip the build step.

```sh
go build -o ./site-lens ./cmd/site-lens
./site-lens demo
```

After a first dependency download, use `GOPROXY=off` with the toolchain
already installed for an offline build. The demo starts a temporary
loopback server, creates a new database, crawls the same synthetic
homepage and guide twice and stops the server. It tests a recovered
404 and a repaired title. It verifies both fixes before writing the reports.
The CLI integration test checks the aggregate summary for private markers.

Open the printed `private/technical.html` path to see the detailed report.
The `summary/index.html` file contains aggregates suitable for review.
The separate `diff.json` holds the machine-readable comparison. Keep
the database and detailed report local. Use `--out ./demo-run` with
a fresh directory to choose the destination. The demo deliberately
ignores the user's normal CLI configuration and credentials.

For a release rehearsal, see [the runbook](runbooks/release.md). For
implementation work, see [contributing](../CONTRIBUTING.md) and
[authoring a rule](rule-authoring.md).

## Release review record

This review covers the local candidate based on `fda8690` on 11 December
2026. Repeat the checks against the exact proposed release commit and
all refs selected for public distribution. Keep detailed scanner output
and any sensitive examples in the restricted review workspace.

| Area | Local evidence | Owner decision or outstanding work |
|---|---|---|
| Ownership and license | A root `LICENSE` (MIT, `Copyright (c) 2026 Diversio`) has been staged for owner confirmation. The package collects available root license and notice files for linked Go modules plus the Go license. | Confirm contribution rights, approve the MIT `LICENSE` choice, check module and bundled source obligations, and approve final notices before making the repository public. |
| Design assets | The 18 external-CDN HTML mockups and 18 PNG screenshots previously under `docs/design-reference/` have been removed from the working tree. Only the two text-only Markdown strategy and token documents remain. | Remember that removed mockups remain in prior Git commits if full history is published as-is. |
| Publication boundary | The module path, prior installer defaults and historic documents use an existing owner. The current private installation path is preserved. | Confirm public owner, repository, module namespace, install URLs and support channels. Rehearse a clean checkout outside the parent workspace. |
| History | The earlier all-ref review covered 35 commits and 384 distinct file blobs. Five historical text blobs matched organization-specific or internal-host URL patterns. A webhook-shaped example triggered a historical scanner finding. Its current fixture now uses a reserved example domain. See the [scope inventory](#history-scope-inventory) for the later counts. | Classify the original match privately, rotate it if authentic, review metadata and binary content, then approve the chosen history or authorize a separate clean source export. Never assume a working-tree fix removes old data. |
| Dependencies | A reachable-code scan initially found 22 Go advisories. The local rerun on Go 1.27.5 with updated dependencies returned no findings. | Repeat on the release revision and supported toolchain branches. Review new advisories, transitive notices and dependency changes. |
| Optional tooling | The Playwright worker, Lighthouse fixture lab and optional BAML simulation worker use separate npm lockfiles. All three local npm audits returned zero findings. The binary archives omit Node packages, generated BAML clients and Chromium. | Review license and notice obligations for any source or browser tooling distribution. Recheck pins, browser updates and all fixture suites before release. |
| Distribution | Rehearsal built Linux and macOS packages for amd64 and arm64. A native macOS arm64 installation ran the demo. Local verification checked the four SBOMs, binary digests and unsigned provenance. A separate [translated macOS amd64 replay](portability.md#translated-macos-replay) matched all 35 normalized file hashes on Apple silicon. | Verify native installation and rollback on Intel macOS and both Linux targets, and repeat on clean hosts. Approve a protected signing identity and test consumer verification via an independent trust channel. |
| Governance | Contribution, conduct, disclosure, support, change guidance, and GitHub issue/PR templates are present. | Confirm confidential advisory reporting is enabled on GitHub, name primary and alternate contacts, and verify response coverage before flipping visibility. |
| Quality | Read-only verification (`verify.yml`), portability (`portability.yml`), and pinned workflow security (`workflow-security.yml` with `pinact` and `zizmor`) workflows are configured. | Rehearse hosted CI on an approved repository, set branch protections, review [OpenSSF Scorecard](https://scorecard.dev/) findings and publish benchmark methodology and limitations. |

A clean scanner result addresses patterns recognized in the scanned
material. It cannot settle image rights, consent, personal data, secrets
outside the available refs or incident history. The review did not check
hosted issue attachments, remote workflow logs, release storage, forks
or organization settings. Use the [license guide](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository)
and [project launch checklist](https://opensource.guide/starting-a-project/)
with the appropriate owners.

## History scope inventory

The following counts were observed on 11 December 2026 at 21:23 Toronto
time in a non-shallow checkout based on `fda8690`. Each row counts the
union reachable from that selection. The rows overlap.

| Local Git selection | Commits | Distinct blobs |
|---|---:|---:|
| `HEAD` | 26 | 299 |
| Branches, tags and remote-tracking refs | 27 | 301 |
| All refs including 13 local workspace checkpoint refs | 53 | 479 |

The earlier 35-commit, 384-blob count is reproducible with
`--all --before='2026-12-11 18:56:00 -0500'` on this inventory. The cutoff
filters commit timestamps and cannot reconstruct a past ref list.

At 21:38 Toronto time on the same day, an offline Gitleaks 8.30.1 rerun
confirmed the same 18 refs throughout both scans. The all-ref Git scan
reported 27 scanned commits. Including first-parent merge diffs brought
that number to 40. Both scans found the same single historical match.
Git tree comparisons accounted for the difference from the inventory.
There were 27 ordinary commits with changes, 13 merges with first-parent
changes and 13 ordinary commits whose trees matched their parents.
These checks cover the selected diffs. Binary assets and publication
history still require owner review.

A separate directory scan at 21:39 covered a private snapshot of 521
tracked and non-ignored untracked text files. The selection excluded
18 images, dependency trees and build output. Three initial matches in
synthetic tests were reviewed. After the fixtures switched to generated
test values, a fresh scan returned zero findings. No scanner exceptions
were added. The historical finding remains open.

Use both commands for each selection. Replace `--all` with `HEAD` or
`--branches --tags --remotes` to compare scopes. Decide which specific
refs will be published and repeat the private review on that exact set.

```sh
git rev-list --count --all
git rev-list --objects --no-object-names --all |
  git cat-file --batch-check='%(objecttype)' | sort | uniq -c
```

## Repeatable local verification

```sh
local-ci run --no-github
sh scripts/test-install.sh
go mod verify
go test ./internal/crawl -run='^$' -fuzz='^FuzzRobotsPolicy$' -fuzztime=10s
go test ./internal/crawl -run='^$' -fuzz='^FuzzXMLManifest$' -fuzztime=10s
```

Fuzz targets run their seed corpora during ordinary Go tests and use
no network. Extend the [Go fuzzing](https://go.dev/doc/security/fuzz/)
sessions before a release. Record any minimized regression as a safe,
synthetic fixture.

For a separate maintainer review, install
[govulncheck](https://go.dev/doc/security/vuln/) v1.11.0 and
[Gitleaks](https://github.com/gitleaks/gitleaks) v8.30.1 or reviewed
successors. The Go advisory check uses the public vulnerability database.
Keep private scanner findings out of public logs.

```sh
govulncheck ./...
gitleaks dir --redact=100 --ignore-gitleaks-allow .
gitleaks git --redact=100 --ignore-gitleaks-allow --log-opts=--all .
gitleaks git --redact=100 --ignore-gitleaks-allow \
  --log-opts='--all --full-history --diff-merges=first-parent' .
gitleaks dir --redact=100 --max-archive-depth 2 ./dist
```

A historical finding remains expected until owners resolve the publication
boundary. Review all reachable blobs, tags, authorship metadata and binary
assets in addition to scanner output. Record the candidate digest, date,
scope, reviewer, decisions and follow-up work privately. Do not suppress
a finding merely to obtain a passing check.

## Local conformance tools

The [portability rehearsal](portability.md) checks historical database
shapes, report compatibility, package structure and the compact graph
calculation. Native replay was exercised on one development Mac. The
[quarterly rule review](rule-lifecycle.md) accepts explicit measurements.
Its synthetic examples cannot qualify checks for release enforcement.
Treat the [schedule](scheduling.md), [local desk](release-desk.md),
[site profiles](profiles.md) and [listing reviews](listings.md) as local
capabilities pending the owner decisions above.

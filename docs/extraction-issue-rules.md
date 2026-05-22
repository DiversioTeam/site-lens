# Extraction issue rules

Issue rules turn saved crawl facts into explainable findings.

They do **not** fetch pages, parse HTML, call AI, or mutate the crawl frontier.
They only answer:

```text
"Given the facts we already stored for this run, which deterministic issues exist?"
```

## First principle

A page problem should be reproducible from stored facts.

```text
HTTP bytes ──▶ extraction facts ──▶ issue rules ──▶ persisted findings
             (what is true)       (what matters)   (what reports show)
```

Why this order matters:

- Fetching can fail or return non-HTML.
- HTML extraction can be partial on malformed pages.
- Issue rules should be deterministic and re-runnable.
- Reports need to explain **which rule version** produced a finding.
- Future AI analysis should build on confirmed facts, not replace them.

## Boundary shape

Crawling and issue analysis are adjacent steps, not one tangled package:

```text
cmd/site-lens
    │
    ├─ crawl.Orchestrator
    │     └─ adapter.CrawlStore ──▶ storage saved_pages / links
    │
    └─ adapter.IssueRunner
          ├─ storage.ListPages(run_id)
          ├─ extract.IssueRuleEngine
          │     └─ []IssuePage ──▶ []seo.DetectedIssue
          └─ storage.ReplaceIssuesForRunVersion(...)
                       │
                       ▼
                  issues table
```

The important boundary rule is:

```text
internal/extract does not import internal/storage
internal/crawl does not import internal/extract or internal/storage
```

The adapter maps storage rows into `extract.IssuePage` outside the rule engine.
That keeps rules easy to test and avoids hidden database reads.

Current integration status:

```text
implemented now:  rule engine + issue storage helpers + adapter runner + CLI command
deferred next:    admin/report workflow that presents stored issues
```

## How callers use it

Most callers should use the adapter runner:

```go
result, err := adapter.NewIssueRunner(db).Run(ctx, runID)
if err != nil {
    return err
}
fmt.Printf("%d issues stored with %s\n", result.IssuesInserted, result.RuleVersion)
```

The runner does the boundary mapping for you:

```text
storage.SavedPage ──▶ extract.IssuePage ──▶ seo.DetectedIssue ──▶ storage
```

Do **not** put that logic in `internal/crawl`: crawl owns fetching/scheduling,
not concrete extraction or storage imports.

## CLI usage

A successful `crawl run` now refreshes deterministic issues automatically after
crawl completion:

```bash
site-lens crawl run --max-urls 25 --depth 1 https://example.com
```

The post-crawl path is:

```text
crawl completed
      │
      ▼
saved_pages already stored
      │
      ▼
adapter.IssueRunner.Run(run_id)
      │
      ├─ load saved pages
      ├─ run extraction-issues-v1
      └─ replace issues rows for that rule version
```

Why run it automatically:

- A completed crawl immediately has report-facing findings.
- The issue rows are reproducible from stored facts.
- Replacing by rule version means reruns do not duplicate rows.

To refresh issues for an existing run:

```bash
site-lens crawl issues --run 1
```

Example output shape:

```text
Deterministic issue analysis for run 1
  State:          completed
  Rule version:   extraction-issues-v1
  Pages scanned:  12
  Issues found:   7
  Rows inserted:  7
  By severity:
    warning  7
  By category:
    SEO             5
    Content         2
  By issue code:
    canonical_missing                3
    missing_meta_description         2
    thin_content                     2
```

Inspect stored rows directly while developing:

```bash
sqlite3 /tmp/site-lens.db \
  "select url, issue_code, severity, category, rule_version from issues where run_id = 1 order by id;"
```

## Eligibility gate

Not every URL belongs in metadata/content issue rules.

The engine evaluates only pages that pass this gate:

```text
IssuePage
  ├─ run_id > 0
  ├─ url is not empty
  ├─ status_code is 2xx
  └─ content_type is HTML
       ├─ text/html
       └─ application/xhtml+xml
```

Skipped inputs include:

- DNS failures
- timeouts
- robots-denied URLs
- 404/500 responses
- PDFs/images/CSS/JS
- rows without a URL or run ID

This avoids noisy findings like "missing title" on a failed URL attempt or a PDF.

## Current rule set

Rule version:

```text
extraction-issues-v1
```

| Code | Category | Severity | Why it exists |
|---|---|---|---|
| `missing_title` | SEO | warning | Search snippets and browser tabs rely on titles. |
| `missing_meta_description` | SEO | warning | Descriptions help search/result summaries and reports. |
| `missing_h1` | SEO | warning | H1 is a simple page-topic signal. |
| `noindex_robots_meta` | SEO | warning | A crawlable page marked noindex may be intentionally or accidentally hidden from search. |
| `canonical_missing` | SEO | warning | Canonical facts are needed for duplicate/variant analysis. |
| `canonical_invalid` | SEO | warning | Canonical URLs must be absolute HTTP(S) facts. |
| `thin_content` | Content | warning | Pages with very little extracted text may not answer a search intent. |
| `duplicate_title` | Content | warning | Reused titles make pages harder to distinguish. |
| `duplicate_meta_description` | Content | warning | Reused descriptions weaken page-specific summaries. |

## Thin-content fallback

Text extraction may return no usable body text. That can mean several things:

```text
empty page
JS-only page
malformed HTML
content hidden in unsupported markup
extractor limitation
```

So the thin-content rule requires a text signal before it fires:

```text
word_count > 0 OR text_hash != ""
```

Then it compares `word_count` to the default threshold:

```text
DefaultThinContentWordThreshold = 300
```

This means:

```text
no text signal       ──▶ do not call it thin yet
42 extracted words   ──▶ thin_content
500 extracted words  ──▶ no thin_content
```

Future rules can add a separate "text extraction unavailable" issue if we store
an explicit extraction status.

## Duplicate detection is grouped, not pairwise

Duplicate title/meta-description rules should not compare every page to every
other page.

Instead, they normalize a comparable key and group pages once:

```text
" Shared   Title " ──▶ "shared title"
"shared title"     ──▶ "shared title"
"Unique"           ──▶ "unique"
```

Then any group with more than one eligible page emits a duplicate issue for each
page in that group.

Why this matters:

```text
O(n) grouping beats O(n²) pairwise string similarity
```

This keeps the first deterministic duplicate pass cheap and predictable.

## Storage semantics

Issues are stored as report facts:

```text
issues
  ├─ run_id
  ├─ page_id (optional, points at saved_pages)
  ├─ url
  ├─ severity
  ├─ category
  ├─ issue_code
  ├─ issue_title
  ├─ details
  └─ rule_version
```

For deterministic reruns, prefer:

```go
inserted, err := db.ReplaceIssuesForRunVersion(runID, engine.RuleVersion, issues)
```

That operation does this atomically:

```text
DELETE existing issues for (run_id, rule_version)
INSERT replacement issues
COMMIT
```

Why replace by rule version:

- Re-running the same deterministic rules should not duplicate findings.
- Historical findings from a different rule version can remain comparable.
- Reports can explain why output changed after a rule-version bump.

## Storage validation

`internal/storage/issue.go` validates issue payloads before insert.

Required fields:

```text
run_id > 0
url != ""
issue_code != ""
issue_title != ""
severity is one of: error, warning, info
category is one of: SEO, Technical, Content, Mobile, Accessibility, Social, Performance
page_id is nil or > 0
```

This is intentionally strict. Invalid issue rows become confusing report data,
so storage rejects them early.

## Fixtures for rule tests

Issue-rule fixtures live beside extractor fixtures in `testdata/html/`; see
`testdata/html/README.md` for the fixture map and naming guidance:

```text
missing-title.html
noindex.html
canonical-invalid.html
```

Use these when the rule depends on real extraction behavior:

```text
HTML fixture ──▶ extractor facts ──▶ IssuePage ──▶ issue rule
```

Use small inline `IssuePage` values when the test is only about rule-engine
grouping or eligibility logic.

## How to add a new rule

Use this checklist:

1. Decide eligibility first.
2. Add or reuse a stable issue code.
3. Pick `severity` and `category` from typed constants in `pkg/seo`.
4. Make the detail string specific and measurement-based.
5. Add tests for:
   - rule fires
   - rule does not fire
   - non-eligible pages are skipped
6. Update this doc and `docs/extraction-pipeline.md` if behavior changes.
7. Bump `DefaultIssueRuleVersion` if reports would change meaningfully.

Example shape:

```go
if precondition && page.SomeFact == "" {
    issues = append(issues, e.issue(page,
        seo.IssueWarning,
        seo.IssueCategorySEO,
        "stable_issue_code",
        "Human-readable title",
        "measurement=value",
    ))
}
```

Avoid rules that:

- re-fetch URLs
- parse raw HTML again
- read from SQLite internally
- rely on AI/LLM inference
- need O(n²) whole-corpus comparisons

## How to verify changes

Focused checks:

```bash
go test ./internal/extract ./internal/storage -count=1
```

Full project checks:

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
```

Boundary checks:

```bash
rg --glob '*.go' '^\s*(import\s+)?["`]\.\.?' . || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/storage"' internal/crawl || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/extract"' internal/crawl || true
go list ./... >/dev/null && echo "import graph ok"
```

Expected:

```text
import graph ok
```

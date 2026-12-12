# Author a deterministic rule

Use a synthetic failing page, a passing page and a case where the evidence
is unavailable. Give the reader a direct way to reproduce the finding and
verify the repair.

## Start with evidence

Inspect `site-lens crawl rules --rule missing_h1` and the corresponding
definition in [issues.go](../internal/extract/issues.go). Before creating a
code, document the supported page types, exclusions, evidence sources and
the action a user can take. A missing field and an unobserved field may
require different results. Identify when a recommendation is subjective.
Do not treat a guessed ranking effect as an observed defect.

## Implement and test

1. Add a small synthetic fixture in [testdata/html](../testdata/html/README.md).
   Use `httptest` when a rule depends on headers, redirects, robots or a
   second document. Include the expected behavior on a historical snapshot.
2. Prefer an existing extraction fact. If a new fact is necessary, add a
   typed field in `pkg/seo`, capture it during extraction or fetching, and
   update [storage validation](storage-json-payloads.md) and the adapter.
   Use an additive migration and keep a distinct unknown state for old data.
3. Add a stable issue code, title, scope, severity, category, explanation,
   remediation steps and evidence fields. Implement eligibility and
   evaluation as deterministic functions of stored evidence. Do not issue
   requests, call a model, read wall-clock time or query SQLite in a rule.
4. Verify the denominator and scope in `internal/report/evidence.go`.
   For grouped findings, keep stable subject and target identities in
   `internal/report/compare.go`. Test both a successful retest and loss
   of evidence after a budget reduction.
5. Test stored, scoped and read-only evaluations through the adapter. Bump
   the extraction rule version when semantics change. Document the data
   and compatibility impact in [the rule guide](extraction-issue-rules.md)
   and [changelog](../CHANGELOG.md).

```sh
go test -race ./internal/extract ./internal/storage ./internal/adapter ./internal/report ./cmd/site-lens
go vet ./...
bash scripts/check-constraints.sh
```

Include both examples and counterexamples in review. A high-severity check
needs evidence of a material problem and a documented false-positive review.
Heuristic editorial checks should remain advisory.

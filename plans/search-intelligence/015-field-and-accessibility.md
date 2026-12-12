# 015 · Add experience and accessibility evidence

## Goal

Distinguish measured user experience, repeatable lab diagnostics and manual accessibility review.

## Dependencies

[013](013-rendered-parity.md), [009](009-search-imports.md)

## Scope

- Includes optional browser integrations, `internal/analytics`, `internal/report`.
- Excludes claims of full accessibility compliance.

## Checklist

- [x] Import field metrics with collection window, p75, form factor, URL or origin scope and sample availability. Retain missing data explicitly.
- [x] Run Lighthouse CI on fixed template samples with repeated traces and median lab budgets. Tie regressions to images, scripts, layout shifts and blocking resources.
- [x] Run axe-core against initial and interactive fixture states. Map checks to WCAG 2.2, preserve needs-review cases, deduplicate component errors and include keyboard, focus, zoom, screen-reader and form checks for humans.

## Tests

- [x] Run `go test -race ./internal/analytics ./internal/report`.
- [x] Compare synthetic mobile and desktop field rows, origin fallback and absent data. Test local modal, hidden label, missing dimensions and layout-shift fixtures.

## Completion Criteria

- [x] Reports label methodology and coverage. A good lab result never overwrites failed or unknown field evidence or manual checks.

## Verification record

[Experience guide](../../docs/experience.md) · Two local lab rehearsals each captured three Lighthouse trials on two templates and four axe states. Median synthetic CLS was 0 on the control and 0.215 on the shifted page. Real-world performance requires separate field evidence.

# 006 · Evaluate AI access by path and purpose

## Goal

Give publishers a policy matrix that respects deliberate search, user retrieval, grounding and training choices.

## Dependencies

[003](003-scope-and-robots.md), [005](005-effective-indexing.md)

## Scope

- Includes `internal/crawl`, `internal/config`, `internal/adapter`, `internal/report`.
- Excludes impersonating crawlers or changing provider settings.

## Checklist

- [x] Separate automated search, training and user-request roles in seed-path checks. Treat failed policy retrieval as unknown and keep intentional training exclusions and missing optional guides score-neutral.
- [x] Create a dated registry from the [measurement guide](../../docs/search-and-ai-measurement.md), separating actual request agents from policy-only tokens. Pin sources, purpose, applicability and precedence.
- [x] Evaluate exact origin, escaped path and query across priority URLs from the stored snapshot. Include inherited and owner-reported controls with source and freshness.
- [x] Implement wanted, excluded and unspecified owner intent per route family. Report unexpected denial and unexpected permission. Make training choices and missing optional guides neutral by default.
- [x] Add current and preview views for the shared preference proposal and Bing transition. Keep old policy versions replayable. Emit registry review reminders.

## Tests

- [x] Run `go test -race ./internal/crawl ./internal/extract ./internal/adapter ./internal/report`.
- [x] Test root allowed with guide blocked, permitted search with denied training, unknown property setting and simulated dates before and after policy transitions.

## Completion Criteria

- [x] All fixture decisions identify scope, source and purpose. Changing only an expected training opt-out cannot reduce health.

# 013 · Compare raw and rendered pages

## Goal

Show whether important text, links or directives change after JavaScript executes.

## Dependencies

[003](003-scope-and-robots.md), [005](005-effective-indexing.md)

## Scope

- Includes optional Playwright worker, `internal/adapter`, `internal/report`.
- Excludes executing arbitrary site workflows or requiring a browser for core commands.

## Checklist

- [x] Define a versioned worker protocol for selected templates, fixed browser versions, viewport, language, resource limits, wait conditions and bounded diagnostics.
- [x] Enforce scope across subrequests, isolate browser state, disable downloads and actions, and prevent storage of cookies or sensitive captures. Keep raw evidence immutable.
- [x] Diff title, canonical, meta robots, main text, links, media and structured data. Distinguish timeout, consent, empty shell, hydration error and useful enhancement.

## Tests

- [x] Run `go test -race ./internal/adapter ./internal/report ./cmd/site-lens`.
- [x] Replay local SSR, CSR, hydration mismatch, consent overlay and timeout fixtures in a pinned browser. Repeat with no worker installed.

## Completion Criteria

- [x] Raw reports work offline. Render failures are unknown and never overwrite the original response.

## Verification record

[Rendering guide](../../docs/rendering.md) · The opt-in Playwright fixture covers 12 sample pages plus timeout, missing worker and HTTP-only replay. It also opens both reports offline at four viewport widths.

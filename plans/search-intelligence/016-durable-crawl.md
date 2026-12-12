# 016 · Scale and resume a bounded crawl

## Goal

Finish large permitted crawls predictably across interruptions.

## Dependencies

[003](003-scope-and-robots.md), [004](004-response-history.md), [007](007-discovery-and-canonicals.md)

## Scope

- Includes `internal/crawl`, `internal/storage`, `internal/adapter`, `cmd/site-lens`.
- Excludes distributed workers.

## Checklist

- [x] Persist frontier, seen identities, queue order, parent, budget, cache and attempt state atomically. Guard resume with an effective configuration hash and explicit paused state.
- [x] Implement bounded per-origin workers with deterministic admission and reporting order, crawl delay, Retry-After handling, backpressure, clock injection and cancellation.
- [x] Detect facet and calendar growth. Set limits by parameter family and template. Add conditional revalidation with evidence provenance and a full-crawl fallback.
- [x] Stream writes and exports. Measure memory, database growth, lock time, throughput and slow joins on fixed 1k, 10k and 100k graph fixtures.

## Tests

- [x] Run `go test -race ./internal/crawl ./internal/storage ./internal/adapter ./cmd/site-lens`.
- [x] Compare interrupted and uninterrupted graph and finding hashes, including an interrupted transaction, a changed config, a 304 and a rate-limited origin.

## Completion Criteria

- [x] Repeated runs share semantic results within the same fixture budget, no page is silently dropped and every stop reason is queryable.

## Verification record

- [Durable pauses](../../docs/crawl-resume.md) use a completed attempt
  or batch boundary and an atomic paused-state transition. The tests
  compare ordered requests, graph evidence, finding hashes and budgets
  across two resumes. A hard process kill can leave a running job and
  requires a fresh crawl.
- [Worker admission](../../docs/crawl-workers.md) is opt-in and permits
  one page at a time per independent hostname. Synchronization barriers,
  an injected policy clock and Go virtual time exercise backpressure,
  ordering, retry timing and cancellation.
- [Growth controls](../../docs/crawl-growth.md) preserve owner priorities.
  [Conditional requests](../../docs/conditional-crawls.md) reuse complete
  direct HTML only with matching strong validators. Retry and offline
  export tests preserve wire history and source run IDs.
- [Link streaming](../../docs/link-export.md), [storage](../../docs/crawl-scale.md),
  [checkpoint](../../docs/checkpoint-scale.md) and [graph](../../docs/graph.md#reproduce-the-checks)
  tests cover independent costs on synthetic inputs. Full reports and
  rule evaluation still materialize run data. Production throughput and
  long lock waits require separate measurement.

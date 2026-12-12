# 019 · Evaluate observed and simulated AI answers

## Goal

Assess citations and factual accuracy across repeated questions while keeping simulations isolated.

## Dependencies

[010](010-question-benchmark.md), [014](014-entity-validation.md), [018](018-outcome-analysis.md)

## Scope

- Includes asynchronous BAML worker, `internal/adapter` and optional observation imports.
- Excludes automatic publication or unsanctioned collection.

## Checklist

- [x] Freeze question sets, languages, acceptable evidence and a holdout. Accept recorded responses from permitted sources with exact surface, date, provider, model and retrieval mode.
- [x] Implement an opt-in typed BAML worker with a static-core compatibility test. Redact inputs and enforce budgets, timeouts, cancellation, retry logs, versioned artifacts and no tools for untrusted content.
- [x] Separate mention, source rank, citation support, correctness and abstention. Require cited evidence spans and human adjudication of uncertain cases. Compare against deterministic baselines.
- [x] Publish sample sizes, failures, cost, repeat variability and uncertainty by independent intent. Suppress aggregates for incompatible surfaces.

## Tests

- [x] Run `go test -race ./internal/adapter ./internal/report ./cmd/site-lens`.
- [x] Use recorded trials with unsupported claims, counterexamples, adversarial text, budget exhaustion and a provider outage. Confirm core CGO_ENABLED=0 build.

## Completion Criteria

- [x] The audit completes with the worker absent. No model judgment can change a factual finding or silently count as observed search visibility.

## Verification record

[Recorded answers](../../docs/answers.md) are bound to a frozen panel
and grouped by observation context. The core uses saved evidence and
human labels independently. [The optional worker](../../docs/answer-worker.md)
generates a typed TypeScript client outside the Go build. A static CLI
test and loopback BAML test exercise timeouts, retries, cancellation,
budget stops, invented quotes, hidden text and inert untrusted excerpts.
The example's 11 trials are synthetic. No external model or public
visibility measurement was used.

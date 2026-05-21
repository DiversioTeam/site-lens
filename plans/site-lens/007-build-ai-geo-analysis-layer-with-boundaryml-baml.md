# 007 - Build AI/GEO analysis layer with BoundaryML/BAML

## Goal

Add a scalable AI/GEO analysis subsystem that uses BoundaryML/BAML for typed prompt functions, provider abstraction, retries, fallbacks, and generated Go clients.

## Dependencies

- Requires: 003, 004, 005, 006
- Blocks: 010, 011, 013

## Scope

**In scope:**
- BAML function architecture
- Async AI job model
- Page/site/report-level AI outputs
- Cost/version tracking
- Trust labeling and safe presentation

**Out of scope:**
- Inline per-page LLM calls during fetch
- Hard dependence on one provider
- Fully autonomous remediation actions

## Checklist

- [ ] Catalogue the AI/GEO outputs worth preserving from python-seo-analyzer: entity, credibility/N-E-E-A-T-T, conversation readiness, cross-platform presence, and recommendations.
- [ ] Adopt BAML as the default way to define prompt functions, structured schemas, retry policies, and fallback client strategies.
- [ ] Design how generated BAML Go clients are built, stored, refreshed, and imported by the Go service.
- [ ] Define a provider strategy that can route across Anthropic, OpenAI, Gemini, or future providers behind BAML configuration.
- [ ] Build an asynchronous AI job model separate from crawl execution.
- [ ] Propagate context, cancellation, and time-budget semantics cleanly from CLI/UI job orchestration into BAML-backed analysis workers.
- [ ] Decide when AI runs on every page versus sampled or priority pages only.
- [ ] Store BAML function identifiers, schema versions, model/provider metadata, timestamps, and token/cost metadata.
- [ ] Add failure handling for provider outages, retries, partial completion, and fallback-path tracing.
- [ ] Define UI/report trust labels so AI outputs are clearly marked as inferred or recommended rather than confirmed crawl facts.

## Tests

- [ ] Run AI enrichment on a known crawl and verify results persist independently from crawl records.
- [ ] Simulate provider failure and verify crawl workflows still succeed while AI jobs degrade gracefully.
- [ ] Simulate BAML retry/fallback behavior and verify the actual satisfying client/provider/model is recorded.
- [ ] Simulate cancellation/timeouts and verify BAML-backed jobs stop cleanly without corrupting run state.
- [ ] Verify throughput does not collapse when many pages are queued for enrichment.
- [ ] Verify repeated AI runs on the same crawl can be versioned and compared cleanly.

## Completion Criteria

- [ ] The product has a durable AI/GEO subsystem rather than a bolt-on flag.
- [ ] Provider lock-in is avoided.
- [ ] BAML function versions, prompts/schemas, costs, and outputs are traceable per run.
- [ ] Cancellation and timeout behavior are explicit and reliable.
- [ ] AI enrichment improves the product without turning the crawler into a slow prompt runner.

## Notes

- BoundaryML/BAML should solve the right problems for us, but only if it remains asynchronous, traceable, and operationally separated from page fetching.

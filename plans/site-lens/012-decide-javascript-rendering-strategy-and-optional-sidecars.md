# 012 - Decide JavaScript rendering strategy and optional sidecars

## Goal

Choose a realistic JavaScript-rendering approach that supports the product without forcing the whole architecture into browser-automation complexity.

## Dependencies

- Requires: 003, 005
- Blocks: 013

## Scope

**In scope:**
- Rendering strategy decision
- Sidecar/worker model considerations
- API boundary between crawl core and rendering workers
- Fallback behavior when JS rendering is unavailable

**Out of scope:**
- Full browser farm architecture
- Parity with every existing Playwright edge case in v1

## Checklist

- [ ] Decide whether v1 ships with no JS rendering, limited JS rendering, or optional JS rendering.
- [ ] Compare pure-Go options versus a sidecar/worker model such as Playwright-based rendering.
- [ ] Define a renderer interface so the core crawler can request rendered HTML without becoming coupled to one implementation.
- [ ] Define fallback behavior when JS rendering is disabled or unavailable.
- [ ] Define how rendering mode is recorded in crawl results and reports.
- [ ] Define cost/performance implications for scheduled and large-site runs.

## Tests

- [ ] Run representative dynamic pages through the chosen approach and verify extraction still works.
- [ ] Verify crawl results clearly indicate whether a page was HTTP-only or JS-rendered.
- [ ] Verify disabling JS rendering does not break the core CLI/admin/report workflow.

## Completion Criteria

- [ ] The JS rendering decision is explicit and documented.
- [ ] The crawl core remains decoupled from browser implementation details.
- [ ] Rendering strategy can evolve later without re-architecting the whole product.

## Notes

- JS rendering should remain optional infrastructure, not the defining trait of the system.

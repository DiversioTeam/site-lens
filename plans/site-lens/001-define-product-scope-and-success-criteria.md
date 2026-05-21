# 001 - Define product scope and success criteria

## Goal

Define the Site Lens product boundary, user types, and success criteria so the new GitHub project starts with a disciplined scope rather than becoming a vague rewrite of multiple existing tools.

## Dependencies

- Requires: None
- Blocks: 002, 003, 004, 005, 007, 008, 009, 010

## Naming

- Product: **Site Lens**
- Repo/module: `site-lens`
- CLI: `site-lens`
- Robots User-Agent token: `SiteLens`

## Scope

**In scope:**
- Product north star and problem statement
- User personas and primary workflows
- V1, near-term, and deferred capabilities
- Success metrics for CLI, admin UI, reports, AI/GEO, and future local modules

**Out of scope:**
- Final pricing / packaging strategy
- Full BrightLocal feature parity
- Detailed visual design tokens

## Checklist

- [ ] Define the three primary user types: technical operator, non-technical admin/reviewer, and stakeholder/report consumer.
- [ ] Define the product capability families: technical crawl/audit core, AI/GEO analysis, and future local SEO operations.
- [ ] Decide which workflows are hard requirements for v1: init project, run crawl, compare runs, generate package, open reports, review AI output.
- [ ] Explicitly list which capabilities are deferred: citation fulfillment, review campaigns, broad enterprise auth, and similar expansion items.
- [ ] Define what “CLI-first” means in practice, including which workflows must work fully without a running server.
- [ ] Define measurable success criteria for v1 so the project can be declared usable before every future module ships.

## Tests

- [ ] Walk through each persona and verify there is a clear v1 workflow for them.
- [ ] Review the v1 scope and verify it can be implemented without becoming a BrightLocal clone.
- [ ] Verify the product definition includes AI/GEO and local-SEO boundaries without conflating them with the crawler core.

## Completion Criteria

- [ ] A new engineer can explain exactly what the product is and what it is not.
- [ ] The v1 boundary is concrete enough to guide architecture and repo setup.
- [ ] Success criteria exist for both CLI and admin usage.

## Notes

- LibreCrawl contributes the strongest current workflow patterns: projects, runs, comparisons, and packaged reports.
- python-seo-analyzer contributes useful AI/GEO analysis concepts.
- BrightLocal contributes a modular long-term local SEO operations direction, not a literal v1 target.

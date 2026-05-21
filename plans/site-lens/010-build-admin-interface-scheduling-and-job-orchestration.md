# 010 - Build admin interface, scheduling, and job orchestration

## Goal

Provide a non-technical admin interface that can launch, monitor, compare, schedule, and review crawls and AI jobs without inheriting the current session-bound architecture.

## Dependencies

- Requires: 002, 003, 004, 005, 006, 007, 008, 009
- Blocks: 011, 013

## Scope

**In scope:**
- Admin IA and screens
- Background run orchestration
- Server-side settings
- Scheduling
- Progress presentation
- AI job monitoring
- Future local-module placeholders

**Out of scope:**
- Enterprise SSO
- Public SaaS billing/tenant complexity

## Checklist

- [ ] Design the admin screens for dashboard, projects, sites, runs, comparisons, reports, AI jobs, schedules, and settings.
- [ ] Keep settings and orchestration state server-side rather than in browser-local persistence.
- [ ] Ensure background crawls and AI jobs survive page refresh, browser closure, and user logout.
- [ ] Define progress semantics so non-technical users can understand what every number means.
- [ ] Define run-state semantics so paused/stopped/failed/completed states are explicit and never guessed from page counts.
- [ ] Define how confirmed crawl findings, AI recommendations, and future local-SEO views remain clearly separated.
- [ ] Define how scheduled runs are created, surfaced, retried, and alerted on.
- [ ] Define simple role distinctions if needed: admin, operator, reviewer.

## Tests

- [ ] Start a crawl from the UI, refresh the browser, and verify progress remains accurate.
- [ ] Start a crawl, close the browser, reopen later, and verify run history is intact.
- [ ] Launch an AI job from the UI and verify it can be monitored independently of crawl execution.
- [ ] Verify the UI can explain why a run history count may differ from saved-page count when error-only attempts exist.
- [ ] Verify a non-technical reviewer can tell the difference between confirmed crawl facts and AI-generated recommendations.

## Completion Criteria

- [ ] A non-technical user can complete the core workflow from the admin UI.
- [ ] UI state is durable and server-truthful.
- [ ] Scheduling and background work are inspectable and reliable.

## Notes

- This task should explicitly avoid the current Flask/browser-session model and localStorage dependence.
- It should also fix the kind of status ambiguity seen in the current app, where a non-running crawl with saved pages can be presented as “completed” even if it was actually stopped or failed.

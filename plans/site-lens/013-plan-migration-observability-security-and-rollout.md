# 013 - Plan migration, observability, security, and rollout

## Goal

Define how the new GitHub project will be installed, tested, observed, secured, and rolled out without depending on the legacy Python app for normal use.

## Dependencies

- Requires: 003, 004, 005, 006, 007, 008, 009, 010, 011, 012
- Blocks: None

## Scope

**In scope:**
- Install story
- Migration/import strategy
- Security/config handling
- Observability and diagnostics
- Smoke tests
- Rollout/cutover criteria

**Out of scope:**
- Full commercial operations policy
- Enterprise compliance programs

## Checklist

- [ ] Define installation flows for local users, team/server users, and CI environments.
- [ ] Define how secrets are handled for providers, publishing, and future external integrations.
- [ ] Decide whether existing LibreCrawl history in `data/users.db` is imported, partially migrated, or treated as read-only legacy data.
- [ ] Decide whether any python-seo-analyzer outputs are imported or simply reimplemented cleanly.
- [ ] Define observability: structured logs, job traces, run diagnostics, metrics, and failure visibility.
- [ ] Distinguish process-level metrics from per-job/run metrics so memory, speed, and progress remain truthful in a multi-job server.
- [ ] Define security boundaries for admin access, report publishing, provider credentials, and background jobs.
- [ ] Build a smoke-test workflow covering crawl, compare, package, UI review, and optional AI analysis.
- [ ] Define cutover criteria for when the new GitHub project becomes the primary tool.

## Tests

- [ ] Install the tool on a clean machine or container and run a sample crawl.
- [ ] Create a new project and verify the dated report package directory is created correctly.
- [ ] Run the smoke-test workflow end-to-end.
- [ ] Verify AI/GEO mode can be enabled without making the core installation path unusable.
- [ ] Verify observability can explain both process health and individual run health in the same deployment.
- [ ] Verify the rollout plan does not require the old Python app to stay active for normal use.

## Completion Criteria

- [ ] A new user can install and run the product without Python-specific setup.
- [ ] Historical-data handling is explicit and non-destructive.
- [ ] Security, observability, and rollout concerns are documented well enough for a real project launch.

## Notes

- This task should be what turns a strong architecture plan into a GitHub project that a team can actually execute.
- One lesson from the current code: process-level memory monitoring is not the same thing as trustworthy per-run observability when multiple jobs can exist.

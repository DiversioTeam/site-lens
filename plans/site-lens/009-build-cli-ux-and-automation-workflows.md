# 009 - Build CLI UX and automation workflows

## Goal

Design and implement the CLI so it is a first-class operator surface for running, comparing, packaging, and automating audits.

## Dependencies

- Requires: 002, 003, 004, 005, 006, 007
- Blocks: 011, 013

## Scope

**In scope:**
- Command tree
- Output hierarchy
- Progress semantics
- Exit codes
- Project initialization
- Automation/scripting ergonomics

**Out of scope:**
- TUI-only interface
- Browser-only workflows

## Checklist

- [ ] Define the top-level command tree: project, site, crawl, compare, report, serve, schedule, and AI-related commands.
- [ ] Define the CLI output language so progress, success, warnings, errors, and summaries are visually consistent.
- [ ] Ensure CLI metrics clearly distinguish discovered URLs, attempts, saved pages, failures, and run states.
- [ ] Ensure CLI status output can explain differences between history counts, saved-page counts, and error-only attempts.
- [ ] Define machine-friendly output formats (JSON, maybe NDJSON) for scripting and CI usage.
- [ ] Define how BAML-backed AI analysis is launched, monitored, and summarized from the CLI.
- [ ] Define how report packages are opened, exported, and optionally published from the CLI.

## Tests

- [ ] Walk through a full operator flow: init project → run crawl → compare runs → generate package → open report.
- [ ] Verify the CLI can be used non-interactively in scripts and CI.
- [ ] Verify the CLI can surface paused/stopped/failed/completed states truthfully rather than inferring them from page counts.
- [ ] Verify the CLI output hierarchy matches the product’s UI/report language rather than feeling like a separate tool.

## Completion Criteria

- [ ] The CLI is a complete primary workflow surface, not an afterthought.
- [ ] The CLI is automation-friendly and trustworthy.
- [ ] The CLI and UI clearly feel like one product.

## Notes

- This task should encode the best ideas from the current wrapper scripts into a real product CLI.
- It should also correct one of the current UX problems: ambiguous counters and status labels that force users to guess what a run actually did.

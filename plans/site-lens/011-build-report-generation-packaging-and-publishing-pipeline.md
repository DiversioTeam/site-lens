# 011 - Build report generation, packaging, and publishing pipeline

## Goal

Make dated report packages, visual stakeholder reports, technical plans, comparisons, and optional publishing first-class outputs of the new project.

## Dependencies

- Requires: 002, 004, 005, 006, 007, 009, 010
- Blocks: 013

## Scope

**In scope:**
- Report package layout
- Stakeholder report generation
- Technical plan generation
- Comparison outputs
- `current` pointer handling
- Optional publish hooks

**Out of scope:**
- CMS auto-remediation
- Fully dynamic hosted reporting portal

## Checklist

- [ ] Define the dated report package layout under `projects/<slug>/reports/YYYY-MM-DD/`.
- [ ] Ensure each package includes raw crawl data, comparison context when available, stakeholder HTML, technical-plan HTML, and provenance metadata.
- [ ] Define how AI/GEO sections are inserted into reports with clear trust labeling.
- [ ] Define how future local SEO sections can be added without turning every report into a local-only report.
- [ ] Define stable regeneration commands so the same run can regenerate the same package later.
- [ ] Define optional publish flows for shareable URLs while keeping local package generation the default.

## Tests

- [ ] Generate a package twice from the same run and verify stable meaningful outputs.
- [ ] Compare two known runs and verify the diff can explain coverage, issue, and 404 changes clearly.
- [ ] Open a package without the application running and verify it is still useful to reviewers.
- [ ] Verify AI sections are clearly attributed to BAML function/version metadata.

## Completion Criteria

- [ ] Report packages are reproducible first-class product outputs.
- [ ] Dated packages and `current` pointers work cleanly.
- [ ] Stakeholder and technical outputs can both be regenerated from stored run data.

## Notes

- The current manual report rebuild process should disappear into a formal pipeline.

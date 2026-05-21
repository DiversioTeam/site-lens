# 003 - Design repository structure, runtime boundaries, and build tooling

## Goal

Define how the `site-lens` GitHub project is physically organized so the Go application, BAML definitions, generated clients, tests, and report assets coexist cleanly.

## Dependencies

- Requires: 001
- Blocks: 004, 005, 007, 009, 010, 011, 013

## Naming

- Product: **Site Lens**
- Module: `github.com/DiversioTeam/site-lens`
- CLI package: `cmd/site-lens`
- Local config/data directory: `~/.site-lens`

## Scope

**In scope:**
- Repo layout
- Go package boundaries
- BAML module placement
- Generated client location
- Build/test tooling
- Dev workflow and CI/CD assumptions

**Out of scope:**
- Production Kubernetes/deployment manifests
- Multi-repo org strategy

## Checklist

- [ ] Define the top-level repository layout: cmd/, internal/, pkg/, web/, baml/, migrations/, testdata/, docs/, and project-output conventions.
- [ ] Decide which packages are core domain logic versus optional adapters.
- [ ] Decide where BAML files live and where generated Go clients are emitted.
- [ ] Define the build workflow for local dev, CI, and release packaging.
- [ ] Define the code-generation workflow so BAML clients stay in sync with versioned prompt functions.
- [ ] Define boundaries so the core Go service does not depend on the web UI package and the CLI does not depend on browser state.

## Tests

- [ ] Review the repo layout and verify each major subsystem has a clear home.
- [ ] Verify generated BAML code has a predictable place in the repo and can be regenerated repeatably.
- [ ] Verify the proposed structure supports both a single-binary app and optional sidecars.

## Completion Criteria

- [ ] The new repository structure is clear enough to scaffold immediately.
- [ ] Codegen, build, and release workflows are conceptually mapped before implementation starts.
- [ ] The runtime boundaries reduce the risk of repeating the current tightly-coupled Python app model.

## Notes

- This task should end with a directory tree and build conventions that future contributors can follow without guesswork.

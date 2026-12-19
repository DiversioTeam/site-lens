## Summary

<!-- Describe what changed and why. -->

## Compatibility & Scope

- [ ] Keeps `site-lens` standalone (`CGO_ENABLED=0`, pure-Go SQLite, zero external CDN assets in offline HTML reports)
- [ ] Preserves package dependency boundaries documented in `AGENTS.md`
- [ ] Uses company-neutral, synthetic fixtures and offline tests (no live network dependencies, no committed `*.db` files, no private data)
- [ ] Updates relevant documentation, schemas, or CLI help if user-facing behavior changed

## Verification

<!-- List the exact checks run locally (e.g., `local-ci run --no-github`, `go test -race ./...`, `sh scripts/test-install.sh`). -->

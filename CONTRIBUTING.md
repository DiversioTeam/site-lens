# Contributing to Site Lens

Start with [the offline demo](docs/public-preview.md#try-the-local-demo),
the [architecture](docs/architecture/overview.md) and the
[rule author guide](docs/rule-authoring.md). During private development,
coordinate changes with the maintainers. Public contributions will open
after the project has a license and an approved contribution policy.

## Report a problem

For a suspected security defect, follow [SECURITY.md](SECURITY.md).
For an ordinary bug, provide the CLI version, OS and architecture, exact
command with safe arguments, a synthetic input, the expected result and the
observed result. Mention any budget, scope, profile or version mismatch.
A minimal loopback fixture is more useful than a full crawl dump. Remove
URLs, query strings, private text, access tokens and analytics data.
Review [aggregate exports](docs/shareable-reports.md) before attaching one.

## Prepare a change

1. Keep one outcome per change. Include a failing fixture or a documented
   rationale for behavior changes. Corrections to docs, localized examples,
   accessibility cases and reproducibility reports are welcome.
2. Preserve the standalone CLI, pure-Go SQLite, additive migrations,
   dependency boundaries and company-neutral examples. Keep tests offline.
   Follow [AGENTS.md](AGENTS.md) for package boundaries and local commands.
3. Run the [local gates](docs/quality/gates.md). Without the local runner,
   use the individual Go and shell commands listed there. For changes to
   distribution, also run `sh scripts/test-install.sh` and follow the
   [build-only rehearsal](docs/runbooks/release.md#local-rehearsal).
4. Explain the previous behavior, changed behavior and compatibility impact.
   Include the checks run, relevant rule or schema version changes and any
   remaining limitations. Do not include live databases, personal data,
   tracking details or proprietary design material.

## Review and governance

Maintainers review proposed changes, request reproducible evidence for
new rules, resolve scope disputes and approve releases. Explain decisions
that change default risk levels, data collection, schema compatibility,
scoring, networking or dependencies in a public design note once publication
opens. A reviewer should be able to repeat every check without private
credentials. Contributors and reviewers follow the
[code of conduct](CODE_OF_CONDUCT.md). Changes that affect the project's
ownership, licensing or release authority require approval from the owners.

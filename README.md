# Site Lens

**Crawl a site, find what changed, and verify the fix.**

Site Lens audits technical SEO, accessibility and AI search from the command
line. A single Go binary records status codes, links and structured data in
SQLite. Compare two crawls to see what broke, what recovered and what still
needs a retest.

<picture>
  <source media="(max-width: 600px)" srcset="docs/assets/verified-repairs-small.svg">
  <img src="docs/assets/verified-repairs.svg" alt="Two verified repairs from the local demo. The homepage gained a title and the guide went from HTTP 404 to 200.">
</picture>

## Try it locally

If you already have the binary, run **`site-lens demo`**.
To build from source, use Go 1.26.12 or newer.

```sh
go build -o ./site-lens ./cmd/site-lens
./site-lens demo
```

The demo crawls a temporary two-page site twice, verifies the repairs above
and prints the paths to the HTML reports. The first build may download
dependencies. The demo runs offline without an account or API key.

## Audit your site

Choose a site you have permission to crawl. Start small and use the run ID
printed by the first command in place of `1`.

```sh
./site-lens crawl run https://example.org/ --max-urls 50 --depth 2
./site-lens report generate --run 1 --out ./first-report --read-only
```

Open **`technical.html`** for affected URLs and suggested fixes, or
**`stakeholder.html`** for coverage and trends. Each report also includes
JSON and Markdown. Keep detailed reports and the local SQLite database
private. Use the [aggregate export](docs/shareable-reports.md) when sharing.

## What can I check?

| Question | Start here |
| --- | --- |
| Can someone get from the homepage to a key page? | [Trace paths and try proposed links](docs/graph.md) |
| Can search and AI crawlers read that page? | [Check indexing](docs/extraction-issue-rules.md) and [compare provider policies](docs/provider-policy.md) |
| What changes after JavaScript runs? | [Compare the rendered page](docs/rendering.md) and [review accessibility](docs/experience.md) |
| Does a published claim have supporting evidence? | [Check claims](docs/claims.md) and [review recorded answers](docs/answers.md) |
| Did a release break an important route? | [Set page expectations](docs/profiles.md) and [run release checks](docs/release-checks.md) |

A skipped page stays **unknown** until a successful retest. Crawler access
alone cannot establish indexing, rankings or AI citations.

## Go deeper

[Command guide](docs/cli.md) · [Installation](docs/runbooks/release.md#installation) · [Report formats](docs/reporting-and-longitudinal-tracking.md) · [Architecture](docs/architecture/overview.md)

[Contributing](CONTRIBUTING.md) · [Agent guide](AGENTS.md) · [Security](SECURITY.md) · [Changelog](CHANGELOG.md) · [Public preview status](docs/public-preview.md)

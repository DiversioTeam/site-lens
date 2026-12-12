# Site Lens

**Audit a website for technical SEO, AI search and accessibility. Catch regressions before you ship.**

Site Lens is a local-first CLI for developers, SEO teams and publishers.
Crawl a public site or a local preview, then use the same saved evidence to
explore internal links, check AI citations, compare releases and measure
what changed.

[Quick start](#quick-start) · [CLI guide](docs/cli.md) · [Reports](docs/reporting-and-longitudinal-tracking.md) · [CI](docs/release-checks.md)

<picture>
  <source media="(max-width: 600px)" srcset="docs/assets/site-lens-small.svg">
  <img src="docs/assets/site-lens.svg" alt="Three synthetic examples. A broken guide link now returns 200. An AI answer quotes a monthly price as yearly. A release removes a required noindex directive.">
</picture>

## Explore your site

Start with **45 built-in checks** and [eight customizable site profiles](docs/profiles.md).
Every finding includes the evidence behind it and guidance for fixing it.

| Area | What you can do |
| --- | --- |
| [Technical SEO](docs/extraction-issue-rules.md) | Trace redirects and diagnose broken links, conflicting canonicals, indexing restrictions, metadata and social previews. |
| [Site architecture](docs/graph.md) | Find the shortest path to a page, spot bottlenecks and simulate how many pages a new link would bring closer. |
| [Content strategy](docs/intent.md) | Combine [near-duplicate text](docs/overlap.md), internal links and Search Console queries to see where pages compete. |
| [Structured data](docs/entities.md) | Compare JSON-LD with visible text. Check prices, dates and research figures against [approved claims](docs/claims.md). |
| [International and local SEO](docs/locales.md) | Check language variants and reciprocal hreflang links. Compare [business listings](docs/listings.md) with location pages. |
| [Browser rendering](docs/rendering.md) | Compare HTML before and after JavaScript runs. Spot lost links, missing content and changes to search directives. |
| [Accessibility and speed](docs/experience.md) | Review headings, labels, alt text and axe findings alongside Lighthouse runs and real-user Core Web Vitals. |

## Investigate AI search and citations

A recorded answer can cite the right pricing page and still say **per year**
when the page says **per month**. [Follow that example](docs/answers.md#what-the-fixture-demonstrates)
from the answer back to the source sentence.

- **Access.** [Compare provider policies](docs/provider-policy.md) for search, user requests, grounding and training on specific URLs.
- **Retrieval.** [Benchmark questions](docs/retrieval.md) against two local search methods or saved results. Check both page rank and passage matches.
- **Citations.** [Replay recorded answers](docs/answers.md), verify quotes and inspect human judgments of factual support. Simulations stay separate.
- **Consistency.** [Compare HTML with recorded Markdown and search responses](docs/agent-parity.md) to catch conflicting versions of a fact.

## Protect releases and measure results

**Before launch**, check a migration against a [route inventory](docs/route-inventory.md).
Define which pages must remain public, which need `noindex` and where old
URLs must redirect. [CI checks](docs/release-checks.md) distinguish a pass,
a regression, incomplete evidence and an execution error.

**After launch**, use the [release desk](docs/release-desk.md) to assign
findings and verify repairs across crawls. A skipped page stays unverified.
Bring in [Search Console, GA4, Bing citations and AI referrals](docs/analytics-and-agent-integration.md)
to [compare outcomes](docs/outcomes.md) for changed pages and a control group.

## Quick start

Already have the binary? Run **`site-lens demo`** for a two-page audit and
two verified repairs. To build from source, use Go 1.26.12 or newer.

```sh
go build -o ./site-lens ./cmd/site-lens
./site-lens demo
```

The first build may download dependencies. The demo runs offline and
prints the report paths. [See the demo results](docs/cli.md#build-and-try-it-offline).

### Audit your site

Use an authorized URL and replace `1` with the printed run ID.

```sh
./site-lens crawl run https://example.org/ --max-urls 50 --depth 2
./site-lens report generate --run 1 --out ./first-report --read-only
```

Open **`technical.html`** for fixes or **`stakeholder.html`** for trends.
Use JSON and Markdown for automation. Keep detailed reports private and
[export aggregate counts](docs/shareable-reports.md) for sharing.

## Run it on your terms

One Go binary stores crawl history in SQLite. The core audit needs no
account, API key or model. Browser tests and answer simulations use optional
workers. Set [crawl budgets](docs/crawler-robots.md), [pause and resume](docs/crawl-resume.md)
large jobs, [revalidate unchanged pages](docs/conditional-crawls.md) or
[schedule repeat audits](docs/scheduling.md).

[Installation](docs/runbooks/release.md#installation) · [Architecture](docs/architecture/overview.md) · [Contributing](CONTRIBUTING.md) · [Agent guide](AGENTS.md) · [Security](SECURITY.md) · [Changelog](CHANGELOG.md) · [Preview status](docs/public-preview.md)

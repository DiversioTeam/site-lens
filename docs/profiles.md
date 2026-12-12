# Site profiles

Use an owner profile to check the expectations for a site's templates
without changing the crawler, installing executable plugins or changing
the standard health score. A profile cannot enqueue pages, contact a
service, request a browser, override scope or change robots permission.

## Try a profile

```sh
site-lens profile validate --file profiles/documentation.json --as-of 2026-12-01
# Replace the example origin with an authorized site.
site-lens crawl run https://example.org/docs/ --profile profiles/documentation.json --max-urls 20
# Use the run ID printed by the crawl.
site-lens report generate --run 1 --format json --read-only
site-lens review profile --run 1 --file profiles/documentation.json --format markdown --read-only
site-lens review profile --run 1 --file profiles/documentation.json --out ./profile-review --read-only
```

Validation opens no database. It uses the current UTC date unless
`--as-of` is supplied. A crawl validates the profile against today's UTC
date and saves its settings. An ordinary report replays those settings.
The separate review evaluates the file supplied at review time against
the run's original UTC start date, falling back to the run's creation
date for older captures. The effective date is inclusive and expiry is
exclusive. A profile outside that interval has no active findings.
Keep detailed reports and owner data private.

## Reference library

These examples encode owner choices for synthetic sites. Adapt their
selectors and checks to actual product requirements. A required type,
heading or summary in a reference file is a local editorial policy.
No result guarantees search display, indexing, citation or compliance.

| Profile | Example expectation |
|---|---|
| [Commerce](../profiles/commerce.json) | A color variant points to its parent product. The offer amount and currency have matching visible evidence. |
| [Publishing](../profiles/publishing.json) | Members' stories are public for indexing, with restricted snippets and a visible headline. This does not test the paywall or grant access. |
| [Documentation](../profiles/documentation.json) | Guides link directly to support and have one H1. The archive has a temporary summary exception. |
| [Local branches](../profiles/local.json) | Branch pages include a named local business with a visible name and contact link. For separate owner-supplied listing exports, see [local listings](listings.md). |
| [Marketplace](../profiles/marketplace.json) | Public roles have named job entries. A more specific inactive listing template requires noindex. |
| [Public service](../profiles/public-service.json) | Canadian English and French benefit pages have reciprocal language annotations and a direct application link. |
| [Site moves](../profiles/site-move.json) | An old URL redirects permanently to the approved public document in one hop. |

[Subscriptions](../profiles/subscriptions.json) is a data-only extension that checks declared plan locales, the preview policy and links to terms. Its [fixture](../testdata/profiles/subscriptions.json) runs through the same automatic discovery mechanism.

## Author a new profile

Copy a file and its matching [synthetic corpus](../testdata/profiles/).
Use the [v1 JSON Schema](schemas/profile-v1.schema.json) for editor
completion. The Go validator also checks dates, normalized paths, selector
conflicts, language tags, exceptions and evidence dependencies. For example,
a compact owner profile can use only the title and description checks.

```json
{
  "version": 1,
  "id": "guides",
  "revision": "1.0.0",
  "owner": "Documentation editors",
  "effective": "2026-01-01",
  "expires": "2029-01-01",
  "templates": [
    {
      "id": "help",
      "path_prefix": "/help/",
      "intent": "public",
      "checks": ["title", "description"]
    }
  ]
}
```

- Choose one exact `path` or a `path_prefix` per template. An exact path
  takes precedence, followed by the longest complete segment prefix.
  The prefix `/help` matches `/help/article` and excludes `/helper`.
  Only exact paths can include queries. Query order and encoded path
  separators remain significant. Scope is relative to the crawl origin,
  allowing a recorded same-host upgrade from HTTP to HTTPS.
- An exact selector requires evidence of that route. A prefix applies to
  matched observed and deferred paths. A prefix with no matches is
  unknown. Use an [inventory](route-inventory.md) to request specific
  paths. An expectation alone cannot establish that a page was visited.
- `public` requires an unrestricted generic index control on a successful
  HTML page. `excluded` requires a recorded restriction. Neither accepts a
  redirect in place of the document. A robots block cannot prove noindex.
  A `redirect` template uses only `permanent_redirect` on one exact path
  and needs a distinct destination covered by a public template.
- `variants` entries contain an exact `path`, an approved `canonical`
  target and a `reason`. Both templates must be public. The source must
  check canonicals. Chains, cycles and a conflicting exception are invalid.
  A declaration still needs observed evidence of the public target.
- Each exception names a single exact `path`, applicable `check`,
  `owner`, `reason` and `expires`. An active exception changes an actual
  failure to `excepted` while preserving the observation. Unknown evidence
  never passes by exception. Intent and permanent redirect checks cannot
  be excepted. Expired exceptions remain visible and no longer apply.

## Check public canonical declarations in a local preview

By default, a `canonical` check expects the crawl origin and the exact
page path, or the approved path for a variant. A preview can legitimately
declare the public URL. Set `canonical_origin` at the top level of the
profile to check that declaration against one explicit HTTPS origin.

```json
{
  "version": 1,
  "id": "guide-preview",
  "revision": "1.0.0",
  "owner": "Documentation editors",
  "effective": "2026-01-01",
  "expires": "2029-01-01",
  "canonical_origin": "https://example.org",
  "templates": [
    {"id": "guides", "path_prefix": "/docs/", "intent": "public", "checks": ["canonical"]}
  ],
  "variants": [
    {"path": "/docs/start/?print=1", "canonical": "/docs/start/", "reason": "Print layout only"}
  ]
}
```

For a crawl of `http://127.0.0.1:8787/docs/start/`, both the guide and
its print variant must declare `https://example.org/docs/start/`. Reports
show the absolute expected and observed destinations. A relative
declaration that resolves to the preview host fails this expectation.
Trailing slashes, encoded separators and query order remain significant.

This is a **declaration-only check**. Site Lens performs no remote
verification. The variant's public eligibility is checked on the
corresponding local route, here `http://127.0.0.1:8787/docs/start/`.
A missing or blocked local target remains unknown. A local `noindex`
fails the public expectation. A pass cannot establish that the public
URL exists, serves the same page or is indexed.

Supply the normalized origin, such as `https://example.org` or
`https://example.org:8443`. Use a lowercase ASCII host, IDNA spelling
for international domains, or a normalized bracketed IPv6 address.
Omit the default port 443. Paths, including a trailing slash, query
strings, fragments, credentials and control characters are invalid.

The override changes only profile canonical comparisons. It cannot
change crawl scope, routes, link targets, redirects, standard findings
or health scores. Keep inventory destinations and aliases relative to
the crawl origin. The report reuses the profile stored with the crawl.
Use `review profile` with a separate file to test a different expectation
against saved evidence without recrawling.

## Choose checks

| Check | Saved evidence |
|---|---|
| `title`, `description`, `single_h1` | Nonblank title, meta description or exactly one nonblank H1. |
| `canonical` | Unambiguous preferred destination equal to the document or its approved variant target. |
| `locale` | The declared HTML language matches one of the template’s 1–32 `locales` after language tag normalization. |
| `alternates` | Requires `locale` and checks for a self-reference and reciprocal alternate. Untested targets remain unknown. |
| `snippet` | `evidence.snippet` is `unrestricted` or `restricted` according to the generic saved preview controls. |
| `entity_types` | All names in `evidence.entity_types` occur in supported JSON-LD nodes. A missing type remains unknown with unsupported or incomplete markup. |
| `visible_fields` | Each `Type.field` in `evidence.visible_fields` belongs to a required type. One matching node per type must have all requested fields and [passage witnesses](entities.md). Ambiguous matches remain unknown. |
| `link_targets` | `evidence.link_targets` lists direct internal HTML link targets. This checks link presence, independently of target health. |
| `rendered_content` | An optional observed browser snapshot has text without reported loss, an empty shell or metadata changes. |
| `initial_axe` | Initial-state accessibility scans have no recorded violations and no unresolved nodes. Untested and empty scans remain unknown. |
| `mobile_vitals` | One unambiguous URL-level mobile field observation meets p75 thresholds. Origin fallbacks, missing evidence and ambiguous windows remain unknown. |
| `permanent_redirect` | Exactly one 301 or 308 reaches `evidence.destination`, with an observed public 200 HTML page. |

Visible fields include `name`, `headline`, `identifier`, `sku`, `price`,
`priceCurrency`, `unitText`, `availability`, `datePublished` and
`dateModified`. Evidence lists accept 1–16 unique entries. Unsupported
settings fail validation. Only request fields relevant to the chosen
checks. The [browser](rendering.md) and [experience](experience.md)
guides explain how to capture optional measurements.

## Coverage and reproducibility

A UTF-8 profile accepts up to 256 KiB, 64 templates, 256 variants and
256 exceptions. IDs and revisions use 1–64 ASCII letters, digits, dots,
underscores and hyphens and start with a letter or digit. Paths are
limited to 2,048 bytes. Unknown keys, duplicate keys and nulls are rejected.
A review evaluates up to 2,500 matching paths in lexical order. Incomplete
coverage, unknown measurements and missing routes are reported explicitly.
A failure remains visible even if other checks lack evidence. HTML and
Markdown prioritize failures and show up to 80 rows. JSON preserves all
captured rows.

Save `profiles/<id>.json` and `testdata/profiles/<id>.json` with the same
ID. Use the [documentation fixture](../testdata/profiles/documentation.json)
as a model. The test discovers every pair automatically and requires
positive, negative and exception examples. Each case contains a name,
expected status and pages with a path and synthetic HTML, or a path,
redirect and HTTP status. Set `check` to the relevant check for failures
and exceptions. The test captures on 1 December 2026 UTC and repeats
the exception case at its exclusive expiry. It uses the real HTML extractor,
temporary SQLite and offline replay.

```sh
go test -race ./internal/config ./internal/adapter ./internal/report ./cmd/site-lens -run Profile
```

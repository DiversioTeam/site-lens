# Check a release

Use `check` when a release depends on specific pages. The command compares
two saved runs against a reviewed contract. It opens SQLite read-only and
makes no requests. It never updates a deployment, an issue or a commit status.
Use [ordinary comparison](reporting-and-longitudinal-tracking.md) to explore
changes without a release decision.

## Run it locally

1. Copy the [production example](../testdata/release/production.json) or the
   [preview example](../testdata/release/preview.json). Set the origins,
   paths, owners and expected revision for your deployment. The demo waiver
   is illustrative and expired.
2. Capture both builds with the same crawler identity, language, filters,
   external scope, robots and redirect settings. Use a separate
   [route inventory](route-inventory.md) to seed priority URLs if normal
   links would miss them. Use `--revision` to label a build you have verified.
3. Check the two run IDs the CLI printed. This example assumes an empty
   database and a public release at the same origin.

```bash
site-lens --db review.db crawl run https://example.org/ --revision release-26 --inventory routes.json
# After the candidate is available
site-lens --db review.db crawl run https://example.org/ --revision release-27 --inventory routes.json
site-lens --db review.db check --base 1 --target 2 --contract production.json
site-lens --db review.db check --base 1 --target 2 --contract production.json --format markdown --out decision.json
```

The revision is an operator-supplied identifier, never inferred from a
remote repository. The second command above that runs a check saves a
complete JSON decision and writes a Markdown digest to stdout. A file named
with `--out` must be new. Keep these detailed results private. For a
separate aggregate report see [redacted exports](shareable-reports.md).

## Exit contract

| Exit | JSON verdict | Meaning |
|---:|---|---|
| 0 | `pass` | All required checks have evidence, coverage meets the minimum and no unwaived violation remains. |
| 1 | `execution_error` | Bad arguments, contract, origin mapping, database access or output failure. |
| 2 | `regression` | At least one observed violation needs attention. This takes precedence if some checks are incomplete too. |
| 3 | `incomplete` | Missing evidence, unfinished runs, incompatible profiles, wrong revision or inadequate coverage prevents approval. |

JSON is the default. On an execution error the CLI attempts to write one JSON
error object to stdout even if Markdown was requested. A broken stdout may
prevent any result. Treat a nonzero exit or malformed payload as a failed
gate. Do not infer release approval from a health score.

`minimum_coverage_percent` is an integer from 1 through 100. Coverage counts
route pairs with testable outcomes on both sides, including observed errors.
Every route is critical unless marked `optional: true`. An optional route
still counts in the denominator and a known failure still blocks. A budget
stop outside the cohort is acceptable. An unobserved critical route, a
previous broken link still present but untested, a broken link that the base run had
but never tested, or lost required provider
evidence blocks approval. Partial manifest discovery is conservative even if
the named routes were all observed. URL identity changes need a fresh crawl.
Use `--re-eval` to evaluate both sides under the current rules when versions
differ and the original evidence is sufficient.

## Contract v1

The [JSON Schema](schemas/release-v1.schema.json) describes the wire format.
The runtime also checks origins, exact request paths, uniqueness, waiver
references, calendar dates and label bounds. Use one UTF-8 JSON object up to
4 MiB. Unknown fields, duplicate keys, null, URL credentials and known
sensitive query parameters are rejected. The maximum is 10,000 routes and
10,000 waivers. Keep configuration files out of public artifacts.

The six required fields are `version`, `environment`, `base_origin`,
`target_origin`, `minimum_coverage_percent` and `routes`. Each route
needs `path`, `family`, `owner` and `visibility`. A redirect also needs
`migration_target`. Each optional waiver needs `path`, `code`, `owner`,
`reason` and `expires`. Try the [complete title check](../README.md#fail-ci-when-a-page-loses-its-title).

| Setting | Behavior |
|---|---|
| `version` | Use the number 1. |
| `environment` | Use `production` for one origin or `preview` for two distinct origins. |
| `minimum_coverage_percent` | Choose a whole number from 1 to 100. |
| `routes` | List at least one page to check. |
| `base_origin`, `target_origin` | Exact scheme, hostname and port. Both must match the stored run seeds. Production requires the same origin. Preview requires two distinct origins. Default ports normalize. |
| `source_revision` | Optional expected target identifier. When supplied it must match the crawl's recorded revision. |
| `routes[].path` | Exact origin-relative path starting with one slash. Query order matters. No fragments, dot segments or wildcard expansion. |
| `family`, `owner` | Publisher-defined template or route family and responsible team. These labels drive grouping. |
| `visibility: public` | Expect a direct HTML page without generic or recognized product-specific noindex. |
| `visibility: excluded` | Expect an observable generic noindex. A robots block cannot establish that the page has it. |
| `visibility: redirect` | Supply a distinct `migration_target` path. Expect a single permanent 301 or 308 ending in HTTP 200 on the mapped target origin. Include a separate public destination row to test its index directives. |
| `allowed_differences` | Preview only. `preview_noindex` tolerates a deliberate preview exclusion on that public route. `production_canonical` accepts the corresponding production canonical while retaining the expected path. Never valid for a redirect route. |
| `waivers` | Each entry names one route path, one code, owner, reason and `expires` date. The waiver stops applying at the start of that UTC date. Its presence cannot waive missing evidence or an incompatible run. |

A route in the contract that answers 401 or 403 has an `http_failure`, also
when an audit lists that address under "sign-in or access refused".

The check combines direct expectations with changes relative to the
baseline. HTTP failures, missing required exclusions, public noindex, wrong
redirects and explicit provider-intent mismatches can block even if they
predate the baseline. New missing titles, template leaks, invalid or
conflicting canonicals, changed canonical targets, full snippet restrictions
and new broken internal targets also block. An unchanged low-priority hint
does not become a release rule. A stored `wanted` or `excluded` provider
intent is checked independently for each product and use. A missing
observation needs investigation. Future policy simulations do not block
today's build.

The result contains the evaluation date in UTC, a digest of the parsed
contract, effective limits and filter counts, full route evidence, explicit
waiver records, and owner groups. The groups count unique affected paths per
control, family and owner, and show at most five examples. JSON retains all
rows. The recorded `retest_argv` is an argument array for a bounded
diagnostic crawl. Use the original configuration and database, verify the
revision being tested, and rerun the full cohort before approval. The link
retest samples up to 100 URLs at depth one. If the destination is still
unobserved, include it in the route inventory.


## Follow a control across releases

Each finding carries a stable `control_id` for the exact target origin,
path and code. Multiple occurrences can share this ID. A broken link or
provider mismatch also has a specific `subject`. Use the [release
desk](release-desk.md) for offline assignment, timed exceptions,
historical comparison and evidence-based retesting. The check's normal
exit contract is unchanged.

# Request policy and robots.txt

The scheduler owns the crawl's origin, remaining network budgets and
robots cache. Page attempts, retries, redirects, sitemap indexes, nested
sitemaps, robots requests and the optional `/llms.txt` check use the
same policy. A crawl's final AI check reuses its scheduler. A standalone
`crawl ai-readiness` command starts a separate policy.

## Scope

The configured seed, or first approved explicit seed for a Go caller,
establishes the origin. An initial standalone sitemap or readiness check
can also establish it. Discovered links and sitemap entries cannot grant
access to new private destinations.

- Only absolute HTTP and HTTPS URLs without user credentials are eligible.
  Scope includes scheme, hostname and port. Default ports are equivalent
  to an omitted port. A default-port HTTP origin may upgrade to
  HTTPS on the same host. An old `http://` link or sitemap entry of an
  HTTPS site is read at its HTTPS address, as current browsers try first.
  The plain address never gets a request, and the saved link and sitemap
  entry stay as written. With `crawl.crawl_external` the plain address is
  requested as written instead. The bare host and its `www` variant remain
  distinct origins. Before `crawl run` starts, it follows the redirects of a
  public seed once. When `example.org` forwards to `www.example.org`, the
  crawl moves there and says so. When a seed forwards to any other host,
  the command stops and prints the address to use.
- By default a redirect to another origin stops before the destination
  receives a request. `crawl.crawl_external` permits other public origins.
  An explicit loopback seed authorizes that preview and the same default-port HTTPS upgrade. A redirect to a different local port is denied
  even with external crawling enabled. Private network previews beyond
  loopback are unsupported.
- Production HTTP transports resolve DNS at connection time. Each address
  must pass the destination check. The connection uses a validated numeric
  address, with the original hostname retained for HTTPS. System proxies
  are disabled on these transports. Redirects drop credentials and the
  referring URL. See [OWASP destination validation guidance](https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html).
- Outside the initial seed lookup, `robots.txt` alone may redirect to another public host. RFC 9309, section
  2.3.1.2 asks crawlers to follow it there and to apply the rules to the
  initial origin. This grants no access to pages of the other host. Private
  networks stay denied, and the rules of a local preview stay on this
  computer. A disallowed destination leaves the original policy unknown.

## Network budgets

These positive integer settings live inside the JSON configuration's
`crawl` object. Omitted fields keep their defaults.

| Field | Default | Unit |
|---|---:|---|
| `max_requests` | 20000 | Requests across origins |
| `max_requests_per_origin` | 10000 | Requests to one scheme, host and port |
| `max_bytes` | 1073741824 | Decoded response body bytes read across resources |
| `max_duration_seconds` | 86400 | Seconds since scheduler creation |

`max_urls` limits logical attempts. For example, a fresh robots lookup
followed by one page redirect and a successful destination spends three
requests for one logical URL. Response headers, wire overhead and bodies
discarded without reading fall outside the byte counter. A body interrupted
by the budget cannot become a saved page. A budget stop keeps an explicit
completion reason and records pending URLs as unobserved due to budget.

## Robots decisions

With `respect_robots` enabled, the policy transport authorizes each page
at dispatch, including every retry and redirect. It also
reserves the crawl-delay slot. Only robots discovery itself skips the
recursive policy lookup. The same configured crawler identity is used
for page, sitemap, robots and optional file requests. Simulated provider
decisions use the downloaded policy without making requests under provider
identities.

[The Robots Exclusion Protocol](https://www.rfc-editor.org/rfc/rfc9309.html)
distinguishes unavailable files from unreachable services. Site Lens takes
a conservative approach for ambiguous statuses and incomplete files.

| Observed response | Site Lens action | Simulated crawler evidence |
|---|---|---|
| 206 or a ranged 200 | Ask once more for the whole file. Defer if still partial | Unknown, partial_response |
| Other 2xx with a usable UTF-8 file | Apply the rules | Matching decision or no matching rule |
| 404 or 410 | Continue | Missing policy |
| Other 4xx except 429 | Continue | Unknown with the HTTP status |
| 429 | Retry once for waits up to a minute, then defer | Unknown, rate limited |
| 5xx, unresolved redirects, timeout, DNS or read error | Defer while the policy is unavailable | Unknown with a reason |
| More than 512 KiB | Keep complete lines and rules cut off inside a comment | Matching decision or no matching rule |
| Letters that are not UTF-8 | Check denials against the original bytes and the decoded path | Matching decision or no matching rule |
| UTF-16 or binary data | Defer | Unknown, invalid encoding |

A direct robots denial records `robots_denied`. A failed policy retrieval
records `robots_unavailable` unless a scope or budget error applies.
After the retries listed above, the crawl records the deferred URL and moves on. Unreadable compression leaves the policy unknown. A subsequent crawl can retest it.
Robots rules govern crawler behavior. Restrict access to confidential
content at the server.

Each scheduler caches by origin for at most 24 hours. A shorter
`Cache-Control: max-age`, `no-cache` or `no-store` shortens that window.
An expired entry is refreshed before a decision. Failures are cached for
one minute, except HTTP 429. The client accepts seconds or an HTTP date
in `Retry-After`. For a wait of at most one minute, page requests may
retry within the configured limit. Longer waits defer the remaining
addresses on that origin for this crawl. Look for `rate_limited` in
coverage. Other origins can continue. A paused crawl keeps the whole wait,
up to seven days.

## Matching and evidence

Product tokens match case-insensitively. All matching groups are merged.
The wildcard group applies when no named group matches. Crawl-delay and other records
such as `Sitemap` do not end a group. Rules compare the escaped path and
query, preserve encoded delimiters and normalize UTF-8 bytes and escapes
of unreserved ASCII. Matching starts at the first path byte. A wildcard
matches zero or more characters, and a final `$` anchors the end. Longest
literal match wins, with allow winning ties.

For example, this policy permits the home page, denies the guides and
permits the listed exception.

```text
User-agent: SiteLens
Disallow: /guides/
Allow: /guides/public/
Crawl-delay: 0.5
```

Crawl-delay is expressed in seconds. The crawler reports delays over 30 seconds and uses 30 seconds. Only authorized
requests reserve a slot. Network and response backoff are additional
limits.

The readiness command evaluates the supplied path and query. Its crawler
records include `target`, `reason`, an optional `matched_rule` and
`unknown` for unavailable policy. The original query participates in
matching. Evidence replaces the full query with `?[redacted]`. If
`unknown` is true, ignore the compatibility boolean `allowed`.
A missing optional guide differs from a blocked or unavailable guide
with status zero. These observations establish declared policy only.
Attributing a provider visit requires independent evidence.

## Verification

```bash
go test -race ./internal/crawl ./internal/config ./cmd/site-lens
```

See `internal/crawl/request_policy_test.go` for end-to-end budget and
redirect cases, and `internal/crawl/robots_test.go` for caching,
admission and pacing examples. Tests use loopback sites, injected
transports and controlled clocks.

## User-directed retrieval

The role `user_request` distinguishes ChatGPT-User, Claude-User and
Perplexity-User from the automated search crawlers. Site Lens displays
their simulated robots matches without treating the result as a search
restriction or proof that a user request will succeed. Provider handling
differs, especially for requests initiated directly by users. See the
[OpenAI](https://developers.openai.com/api/docs/bots),
[Anthropic](https://support.claude.com/en/articles/8896518-does-anthropic-crawl-data-from-the-web-and-how-can-site-owners-block-the-crawler)
and [Perplexity](https://docs.perplexity.ai/docs/resources/perplexity-crawlers)
references. Site checks cover the supplied seed path only. Saved page
requests use the actual Site Lens identity.

Crawl-delay and Retry-After use the remaining crawl time. The HTTP timeout
starts when each request goes out. Canceling a wait leaves the next turn
free. Refreshing rules keeps the time of the last request to that origin.

When one origin runs out of requests, its remaining URLs show budget. Other origins can continue until the shared limits run out.

Pausing keeps the requests spent on a redirected robots file. Resuming still applies the rules to the original site only.

Scheduled and manual crawls use the final path when switching between a
registered name and its www address. History stays under the original name.
For `--revalidate`, type the same starting address as before. It must still
lead to the same site. Update absolute inventory addresses, provider
settings or a render plan before changing sites. A sitemap on the
starting site follows the same allowed move, including when robots.txt
lists it.
If the redirect points elsewhere, the crawler keeps the starting site
for that sitemap. External crawls also keep their starting address.

A link from HTTP to HTTPS on the same host and default ports can be read
without enabling external crawling. The link still counts as external
because the scheme changed. The crawler checks the HTTPS site's own rules.

A preview name ending in `.localhost` connects to 127.0.0.1. An HTTP preview can upgrade to HTTPS on the same name using the default ports. For other local aliases use 127.0.0.1 or localhost.

If robots.txt returns an HTML document marked as HTML, the crawl continues.
Examples inside the page give no rules. Simulated access stays unknown.

Page requests and the seed lookup keep cookies only during one redirect
chain on the same origin. A change of host, port or scheme drops them.
Retries and new pages start without cookies. Cookie headers are never saved.

Search access uses the rules for each address's own origin. After a redirect,
use the last request of the latest attempt. If robots.txt denied the
destination, check that address even when no page was saved. Only saved pages count toward `pages`,
`blocked_pages` and `unknown_pages`. The fields `target`, `allowed`,
`unknown` and `start_blocked` describe the starting address.

The audit checks the actual request, including query values. It keeps the
decision for a private address in memory until the run finishes. If
collection skipped the rules, wait for the final check before recording
a decision. Never match a rule against a hidden value. A pause
does not save the private value. If only a hidden value remains after
resume, access is unknown. Crawl again to check that address. No simulated
crawler sends a request.

Reports show confirmed blocks first. For example, `blocked on 2 of 3
pages (1 unknown)` means the rules for the third page could not be checked.

HTTP 503 with a valid Retry-After uses the same timing as HTTP 429 for
pages, robots.txt and sitemaps. A short robots.txt refusal gets a retry.
Only a wait sent by the site appears as Retry-After. If requests are
still limited, try again later.

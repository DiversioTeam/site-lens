# Revalidate unchanged HTML

A conditional crawl can save response bytes when a publisher supplies a
strong ETag and accepts If-None-Match. Each page still needs an authorized
HTTP request. This mode is opt-in. An ordinary crawl always fetches its
own responses and stores no reusable validators.

```sh
site-lens --db audit.db crawl run https://example.org/ --capture-validators --max-urls 100
site-lens --db audit.db crawl run https://example.org/ --revalidate 1 --max-urls 100
site-lens --db audit.db query --run 2 --status all --format json --read-only
site-lens --db audit.db report generate --run 2 --read-only --out review
```

Use the first completed run's ID as the source. Keep the seed origin,
site, user agent, extraction version, URL identity version and request language compatible.
The origin check follows permitted redirects first. For example, the typed
HTTP address can lead to the source HTTPS address with or without `www`.
Revalidation also captures eligible validators for the next run. Omit both
options for a full crawl. Use full crawls to validate extractor changes,
inspect production rendering or establish a fresh baseline. The browser
worker requires the original HTML bytes. It cannot replay an extraction
alone.

## What can be reused

- Direct, complete 200 HTML observations with a single strong, quoted
  ASCII ETag can qualify. Site Lens declines weak tags, cookies on the
  response, private or no-store controls, attachments, range responses,
  unsupported Vary fields and recognized sensitive URLs. Keep the
  database private. A tag is an opaque server-supplied value. Every
  extracted HTTP link must have a replayable target identical to its
  comparison key. A page with a credential parameter or a link spelling
  that normalization would change requires a full fetch.
- A saved validation source binds its effective response metadata to the
  original page, passages and ordered anchor occurrences. A missing
  validator or missing coverage uses a fresh GET. Corrupt stored evidence
  stops the audit. No raw response body or cookie jar is required.
- The request is conditional only for the exact original request URL.
  Each redirect, retry, fresh GET and robots revalidation is subject to
  the normal scope, timing and network budgets. Validators are never
  forwarded to other destinations.
- A 304 with a matching strong validator can reuse the typed extraction.
  Newly supplied robots, language and link headers override earlier
  values. Missing fields inherit previous evidence with explicit
  provenance. A conflicting or absent ETag on the conditional 304
  triggers a full GET. A fresh 200 replaces the prior representation.
  A failed, denied or rate-limited fetch cannot fall back to stale facts.
- The logical status of a reused representation is 200. The response
  trace retains the actual 304, `conditional`, `revalidated_from_run`
  and any `inherited_headers`. The immediate source can itself have been
  revalidated. An unusable 304 is never considered a redirect or a
  successful saved page. The private [link export](link-export.md)
  distinguishes the effective status and wire status as well.

Read `coverage.validators_captured`, `coverage.conditional_requests`, `coverage.revalidated_pages` and
`coverage.validation_retries` in report JSON. The first count
includes eligible validators saved by this crawl, including zero when
capture was enabled. The other counts can be absent when zero. Conditional
requests and full retries count attempts, including a policy or budget stop
before dispatch. Check the hop status to establish an HTTP response.
The server's validator is a claim of representation equivalence. A server
that reuses a tag after changing the page can cause stale results. Repeat
a sample without conditional requests before acting on surprising changes.

The conservative subset is based on [HTTP conditional requests](https://www.rfc-editor.org/rfc/rfc9110.html#section-13.1.2)
and [updating stored responses](https://www.rfc-editor.org/rfc/rfc9111.html#section-4.3.4).

With `--revalidate`, the source supplies the default project. An explicit
`--project` wins. After redirects, the site and origin must match the
source. The run joins the history of that settled site.

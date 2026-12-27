# Export private link evidence

Use the streaming export for a run that is too large to load as a report.
The command opens SQLite read-only, takes one consistent snapshot and scans
both internal and external links. It does not contact the website or any
provider.

```sh
site-lens --db ./audit.db report export-links --run 1 --out ./links.jsonl --read-only
tail -n 1 ./links.jsonl
```

The destination must be a new `.jsonl` file in an existing directory.
Choose a private directory on a filesystem that supports hard links.
The command creates a sibling temporary file with owner-only permissions,
flushes and syncs the completed stream, then publishes the file with a
no-replace hard link. A competing writer keeps its own file. A handled
interrupt or failure before publication removes the temporary output.
An abrupt process kill or power loss can leave a hidden
`.site-lens-links-*` file. No report package or current pointer is updated.

**Treat the file as private.** URLs and anchor text receive the crawler's
redaction of URL user credentials and known sensitive query names. Paths,
custom parameters, personal information and anchor text can still contain
sensitive content. For an aggregate without URLs, see
[shareable reports](shareable-reports.md).

## JSON Lines version 1

Each UTF-8 line is one JSON object. A final summary is required even
when a run has no links. A summary marks the end of a successful export.
It does not guarantee that the crawl tested every target.

- A `link` row records `run_id`, `edge_id`, `source_url`, `target_url`,
  `read_url`, `is_internal`, `placement`, `anchor_text`, `position` and status evidence.
  Ordering follows edge ID then occurrence position. Repeated anchors can
  share an edge. To reconstruct extraction order, group by source and sort
  on the one-based position among recorded HTTP(S) links, including offsite
  links. An older edge lacking occurrence evidence appears once with a
  null position. Its original multiplicity is unknown.
- `read_url` appears on an old `http://` link of an `https://` page. The crawl
  read that link at this address, and the status belongs to it. The link keeps
  its written address and `is_internal: false`. The field is absent if nobody
  asked for the address, for example because robots.txt forbids it.
- A `summary` row includes `state`, `completion_reason`,
  `normalization_version`, `attempts`, `saved_pages`, `unique_edges`,
  `link_rows`, `edges_without_positions` and `edges_without_http_status`.
  Missing coverage metadata stays null. Check the state and completion
  reason for paused, active, interrupted or budget-limited crawls. Compare
  the number of preceding lines with `link_rows`.

### Reading target status

| `status_source` | Evidence for `target_status` |
|---|---|
| `latest_attempt` | Most recent stored attempt ID for this target and run. A null HTTP status from a failed request overrides older successes. |
| `saved_page` | The target was saved as a final page, possibly reached by redirect, without an attempt under that exact target key. |
| `stored_link` | Only the edge's previously stored status is available. |
| `unobserved` | No status evidence. The target status is null. |

A followed redirect can have `redirect_status` 301 and `target_status`
200. The first redirect on the final try is distinct from the terminal
response. Optional `attempt_id`, `final_url` and `error_type` help identify
the underlying evidence. Neither the full hop list nor error messages
are copied into this export.

The CLI processes a row at a time with a fixed output buffer. Memory
also depends on the largest individual anchor and response history and
SQLite's cache. The read transaction can delay WAL reclamation during
a long export. Reserve free disk space if a crawl is running concurrently.

When a terminal response has hop evidence, `wire_status` records the
actual HTTP status. For an accepted conditional 304 the effective
`target_status` remains 200. The row also records `conditional`,
`revalidated_from_run` and the names of any `inherited_headers`.
The ETag and raw request headers are absent from the export.

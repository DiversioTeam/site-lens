# Sharing a redacted report

Use `report export` to prepare a small summary for review outside the team.
It reads one saved run locally and writes three files to a new directory.

```bash
site-lens --db ./site-lens.db report export --run 1 --out ./review-copy
```

Use an existing, trusted parent directory. The new directory name itself
may be visible to recipients. Pick a neutral name. An existing destination,
a symlink as the immediate parent or an unsupported output flag fails the
command. Use another new name when repeating the export.

The command always opens SQLite in read-only mode. It never registers a
report package, updates a `current` link, starts a crawl or sends a file.
Use `--re-eval` to run the current rules on the same saved evidence before
summarizing. Any missing response or extraction facts remain unavailable.

| File | Contents |
|---|---|
| `index.html` | Standalone HTML with inline styles, escaped labels, no scripts and no external resources |
| `summary.md` | The same aggregate counts in two Markdown tables |
| `summary.json` | A versioned `site-lens-share-v1` summary with fixed metric keys and numeric counts |

## What the recipient can see

- The counts of observed URLs, saved HTML pages, redirects, broken URLs
  and HTML pages with generic noindex or nosnippet restrictions.
- Errors, warnings and informational findings across recognized built-in
  page controls, grouped using the current rule catalog. Multiple findings
  can belong to one page. Site policy checks and custom rules are excluded.
- A limited-evidence flag when the run could not be scored. Zero observed
  findings cannot establish that untested pages passed.

The export uses a separate allowlist. It leaves out site and project names,
identifiers, dates, paths, URLs, headers, query strings, body text, rule
examples, configuration, scores, history, provider decisions and analytics.
It never copies files from a previous private package.

**Review all three files before sharing.** Aggregate counts can reveal the
approximate size of a small site or the number of pages with restrictions.
The command prepares a local copy. It does not publish one. After a file
system error, discard any incomplete copy and use a new destination.

## Keeping detailed reports private

`report generate` still provides the detailed local troubleshooting bundle,
including URLs, samples, diagnostics, site-specific policies and any included
analytics. Its `--read-only` flag applies to database access. Its outputs
remain sensitive, including the Markdown summary and stdout.

New report directories use mode `0700` and files use `0600` on Unix, subject
to the local umask. Existing parent permissions are unchanged. Private
packages can refresh regular report files using per-file replacement. They
reject symlink destinations, non-regular report entries and directories
containing a shareable `summary.json`. The optional `current` update targets
a sibling symlink. An existing ordinary file or directory named `current`
is preserved and the command reports an error.

See the [private report and comparison contract](reporting-and-longitudinal-tracking.md)
for scoring and coverage semantics.

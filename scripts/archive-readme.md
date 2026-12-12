# Site Lens

Audit technical SEO, accessibility and AI search from the command line.
This archive includes a standalone executable for the platform in its
filename. Run the commands below from the extracted directory.

## Try a local audit

```sh
./site-lens version
./site-lens demo
```

The demo starts a two-page website on loopback and crawls it twice. It
verifies that the homepage gained a title and a broken guide link now
returns HTTP 200. It stops the server and prints the locations of the
reports. No additional runtime, account or internet connection is needed.

Pass `--out ./demo-run` to choose a new directory. Keep the database and
the detailed reports private. The separate `summary/index.html` contains
aggregate counts for review.

## Audit your site

Use an authorized site in place of the example and substitute the run ID
from the first command for `1`.

```sh
./site-lens crawl run https://example.org/ --max-urls 50 --depth 2
./site-lens report generate --run 1 --out ./first-report --read-only
```

Open `first-report/technical.html` to inspect affected URLs or
`first-report/stakeholder.html` to review trends and coverage. Check
which pages were reached before interpreting the score.

Run `./site-lens help` for more commands. See `SECURITY.md` for safe use
and the `notices/` directory for dependency notices.

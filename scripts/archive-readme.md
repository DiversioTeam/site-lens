# Site Lens

Audit technical SEO, accessibility and AI search from the command line.
This archive includes a standalone executable for the platform in its
filename. Run the commands below from the extracted directory.

## Try a local audit

```sh
./site-lens version
./site-lens demo
```

The demo starts a small website on this computer and crawls it twice. The
second time, the homepage has a title and the broken link to the guide
works, but the setting for phones is gone. The demo then stops the server
and prints where the reports are. No additional runtime, account or internet connection is needed.

Pass `--out ./demo-run` to choose a new directory. Keep the database and
the detailed reports private. The separate `summary/index.html` contains
aggregate counts for review.

## Audit your site

Use a site that you may audit in place of the example.

```sh
./site-lens audit https://example.org/ --max-urls 50 --out ./first-report
```

Open `first-report/stakeholder.html` for a summary in plain words.
`first-report/technical.html` has the affected addresses and the trends
between runs. Check which pages were read before you interpret the score.

To run the program from any folder, copy it to a folder on your `PATH`:

```sh
install -d ~/.local/bin && install -m 0755 ./site-lens ~/.local/bin/
```

Run `./site-lens help` for more commands. See `SECURITY.md` for safe use
and the `notices/` directory for dependency notices.

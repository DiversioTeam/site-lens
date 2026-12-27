# Changelog

## 0.5.0 · 2026-12-27

### Upgrading from 0.4

- Back up the database first. Version 0.5.0 reads old databases, but 0.4 refuses new runs.
- Start with a fresh crawl. The rules changed (`extraction-issues-v26` became `extraction-issues-v27`), so an unchanged page can get a new finding and another score.
- `--revalidate`, `compare` and "What changed" need two runs with the same rules. `compare --re-eval` judges old runs again, but does not compare their scores.
- In automation, `check` without `--re-eval` ends with exit code 3 until its base run is new, or with 2 when it finds a regression.
- A crawl that 0.4 paused cannot continue, and `crawl resume` says so.

### Changes

- Old `http://` links and sitemap entries of an `https://` site are followed. The crawl reads the `https://` address and never asks for the plain one, unless `crawl_external` is on. Before, pages that only such links name were missing from an audit without a notice. The reports say how many addresses the links, the sitemap and `robots.txt` still name with `http://`. An audit of such a site now reads more pages, and the link graph and the list of failed addresses count these links.
- Three more faults are found. A link with an empty address and an element with `role="button"` need a name. An old `http://` link to a page that fails or forwards counts as a broken or forwarding link.
- When only the pages read have a score, `summary.md` shows it for each area. The table said "N/A".
- "What changed" in the owner report names the page if a change is about one page.
- `stakeholder.html` and `technical.html` have a content security policy. The browser loads nothing from outside and runs only the filter script of the technical report.
- `analytics summary --format markdown` gives a heading and a list.
- A new project for an address with a port, such as `localhost:8080`, gets a folder name without a colon, because Windows does not allow one. Projects you already have keep their names.
- `query --status error` no longer lists an address that answered 429, as `broken` and `audit` already did. `--status rate_limited` lists it.
- `crawl resume` on a finished run says why the run ended and what to do. It only said "must be paused".
- The line with route counts in the reports leaves out zeros. "0 consistent" looked like a verdict on a site that gave nothing to compare.
- An address that answers 401 or 403 no longer counts as broken. It needs a sign-in, or the site turned the crawl away. Such addresses have their own list in the reports and do not lower the score. As a preferred address, a sitemap entry or a language version they are not verified. `query --status 403` finds them. A comparison names a page that opened before and is closed now, and `check` still fails if a route of the contract answers 401 or 403.
- A comparison no longer calls an unnamed button repaired when it was removed or when its name may be hidden. The same goes for a link without a destination when another such link has a name. If one of the two crawls comes from version 0.4, a name that only the newer version can read is no repair, and `check` does not call an old `http://` link newly broken. A control that a script or a style rule may name counts as not checked again, and the scores for accessibility and overall are then not compared.
- `check` no longer calls a link newly broken if the page had it before and the base run never tested it, for example after you raise `--max-urls`. It lists the link as `link_not_retested`, and the check stays incomplete (exit code 3).
- A button, link or field no longer counts as unnamed when Vue, Alpine, Angular or Knockout fills in its name, when a style rule adds words to it, or when the name stands on an `<input>` button or in a `<foreignObject>` inside. Invisible characters and the characters of an icon font are no name.
- `report export-links` gives the status of an old `http://` link, with the address the crawl read in `read_url`.
- `query --status blocked` lists addresses that answered 429, as `rate_limited` does.
- The link graph counts a redirect loop, a chain that is too long and a redirect without an address as broken, as the other lists do.
- Rechecking one rule on an older run (`crawl issues --rule`) no longer changes what a report says about its links.
- A wrong `--db` no longer leaves an empty database behind when a command needs earlier results.
- `project init --slug` and a new `--project` refuse characters that Windows does not allow in a folder name.
- If the connection to an address with a port fails, the message suggests `http://`, because test servers often have no certificate.
- An audit reads linked pages whose address ends in `.js` or `.mjs`, such as `/docs/node.js`.

## 0.4.1 · 2026-12-27

- `crawl run` with `--capture-validators` or `--revalidate` works again when a page links to its own host with another scheme or port, such as an old `http://` link. Version 0.4.0 stopped at the first such page with an `ETag` and marked the crawl as failed.

## 0.4.0 · 2026-12-27

### Upgrading from 0.3.0

- Back up the database first. Version 0.4.0 reads old databases, but 0.3.0 cannot read new runs. Its reports on the same site can fail after the first new crawl.
- Addresses are compared by new rules (`url-v3` became `url-v6`). A paused crawl of 0.3.0 cannot continue, `--revalidate` cannot use its runs and old and new runs cannot be compared. Start with a fresh crawl. In automation, `check` ends with exit code 3 until its base run is new, or with 2 when it finds a regression.
- Import observation sets (`analytics import-observations`) again. Sets from 0.3.0 do not match new runs.
- The score model changed from `deterministic-v2` to `deterministic-v3`. A new report on an old run shows another score than before.
- `project list`, `crawl status`, `crawl list` and commands with `--read-only` leave the shape of the database alone. Any other command updates it.
- `audit --out` needs a folder that does not exist yet. `report generate --out` takes a new or empty folder, or an earlier report of the same run that nobody edited.
- A snapshot of 0.3.0 does not say whether a 0 was measured, so the summary leaves such a number out. Import the export again to keep it.
- In JSON, `analytics summary` leaves out a number or a trend that was not measured. It used to be 0. Each metric lists its numbers in `measured`.

### Changes

- Reports hide more keys in addresses, such as `reset_code`, `client_key`, `auth[token]` and `AWSAccessKeyId`, also inside an encoded address like `next=%2Fcb%3Ftoken%3D…`, in JSON inside an address, and passwords with a space or a quote. An email address after a link no longer makes the link disappear from a title or a `Link` header.
- An audit asks for the starting page once and saves that answer, also when it is an error. `retries: 0` counts for it as well. `--revalidate` no longer downloads the page before it asks whether the page changed.
- The report names a blocked search robot when the starting page forwards more than once before it reaches a closed address.
- `audit`, `crawl status` and `crawl list` count failed addresses in the same way. An address on another site, one that a limit of the crawl cut short and one that the site asked to read later are no failures.
- `example.com` and `www.example.com` share one project and one site after a redirect. `--site` accepts both names when you read. An import needs the exact one. If each has a project already, new crawls go to the one with the address that opens.
- "Sold out" on the page and `OutOfStock` in the structured data no longer count as a contradiction. They do not confirm each other either, because one size can be sold out. The review confirms or contradicts the stock of a product only if the whole page names one clear state for it.
- A site that asks for a wait of more than an hour gets it, up to seven days. `query --status 503` finds pages that the site asked to read later.
- Clearer messages for a private network, a robots.txt that forwards in circles and a damaged database. A crawl killed during its preparation shows as stopped. A space in the query of a starting address works.
- The history of a report leaves out runs that a newer version saved, and says so.
- After a crash, a resume removes nothing on its own. It says how many addresses it must read again and asks for `--read-again`, because a site can refuse them the second time. It checks everything first, and those requests count towards the limits. Requests that were still open when the program died count too, and links that did not open stay in the report.
- A crawl with a very long waiting list can pause. If the list is too long even then, the crawl keeps its pages and says so. A key in a sitemap address no longer prevents a pause.
- A report never replaces a file that you edited. Each `manifest.json` has the checksums to tell, also for itself. A file that cannot be read counts as edited.
- Search and web numbers appear only if they were measured. A trend needs two periods of similar length from one property that do not overlap. `analytics import` refuses numbers that cannot be, such as more clicks than impressions or a channel above the total. If you import a period again, the summary uses the newest import.
- `check` fails when the delivered title is empty or a template, also on a page that needs scripts and when a second title follows.
- A comparison calls a title, an image description or a preferred address repaired only when the new one works. A new image description that is template text leaves the finding open, and each copy of a page is judged alone. If nobody read the other address again, the finding stays open. The owner report shows what changed even when one score cannot be compared.
- The check of prices and stock against the page skips hidden text, reads `8<span>.99</span>` as one number and leaves "not in stock", "0 in stock" and a question such as "In stock?" for a person to decide. A price is compared only if it is the one number on its line and names its currency code. Percentages do not count. A crossed-out amount or a saving is never taken for the price.
- A link or image address with a line break inside is followed, as browsers do.
- `query --status broken` lists what `audit` counts as failed, also pages that could not be read and moves from HTTPS to HTTP. `--status file_too_large` is new, and `rate_limited` finds addresses that still answered 429 at the last try.
- A name that a style rule of the page hides is no name, and a hidden main area is not a second one. Such a finding is a note.
- Pages that differ only in a video, a frame, a drawing or an embedded picture are no longer copies. The address of the page inside a share button does not count.
- The technical report says which numbers count pages and which count buttons and fields.
- `audit` finds the project of a site by its address, whatever the project is called, also when another project has the name of that address. Numbers that you import before the first crawl stay with the site when it forwards to `www`. A site with imported observations keeps the address of their property.
- `schedule` ends with an error when nobody can receive its notices. A crawl that was due still runs first.
- `project list` and `crawl list` work before anything was saved.
- If the starting page forwards through an address that is closed to a search robot, the report names that robot, also when it moves to `https` or `www` first.
- Keys that version 0.3.0 saved in a database stay out of every list, report and export.
- Reports without `--out` never replace files of another run or your own files. Two reports cannot share one folder, and a full disk leaves the earlier report whole. `audit --out` finds out before the crawl whether it can create the folder.
- A report or query that cannot be written completely to the output is an error. A report cannot replace the `-journal` file of the database.
- `crawl issues --url` picks exactly the page you name in a run that an older version saved.
- Style rules in a page can no longer use up the memory. Rules inside `@layer` count, and a page with thousands of rules takes a moment instead of seconds. A part that an animation reveals counts as visible, and a style attribute counts with its last value.
- Leftover template text in any heading is a finding again on pages built with React, Next.js, Alpine and similar tools, unless a script fills that part of the page. A page without a script that runs cannot fill any. A second vocabulary beside schema.org no longer hides the structured data.
- The name of an icon counts when a drawing program put it inside a group. A main heading in a closed popup is no longer a second one.
- "Loading dock open today" is content. A spinner with "Loading…" is not.
- The owner report leaves out an empty "What changed", counts the pages of each change and names addresses that no longer open.
- Portuguese, Italian and Dutch text is no longer taken for Spanish.
- Switches such as `--read-only` can stand before the subcommand, as in `report --read-only generate`.
- Images that load late count when they lack a description. A description that is only template text, such as `{{ title }}`, is a finding.
- A block in robots.txt that names each AI search service is a choice. It becomes a note, names the services and costs no points. A block for every robot is still a warning.
- An address that forwards to another site no longer counts as failed. The report has a line for it.
- Different titles in one page get one finding, `multiple_titles`. Before, the report asked for a title that was already there.
- Sitemaps of other websites in robots.txt no longer make the list of pages incomplete. The report counts them.
- Menus, headers, footers, sidebars and cookie notices no longer make a short page long. A checkbox that opens a menu is not a form field.
- The owner report leaves out the optional file llms.txt. The technical report still has it.
- A title is long above 70 characters and a description above 180. The old limits, 60 and 160, asked people to rewrite good text for one character.
- Style rules inside a page now count. If they hide every unnamed button, link or field, the finding is a note to check. Linked stylesheets are still not read, so the report says what the code shows. A label beside a field that the code does not connect gets its own note.
- Examples show the cause first: a link that nothing else names, or the extra main area or main heading. Classes that a page builder puts on every element no longer count as a shared layout.
- The owner report says how many addresses it opened beside the count of broken ones, and that it did not open every link. If most links lead to the other form of the address, with or without `www`, the score is a sample.
- An `og:image` that is not one address counts as missing. A sitemap address that opens a web page is named as such. Slider arrows that a known library names get no finding.
- The example is the element that most pages share. Long class names make room for the picture or the link.
- A preferred address that differs only by `www` gets its own advice. The report names a page list that it skipped for that reason.
- The owner report names page lists that did not open or could not be read to the end.
- A logo marked as the main heading no longer hides a long menu.
- Rule version 26 follows HTML refreshes of up to ten seconds. Forwarding pages get one warning. The destination keeps its depth and starting path after a pause.
- Score model `deterministic-v3` and version 26 findings count identical pages once. Reports show how many addresses share the page and which pages each check covers.
- Pages count as copies only when their text, title, description, images and preferred address agree. Pages that name another preferred address no longer count towards shared titles and descriptions. Copies closed to search no longer make a site look hidden.
- Scores use only the pages and findings in the tables, so each reason has a row. A page closed to search no longer costs hidden points, and comparisons show no search change when the open pages differ.
- A page that arrives with scripts and no content gets one finding, `script_only_content`. If most pages do, the report gives no score.
- The owner report lists pages that ask search engines not to list them, so the owner can check them.
- Tracking pixels need no text description. A working skip link or a short menu turns a missing main area into a note. A repeated field ID is named as the cause.
- A small audit stops after 20 sitemap files once it has five different addresses for each page it may read. The advice to check more pages says how long that takes.
- A button or link with hidden words inside gets no finding, because a script may show them. Neither does a control that its own class hides, nor a field that traps spam.
- The report promises one layout change only when one element is the whole cause. It shows that element. Small headings count as subheadings.
- Pages that forward in a circle are an error. The report asks for an address that opens.
- The owner report says that no scripts ran, and says when a limit is its own.
- `crawl list` works without a project. `report export` counts warnings and notes as the report does. Names keep a word together when part of it has its own style.
- An audit follows a site that adds `www` over plain HTTP and then returns to HTTPS.
- Comparisons count each page once. A copy that now forwards or fails settles the finding. A new copy no longer reads as a repaired canonical tag. The navigation graph follows HTML refreshes.
- An audit tries a refused address (HTTP 429) only once more, and the owner report no longer calls it failed. A sample reads other pages before another view of the same list. Printed commands repeat the path that started the program.
- Script bindings in headings no longer trigger template warnings. Only a title, description or their Open Graph counterparts can raise a template error.
- A missing main area without navigation is a note. So is a search exclusion, unless it affects the starting page or a majority of pages.
- Audits skip feed requests. A guide that opens a web page or redirects away from `llms.txt` counts as missing. Check the original HTTP status.
- Terminal progress stays on one line. It names robots.txt and sitemaps, keeps the page count during delays and is erased before the next message. Word counts require reliable spaces between words.
- The owner report uses plain priority labels, readable dates and one short example when available. It explains the sample and what was left out. It follows the reader’s color preference and prints on a light background.
- In `extraction-issues-v26`, short text and a missing preferred address are hints. An empty body still earns a warning. An unnamed link is a hint when another link names the same destination on that page. Length details explain wide characters. A median requires word counts on at least half the pages.
- In `deterministic-v3`, a missing title, description or picture for shared links costs at most seven search points in total. The optional card setting costs none. Errors and warnings come before hints under scores. Missing image descriptions rank with unnamed links and fields.
- Same-host sitemaps in robots.txt use the site’s scheme. Skipped hosts are named. A separate image sitemap can list the same page. A denied redirect counts at its destination. Private addresses wait for a rules check before a decision is kept.
- `report generate --out` protects unrelated folders. A missing run names the database. An unknown site no longer prompts sitemap advice. The demo counts report rows and the sitemap limit explains what to do next.

- Audits skip obvious downloads and check the starting path first. Links to skipped files still count. The summary counts saved pages outside that path.
- The report shows when one template change could fix many pages. It gives common problems priority over rare ones. It names the pages counted and shows which fields have only a hint.
- The same text at two addresses calls for one preferred address or a redirect. Directory indexes and pages that already agree need no rewrite. Length checks are hints. Replace leftover sample text.
- Score model 3 multiplies the effect of each finding and explains the lost points. Comparisons use the current model for both runs. Changes to the pages open to search also hide the AI search score change.
- The demo shows repairs and a new phone problem. Progress logs skip repeats. Paused reports can use saved crawler rules. Recovery checks the writer in the transaction and leaves private sign-in links out of the last checkpoint.

- Rule version 26 checks preferred addresses within the crawl limits. Correct the canonical tag when it leads back, redirects elsewhere, fails or names another page.

- Rule version 25 checks web search access at the starting address even when no pages were saved. After a redirect, it checks the destination. Reports show confirmed blocks before unknown pages. Training access is a choice.
- Search checks use the query values sent with the request. If a private value is lost after a pause, access is unknown. Crawl again to check it.
- Passages leave out closed dialogs and misplaced titles. The heading outline skips headings used as buttons, tabs or other controls. Version 25 also handles expired search instructions and joined characters.
- Resume accepts older pauses that reached a request limit. After a redirect, the crawler waits for the host that refused robots.txt and tries again there.
- Retry-After on HTTP 503 now gives a wait instead of a broken page. Short robots.txt refusals can recover. Redirects slow down the host that answered. Request limits now show how many addresses were left out.

- Resume after a long wait or a write error. Check the printed time and report path. The second interrupt exits immediately.
- Revalidation keeps the settled site history within one project. Reports separate pages, addresses and robots.txt denials.
- Rule version 24 corrects control and image names, heading examples and canonical loops. Search exclusions no longer appear as fixes.

New crawls need a fresh baseline because the rules and URL comparisons changed, and old crawls keep their findings.

### Pauses and reports

- Run the command again if you interrupt the first lookup. Resume can now finish the final checks without repeating page requests. Revalidation checks the address after redirects.
- Audits show how long until the next try. Two addresses in a row that still return HTTP 429 pause the audit only if it can read more. The new `run.read` field counts neither refusals nor failures.
- A paused audit with saved pages writes an unfinished report. Resume updates those files if they are unchanged and writable. Otherwise it prints a new path. A sitemap that exactly fills its allowance is complete.
- Rule version 23 counts protected email links, uses accessible names for headings and leaves pages marked `noindex` out of search checks.
- See short element examples in `technical.html`, `report.json` and `crawl issues`. The printable stakeholder report starts with one request and groups link previews and crawler access.
- Reports explain which links were left out. Windows users no longer see Unix file permission advice.

### First audit

- Start offline with `site-lens demo`. It prints the report to open.
- See the run number before the first request. Follow progress on standard error. Press Ctrl+C once to pause a wait or request. The printed command resumes the audit and writes its report.
- Audits prefer nearby links and mix sections. Addresses that robots.txt keeps out come last, so they do not use up the sample. Sitemap reading stops at 1,000 entries or 20 times the page limit, whichever is greater. Use `--no-sitemaps` to skip it. Use `--user-agent` only on your own sites.
- Reports keep up to 200 unread address examples. `coverage.unread_omitted` counts the rest. `sample_health` covers observed pages. Only strict health affects score comparisons.
- Stakeholder reports explain each finding and show affected addresses. Technical reports keep the detailed evidence. Comparison tables sum hidden changes. Training restrictions are policy choices.
- Rule version 22 recognizes Schema.org types in Microdata and RDFa. Wide letters count twice in titles and descriptions. Unavailable word counts and medians can be null.
- New database files use mode 0600 and new folders use 0700. Existing files keep their permissions.

### Run an audit

- Use `site-lens audit <url>` to check a site, write offline reports and see up to three fixes. The summary names the run and explains any missing score.
- Progress, status and reports agree on how many addresses were read, saved and left waiting. If one host runs out of requests, the crawler continues on the others.
- Press Ctrl+C once to pause. You can resume after a move to or from `www` or a refused robots file. If a pause came from an incompatible version, start another crawl.
- Crawls can share a database. Lists and status open it read-only. Output files cannot replace the database or its SQLite side files. A database of another program is refused and never changed.

Links such as `/article.php?id=13` have no query limit by default.
[Calendar and session limits](docs/crawl-growth.md) allow twelve pages per calendar
and five session IDs per path. If a limit leaves addresses out, look for
`budget` and the count beside each setting.

### Follow links and site rules

- A link from HTTP to HTTPS on the same host and default ports stays in the crawl. The HTTPS site has its own robots.txt rules.
- The starting address and its sitemap can move to HTTPS or switch to or from `www`. The crawler shows other destinations without contacting them. The lookup counts toward the limits and can supply the first page.
- After HTTP 429, the crawler gives the site time to recover. It retries `robots.txt` once for waits up to one minute. The first address check also retries once after HTTP 429 or a server error, within the same limits. Longer waits leave addresses pending. The crawler reports any `Crawl-delay` above 30 seconds and uses 30 seconds.
- A `robots.txt` that redirects to another public host is followed there, and its rules apply to the first site. No page of the other host is read.
- For `robots.txt`, other 4xx responses let the crawl continue. A refusal leaves other crawlers’ access unknown. The crawler reads complete rules within the first 512 KiB. It checks blocked paths in both the original encoding and UTF-8.
- Unreadable compression stops the affected page or sitemap. If the crawler cannot read the robots rules, it defers that site.
- The crawler reads plain text sitemaps and XML sitemaps in older encodings. Check the report for missing files and malformed addresses.

### Read pages

- The crawler checks the response header, byte order mark and page head for the text encoding. It reports invalid labels. It ignores template content and keeps SVG titles separate from page titles.
- Links in image maps, links with spaces and relative links use the page’s address and any base address in the head. Equivalent escapes compare alike. Different ports count as different sites.
- New checks flag pages with no visible text, invalid structured data, conflicting or broken preferred addresses, circular references and invalid alternate language tags.
- Accessibility checks cover button names, form labels and images that use only `srcset`. Reports count each affected control. A named link passes even without visible text. A removed link no longer counts as a repair.
- The accessibility score covers only the checks that ran. It cannot prove that a site meets an accessibility standard.

### Review the results

- Reports reserve P0 for errors and broken key pages. They distinguish confirmed broken addresses from incomplete responses. Comparisons show page and issue totals first and count repeated HTTP 410 failures.
- A page reached by redirect counts at its own address in `check`, `query` and `compare`. Changing link order gives the same verdict. Try the local release check in the README.
- Empty crawls explain what to do next and normally exit 1. With `--revision`, a recorded page response, including a redirect, lets the crawl exit 0 so `check` can decide. A report still needs a saved page.
- Queries read less data on large runs. Unknown filters, invalid project names and impossible analytics dates or counts produce errors.

## 0.3.0 · 2026-12-19

First public open-source release under the MIT license.

### Highlights

- Added root MIT `LICENSE`, GitHub issue/PR templates, pinned workflow security checks (`pinact` and `zizmor`), and a multi-platform Homebrew tap formula generator (`scripts/write-homebrew-formula.sh`).
- Fixed per-command `--help` / `-h` rendering across all 16 CLI commands so every command prints clean usage text with exit code `0`.
- Prevented mid-word wrapping on severity pills, column headers, and compact metadata columns in offline HTML reports (`stakeholder.html` and `technical.html`).
- Overhauled `README.md` and `docs/architecture/overview.md` with light/dark vector diagrams and real high-DPI offline report screenshots, and removed unused design mockup assets from the repository.

## 0.2.0 · 2026-12-12

Site Lens now connects a crawl to the evidence behind a release decision.
Trace how a reader reaches a page, check what an AI answer cites and verify
a repair against a saved baseline. The core CLI works without an account or
an external runtime.

### Audit and retest

- Run `site-lens demo` to crawl a two-page example and verify two repairs
  offline. Extracted binary packages include their own quickstart.
- The rule catalogue now includes checks for unexpanded template variables
  and outdated years in titles.
- Database paths now preserve literal question marks, percent signs and
  fragments on both writes and read-only replays.
- Accessibility reviews sum all initial scan findings deterministically.
- Preview reviews can check a declared public canonical origin and
  project absolute links onto saved local pages without fetching public
  URLs. Observed and projected paths are reported separately.
- Robots and guide checks flag HTML fallback documents. Comparisons
  require positive text evidence to confirm a missing guide was repaired.
- Field data imports accept archived PageSpeed Insights responses with
  explicit devices and collection dates.
- Crawl attempts preserve redirect hops, retries and final destinations.
  Request budgets and robots policy also cover sitemap and auxiliary files.
- Stored and replayed findings share evaluation logic. Coverage-aware
  comparisons distinguish confirmed repairs from missing observations.
- Reports expose indexing and snippet controls, owner intent and provider
  simulations separately. Optional training exclusions and missing guides
  no longer reduce health. Incomplete evidence can produce null scores.
- Route inventories, sitemap and feed evidence, and dated analytics
  observations support offline audits. Aggregate exports keep detailed
  evidence local.

### Release decisions and search evidence

- Release contracts provide owner-grouped verdicts with expiring waivers.
  A local passage benchmark tests exact search, BM25 and recorded results.
- Release checks use the same URL identity as the crawler. Missing baselines
  stay incomplete for change-only checks. Direct violations on the new
  build still block a release.
- Numeric evidence checks distinguish a price of 8 from 88 or 8.8, even
  when a phrase repeats within the same passage.
- New crawls store passage evidence. Earlier snapshots can
  supply ranking observations but cannot certify absent passages.
- Regional profiles support paired language comparisons, alternate link
  audits, script-aware text analysis and per-template thresholds.
- Structured data reviews resolve local JSON-LD references and compare
  selected claims to recorded page evidence.
- Saved runs include optional source-to-browser comparisons and versioned
  field, lab and accessibility measurements. The Go binary remains
  independent of Node and browser installations.

### Large sites and ongoing review

- Schema 8 supports deliberate pause and resume, URL family limits,
  conditional HTTP retrieval and opt-in multi-origin workers.
- Link occurrence exports, shortest paths, bottlenecks, proposed-link
  simulations and text overlap reviews operate on saved evidence offline.
  Previously deduplicated link anchors have unknown original positions.

- Four read-only reviews now cover dated claims, search intent, matched
  release outcomes and answer citations. Each supports private HTML,
  Markdown and JSON bundles with SHA-256 receipts.
- The optional local BAML worker produces simulated trials from stored
  retrieval results. A separate offline evaluator checks quoted text
  against captured passages and keeps human judgments independent.

- Versioned profiles check captured routes against owner expectations.
  Repeated runs support a keyboard-accessible release review with
  assignments, expiring exceptions and per-subject retest evidence.
- Local schedules support no-write previews, locking, missed slots and
  retention of verified report packages. Listing exports, experimental
  channel comparisons and quarterly rule reviews are separate inputs.
- Historical conformance checks exercise seven database shapes,
  archived reports, backup restore and a bounded graph calculation.

### Packages and upgrades

The macOS and Linux archives cover arm64 and amd64. Each target includes
dependency notices and has a separate software bill of materials. Verify
the archive against the checksums before installation. Build provenance is
unsigned.

Back up the database before opening it for writes. New URL identities retain
host variants, path separators and query order. Version `url-v3` also
unifies IDNA names and escape casing. A fresh crawl records facts
absent from older snapshots. Automation should handle missing metrics and
incompatible comparisons explicitly. See the
[report contract](docs/reporting-and-longitudinal-tracking.md) and
[rollback procedure](docs/runbooks/release.md#rollback).

# Local release review desk

The release desk is a private, keyboard-accessible HTML file built from
the same release decisions as [the CLI gate](release-checks.md).
It opens without a web server. Assignments and waivers are explicit
edits to new local plans. Viewing a finding cannot change a crawl, approve
a release, install a schedule or contact another person.

## Try the three-build exercise

From a checkout with Go, cached modules and Python 3.9 or newer, run

```sh
work="$(mktemp -d)"
GOPROXY=off go build -o "$work/site-lens" ./cmd/site-lens
python3 scripts/desk-demo.py "$work/site-lens" --out "$work/review"
```

Open the printed `latest/review.html` file. A temporary loopback origin
served a healthy baseline, a regression and a partial repair. The server
shut down before the review began. The demo checks the CLI decision against
the HTML bundle's JSON, assigns a new public noindex finding, grants a
short title waiver and confirms a later repair. An exclusion remains open.
The redacted counts in `summary/index.html` omit every owner, path, ID
and note. The demo verifies that the database bytes did not change.

## Review a real release

Start with two saved captures and a [release contract](release-checks.md).
Use the actual run IDs from the same database. Choose a new name for
each plan and output directory. The initial date defaults to today in UTC.
Set it explicitly to reproduce an earlier review.

```sh
site-lens desk init --base 1 --contract release.json --out plan.json
site-lens --db audit.db review desk --run 2 --file plan.json --out review-2
site-lens --db audit.db review desk --run 2 --file plan.json --format json
```

The full private JSON includes `decision`, `visits`, `controls`, route
evidence, cohort annotations and capture settings. In the HTML use Tab
for section links, arrow keys to select a filter and Enter or Space to
open a control. The expanded row includes a copyable ID, witnesses,
owner, retest and example local commands. You can also inspect a specific
control in JSON through the CLI.

```sh
# Copy a control_id from the HTML, review JSON or check decision.
id='control-REPLACE_WITH_YOUR_ID'
site-lens --db audit.db desk explain --run 2 --file plan.json --id "$id"
site-lens --db audit.db desk assign --run 2 --file plan.json --id "$id" \
  --owner "Site operations" --note "Inspect the preview response headers" \
  --retest "Confirm a direct HTTP 200 and unrestricted indexing" --out assigned.json
```

A control ID is derived from the normalized target origin, exact
contract path and control code, independently of the run, owner or wording.
It identifies a route-level decision. Several broken links on a single
route share an ID. Each target remains a separate witness.
For provider mismatches the subject includes product, purpose and owner
intent. A change in the owner's preference alone cannot establish repair.

### Waive an observed failure

Only apply the following workflow for an approved exception. Use a future
expiry and the correct owning team. A waiver covers the entire path and
code, including all of that control's failing subjects. It never excuses
unobserved coverage, incompatible settings or missing measurements.

```sh
site-lens --db audit.db desk waive --run 2 --file assigned.json --id "$id" \
  --owner "Release reviewer" --reason "Approved temporary exception" \
  --expires 2027-01-20 --out exception.json
site-lens desk contract --file exception.json --out reviewed-release.json
site-lens --db audit.db check --base 1 --target 2 --contract reviewed-release.json
```

`desk waive` writes a proposed contract inside a new plan. The original
contract is unchanged. `desk contract` extracts that exact decision input.
The live `check` command always evaluates expiry at the current UTC date.
The HTML desk is an as-of replay. Refresh its date before relying on it.
Waivers expire at the start of their stated UTC day.

### Verify a later result

Crawl the later release using the same original settings and inventory.
The retest consumes saved evidence only. If the original contract pinned
a revision, pass the expected revision of the new deployment explicitly.

```sh
site-lens --db audit.db desk retest --run 2 --file assigned.json --id "$id" \
  --target 3 --revision release-3 --out retested.json
site-lens --db audit.db review desk --run 3 --file retested.json --out review-3
site-lens --db audit.db desk share --run 3 --file retested.json --out counts-3
```

The earlier target joins the history. The baseline remains fixed.
A prior failure followed by a comparable, eligible repair becomes
`verified`. A retained broken link must have its own successful test.
Removal needs a complete saved source page. An unrelated successful
target cannot clear the failure. A waived control remains visible.
A route can have several controls with different outcomes. An unverified
control can remain even if the latest baseline comparison has no new
regressions. Use the full check for the current release decision.

## Plan v1

A plan contains the entire `contract`, positive `base_run_id`, an
`as_of` UTC date and integer `version` 1. Optional `history` is an
ordered list of earlier candidate run IDs, excluding both the baseline and
current target. Use increasing IDs and nonoverlapping captures. Production
requires one site. A preview can have a different origin, with every
candidate at the same target site. Older checks show underlying evidence
without backdating the new waiver or revision requirement.

To annotate a cohort, add a top-level field like the following to a
copy of a generated plan. Every path must appear in its release contract.

```json
{
  "cohorts": [
    {
      "name": "Signup journey",
      "annotation": "Review both the public form and its confirmation page.",
      "paths": ["/signup/", "/confirmation/"]
    }
  ]
}
```

Only unique lowercase keys and known fields are supported. Limits are
4 MiB, 1,000 routes, 12 historical candidates, 2,000 assignments and
64 cohorts. Preserve the original plan bytes for the recorded digest.
Edits include a parent SHA-256. Digests detect drift. Local plan files
are neither signed approvals nor an authenticated identity system.
Keep review directories private. `desk share` creates aggregate files in
a new private directory. Review them manually before any external delivery.

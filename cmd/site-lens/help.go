package main

import (
	"strings"
)

var commandHelpText = map[string]string{
	"audit": `site-lens audit — Crawl a site and write an offline report

Usage:
  site-lens audit <url> [--no-sitemaps] [--user-agent <name>] [--max-urls <n>] [--delay <s>] [--out <new-folder>]

Tries up to 100 addresses by default. Links come first. Use --no-sitemaps to
skip sitemap discovery. A sample score covers only the pages read.
Use --user-agent only on your own sites.
Open stakeholder.html in ./site-lens-report-<host>-<date> or your new folder.
`,
	"demo": `site-lens demo — Run an offline two-crawl verification demo

Usage:
  site-lens demo [--out <new-directory>]

Starts a temporary local loopback server, crawls a two-page fixture twice,
verifies two repairs (missing title and 404 guide link), and writes both
private HTML/JSON reports and a redacted aggregate summary.
`,
	"project": `site-lens project — Manage local projects

Usage:
  site-lens [--db <path>] project init --slug <slug> [--name <name>] [--url <url>]
  site-lens [--db <path>] project list
`,
	"crawl": `site-lens crawl — Crawl sites, inspect AI readiness, and list deterministic rules

Usage:
  site-lens crawl run <url> [--user-agent <name>] [--project <slug>] [--max-urls <n>] [--depth <n>] [--delay <s>]
                      [--workers <n>] [--profile <profile.json>] [--sitemap <url>[,<url>...]]
                      [--discover-sitemaps] [--inventory <file.json>] [--revision <id>]
                      [--locale-profile <name>] [--capture-validators] [--revalidate <run-id>]
                      [--pause-after <n>] [--pause-on-interrupt]
                      [--render-plan <file.json> --render-worker <trusted-worker.mjs>]
  site-lens crawl resume --run <id> [--read-again] [--pause-after <n>] [--pause-on-interrupt]
                         [--revision <expected>] [--render-worker <trusted-worker.mjs>]
  site-lens crawl ai-readiness <url> [--format text|json]
  site-lens crawl issues --run <id> [--rule <code>] [--url <page-url>]
  site-lens crawl rules [--rule <code>]
  site-lens crawl status --run <id>
  site-lens crawl list [--project <slug>]

Use --user-agent only on your own sites.
`,
	"schedule": `site-lens schedule — Run or preview a bounded local crawl schedule

Usage:
  site-lens schedule --file <plan.json> --dir <root> (--once | --foreground) [--dry-run [--at <RFC3339>]]
`,
	"rules": `site-lens rules — Review quarterly rule evidence and provider changes

Usage:
  site-lens rules review --file <quarter.json> [--format json|markdown]

To browse built-in deterministic issue rules, run:
  site-lens crawl rules [--rule <code>]
`,
	"desk": `site-lens desk — Assign, waive, explain, and retest release controls offline

Usage:
  site-lens desk init --base <id> --contract <release.json> [--as-of <YYYY-MM-DD>] --out <plan.json>
  site-lens desk explain --run <id> --file <plan.json> --id <control-id>
  site-lens desk assign --run <id> --file <plan.json> --id <control-id> --owner <team> --note <text> --retest <text> --out <new-plan.json>
  site-lens desk waive --run <id> --file <plan.json> --id <control-id> --owner <team> --reason <text> --expires <YYYY-MM-DD> --out <new-plan.json>
  site-lens desk retest --run <id> --file <plan.json> --id <control-id> --target <later-id> [--as-of <YYYY-MM-DD>] [--revision <id>] [--out <new-plan.json>]
  site-lens desk contract --file <plan.json> --out <new-contract.json>
  site-lens desk share --run <id> --file <plan.json> --out <new-directory>
`,
	"profile": `site-lens profile — Validate a site profile JSON file without crawling

Usage:
  site-lens profile validate --file <profile.json> [--as-of <YYYY-MM-DD>]
`,
	"review": `site-lens review — Run read-only offline reviews on saved crawl evidence

Usage:
  site-lens review answers --run <id> --questions <panel.json> --file <answers.json> [--format markdown|json|html|all] [--out <new-dir>] [--read-only]
  site-lens review claims|intent|outcomes|profile|listings|parity|desk --run <id> --file <plan.json> [--format markdown|json|html|all] [--out <new-dir>] [--read-only]
`,
	"report": `site-lens report — Generate offline HTML/JSON/Markdown reports and safe exports

Usage:
  site-lens report generate --run <id> [--compare <base-id>] [--out <dir>]
                            [--format all|json|markdown|stakeholder|technical]
                            [--read-only] [--re-eval]
    For report generate, use a new or empty folder with --out, or a report for the same run in the same database.
  site-lens report export --run <id> --out <new-dir> [--re-eval]
  site-lens report export-links --run <id> --out <new-file.jsonl> [--read-only]
`,
	"experience": `site-lens experience — Import or summarize field, lab, and accessibility evidence

Usage:
  site-lens experience import --run <id> --file <experience.json>
  site-lens experience summary --run <id> [--format json|markdown|html] [--read-only]
`,
	"benchmark": `site-lens benchmark — Evaluate saved crawl passages against a question panel

Usage:
  site-lens benchmark --run <id> --questions <panel.json> [--recorded <recordings.json>]
                      [--split holdout|development|all] [--format markdown|json] [--read-only]
`,
	"check": `site-lens check — Evaluate a release contract against two saved crawl runs

Usage:
  site-lens check --base <id> --target <id> --contract <file.json>
                  [--format json|markdown] [--out <new-file.json>] [--read-only] [--re-eval]

Exit codes:
  0  pass             All required checks passed and met minimum coverage
  1  execution_error  Invalid arguments, contract, database, or output error
  2  regression       One or more unwaived release violations observed
  3  incomplete       Missing evidence, wrong revision, or insufficient coverage
`,
	"compare": `site-lens compare — Compare two crawl runs longitudinally

Usage:
  site-lens compare --base <id> --target <id> [--locales]
                    [--format markdown|json] [--read-only] [--re-eval]
`,
	"query": `site-lens query — Query stored issues, URLs, links, indexing, entities, and policies

Usage:
  site-lens query --run <id>
                  [--indexing|--policy|--inventory|--locales|--entities|--render|--overlap|--graph]
                  [--project-origin <https-origin>] [--to <url>|--simulate-links <plan.json>]
                  [--issue <code>] [--category <cat>] [--severity <sev>]
                  [--url-contains <substr>]
                  [--status <code|all|2xx|3xx|4xx|5xx|broken|blocked|error|network|rate_limited|
                             file_too_large|robots_denied|robots_unavailable|out_of_scope|
                             filtered_out|budget_exceeded>]
                  [--limit <n>] [--format text|markdown|json] [--read-only] [--re-eval]
`,
	"analytics": `site-lens analytics — Import and summarize search, web, and AI referral data

Usage:
  site-lens analytics import --site <domain-or-id> --file <snapshot.json> [--source gsc|ga4|ai_referrals|combined]
  site-lens analytics summary --site <domain-or-id> [--format text|markdown|json] [--read-only]
  site-lens analytics import-observations --site <domain-or-id> --file <manifest.json> [--data <export.json|citations.csv>]
  site-lens analytics fetch --site <domain-or-id> --file <manifest.json> --token-env <name>
  site-lens analytics observations --site <domain-or-id> [--source <source>] [--scope <scope>] [--history] [--read-only]
  site-lens analytics compare --site <domain-or-id> --base <observation-id> --target <observation-id> [--read-only]
`,
	"version": `site-lens version — Print the binary version

Usage:
  site-lens version
  site-lens --version
  site-lens -v
`,
}

func requestsHelp(command string, args []string) bool {
	for i, arg := range args {
		switch arg {
		case "--help":
			return true
		case "-h":
			// A single dash can start a value, including a file named -h.
			if i > 0 && strings.HasPrefix(args[i-1], "--") && !strings.Contains(args[i-1], "=") && !isSwitch(command, args[i-1]) {
				continue
			}
			return true
		}
	}
	return len(args) > 0 && args[0] == "help"
}

// isSwitchValue accepts the long form, as in --read-only false.
func isSwitchValue(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "false", "1", "0", "yes", "no":
		return true
	}
	return false
}

func isSwitch(command, flag string) bool {
	switch flag {
	case "--inventory":
		return command == "query"
	case "--no-sitemaps", "--discover-sitemaps", "--pause-on-interrupt", "--read-again", "--capture-validators",
		"--once", "--foreground", "--dry-run", "--read-only", "--re-eval", "--update-current",
		"--overlap", "--graph", "--render", "--locales", "--entities", "--policy", "--indexing", "--history":
		return true
	}
	return false
}

func printCommandHelp(command string) bool {
	if command == "help" || command == "-h" || command == "--help" {
		printUsage()
		return true
	}
	text, ok := commandHelpText[strings.ToLower(strings.TrimSpace(command))]
	if !ok {
		return false
	}
	print(text)
	return true
}

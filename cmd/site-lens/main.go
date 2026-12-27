// Command site-lens is the CLI entry point for Site Lens.
//
// # Quick start
//
//	site-lens crawl run https://example.com
//
// This auto-creates a project named "example-com" and runs a crawl.
// For more control:
//
//	site-lens project init --slug my-site --name "My Site" --url https://example.com
//	site-lens crawl run --project my-site https://example.com
//	site-lens crawl run --sitemap https://example.com/sitemap.xml https://example.com
//	site-lens crawl issues --run 1
//	site-lens crawl status --run 1
//	site-lens crawl list --project my-site
//
// # Architecture
//
// The CLI wires together three packages that must not import each other:
//
//	cmd/site-lens ──→ internal/crawl     (orchestrator, scheduler, fetcher)
//	              ──→ internal/storage   (SQLite persistence)
//	              ──→ internal/adapter   (bridges crawl.Store ↔ storage.DB)
//
// The adapter is the key: it implements the crawl.Store interface using
// a real *storage.DB, keeping the crawl engine decoupled from SQLite.
//
// # Global flags
//
// --db <path> and --config <path> can appear anywhere in the argument
// list (before or after the command). They are extracted first, then
// the remaining args are routed to the appropriate command handler.
//
// # Configuration
//
// Defaults come from internal/config.Default(). Override with a JSON
// config file at ~/.site-lens/config.json or the --config flag.
//
// Crawl parameters (--max-urls, --depth, --delay) override config
// defaults per-run and are snapshotted into the run's config_json.
package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/render"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// version is injected at build time via -ldflags "-X main.version=X.Y.Z".
var version = "dev"

const (
	// defaultScheme makes CLI input forgiving. Operators often type
	// "example.com"; the crawler/fetcher need "https://example.com".
	defaultScheme = "https"

	// flagValueTrue is the sentinel produced by parseFlags for flags without an
	// explicit value (for example: --sitemap). Value-requiring flags check for
	// this sentinel and return a helpful error.
	flagValueTrue = "true"

	// sitemapFlagName is named because sitemap handling is special: unlike most
	// flags, repeated --sitemap values are merged instead of overwritten.
	sitemapFlagName = "sitemap"
)

func buildVersion(release string, read func() (*debug.BuildInfo, bool)) string {
	if release != "" && release != "dev" {
		return release
	}
	if info, ok := read(); ok {
		v := info.Main.Version
		dirty := ""
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && (v == "" || v == "(devel)") {
				v = setting.Value
			}
			if setting.Key == "vcs.modified" && setting.Value == "true" {
				dirty = "+dirty"
			}
		}
		if v != "" && v != "(devel)" {
			return v + dirty
		}

	}
	return "dev"
}

func main() {
	signal.Ignore(syscall.SIGPIPE)
	err := run(os.Args[1:])
	if err == nil {
		err = outputErr
	}
	if err != nil {
		if exit, ok := err.(checkExit); ok {
			os.Exit(int(exit))
		}
		fmt.Fprintf(os.Stderr, "site-lens: %s\n", normalize.Redact(storage.Explain(err).Error()))
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	globalFlags, remaining, err := extractGlobalFlags(args)
	if err != nil {
		if len(remaining) > 0 && remaining[0] == "check" {
			return emitCheckError(err)
		}
		return err
	}

	if len(remaining) == 0 {
		printUsage()
		return nil
	}

	command := remaining[0]
	rest := remaining[1:]

	switch command {
	case "help", "-h", "--help":
		if len(rest) > 1 {
			return fmt.Errorf("choose one help topic")
		}
		if len(rest) > 0 {
			if !printCommandHelp(rest[0]) {
				return fmt.Errorf("unknown command: %s", rest[0])
			}
			return nil
		}
		printUsage()
		return nil
	case "version", "--version", "-v":
		if requestsHelp(command, rest) {
			printCommandHelp("version")
			return nil
		}
		printf("site-lens %s\n", buildVersion(version, debug.ReadBuildInfo))
		return nil
	}

	if requestsHelp(command, rest) && printCommandHelp(command) {
		return nil
	}

	if err := checkOutput(globalFlags, rest); err != nil {
		if command == "check" {
			return emitCheckError(err)
		}
		return err
	}
	switch command {
	case "audit":
		return cmdAudit(rest, globalFlags)
	case "demo":
		return cmdDemo(rest, globalFlags)
	case "project":
		return cmdProject(rest, globalFlags)
	case "crawl":
		return cmdCrawl(rest, globalFlags)
	case "rules":
		return cmdRules(rest)
	case "desk":
		return cmdDesk(rest, globalFlags)
	case "profile":
		return cmdProfile(rest)
	case "review":
		return cmdReview(rest, globalFlags)
	case "report":
		return cmdReport(rest, globalFlags)
	case "check":
		return cmdCheck(rest, globalFlags)
	case "experience":
		return cmdExperience(rest, globalFlags)
	case "benchmark":
		if err := validateFlags(rest, "run questions recorded split format", "read-only", 0); err != nil {
			return err
		}
		return cmdBenchmark(rest, globalFlags)
	case "compare":
		return cmdCompare(rest, globalFlags)
	case "query":
		return cmdQuery(rest, globalFlags)
	case "analytics":
		return cmdAnalytics(rest, globalFlags)
	case "schedule":
		return cmdSchedule(rest, globalFlags)
	case "serve", "ai":
		return fmt.Errorf("%s command not yet implemented", command)
	default:
		return fmt.Errorf("unknown command: %s (try --help)", command)
	}
}

// ────────────────────────────────────────────────────────────────
// Global flag extraction
// ────────────────────────────────────────────────────────────────

var globalFlagNames = map[string]bool{
	"db":     true,
	"config": true,
}

func extractGlobalFlags(args []string) (map[string]string, []string, error) {
	flags := make(map[string]string)
	var remaining []string
	var err error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		key, value, inline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if !strings.HasPrefix(arg, "--") || !globalFlagNames[key] {
			remaining = append(remaining, arg)
			continue
		}
		if _, duplicate := flags[key]; duplicate {
			err = fmt.Errorf("duplicate global flag --%s", key)
		}
		if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			if _, command := commandHelpText[args[i+1]]; len(remaining) == 0 && command {
				err = fmt.Errorf("--%s requires a file path before %s", key, args[i+1])
				continue
			}
			i++
			value = args[i]
		}
		if strings.TrimSpace(value) == "" {
			err = fmt.Errorf("--%s requires a file path", key)
		}
		if strings.ContainsAny(value, "\r\n") {
			err = fmt.Errorf("--%s needs a path without line breaks", key)
		}
		flags[key] = value
	}
	return flags, remaining, err
}

// ────────────────────────────────────────────────────────────────
// Flag parsing (per-command)
// ────────────────────────────────────────────────────────────────

func parseFlags(args []string) (map[string]string, []string) {
	flags := make(map[string]string)
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			positional = append(positional, arg)
			continue
		}

		key := strings.TrimPrefix(arg, "--")

		if eqIdx := strings.Index(key, "="); eqIdx != -1 {
			setCommandFlag(flags, key[:eqIdx], key[eqIdx+1:])
			continue
		}

		if isSwitch("", arg) && (i+1 == len(args) || !isSwitchValue(args[i+1])) {
			setCommandFlag(flags, key, flagValueTrue)
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			setCommandFlag(flags, key, args[i+1])
			i++
		} else {
			setCommandFlag(flags, key, flagValueTrue)
		}
	}

	return flags, positional
}

// setCommandFlag stores one parsed command flag.
//
// Most flags are last-write-wins because they are scalar knobs:
//
//	--max-urls 10 --max-urls 20  => 20
//
// Sitemap is different. A crawl can have multiple sitemap inputs, so repeated
// --sitemap flags are merged into the same comma-separated representation used
// by --sitemap=a.xml,b.xml. sitemapURLsFromFlags normalizes and dedupes later.
func setCommandFlag(flags map[string]string, key, value string) {
	if key == sitemapFlagName && flags[key] != "" {
		flags[key] += "," + value
		return
	}
	flags[key] = value
}

// ────────────────────────────────────────────────────────────────
// Shared helpers
// ────────────────────────────────────────────────────────────────

func printUsage() {
	print(`site-lens — Site Lens

Usage:
  site-lens [--db <path>] [--config <path>] <command> [args...]

Commands:
  audit       Crawl a site and write an offline report
  demo        Verify two repairs on a temporary local site
  project     Manage projects
  crawl       Run and manage crawls
  schedule    Run a bounded local schedule explicitly or preview a due slot
  rules       Review quarterly rule evidence and provider changes
  desk        Assign, explain, waive and retest release controls locally
  profile     Validate a local site profile without starting a crawl
  review      Check claims, search intent, release outcomes and AI answer evidence offline
  report      Generate stakeholder, technical, JSON, and Markdown reports
  experience  Import or summarize field, lab and accessibility evidence
  benchmark   Test local search and recorded results against a question panel
  check       Evaluate release expectations against two saved runs
  compare     Compare two crawl runs longitudinally
  query       Inspect stored issues, URLs, indexing, languages, entities and browser evidence
  analytics   Import and summarize GSC, GA4, and AI/LLM referral snapshots
  version     Print the binary version

Try it locally:
  site-lens demo [--out <new-directory>]

Project commands:
  project init    --slug <slug> [--name <name>] [--url <url>]
  project list

Crawl commands:
  schedule --file <plan.json> --dir <root> (--once | --foreground) [--dry-run [--at <RFC3339>]]
  profile validate    --file <profile.json> [--as-of <YYYY-MM-DD>]
  audit               <url> [--no-sitemaps] [--user-agent <name>] [--max-urls <n>] [--delay <s>] [--out <new-folder>]
  crawl run           <url> [--user-agent <name>] [--profile <profile.json>] [--workers <n>] [--capture-validators] [--revalidate <run-id>] [--pause-after <n>] [--pause-on-interrupt] [--project <slug>] [--max-urls <n>] [--depth <n>] [--delay <s>] [--sitemap <url>[,<url>...]] [--discover-sitemaps] [--inventory <file.json>] [--revision <id>] [--locale-profile <name>] [--render-plan <file.json> --render-worker <trusted-worker.mjs>]
  crawl resume        --run <id> [--read-again] [--pause-after <n>] [--pause-on-interrupt] [--revision <expected>] [--render-worker <trusted-worker.mjs>]
  crawl ai-readiness  <url> [--format text|json]
  crawl issues        --run <id> [--rule <code>] [--url <page-url>]
  crawl rules         [--rule <code>]
  crawl status        --run <id>
  crawl list          [--project <slug>]

Report, Compare, Query & Analytics commands:
  review answers --run <id> --questions <panel.json> --file <answers.json> [--format markdown|json|html|all] [--out <new-dir>] [--read-only]
  review claims|intent|outcomes|profile|listings|parity|desk --run <id> --file <plan.json> [--format markdown|json|html|all] [--out <new-dir>] [--read-only]
  rules review --file <quarter.json> [--format json|markdown]
  desk init --base <id> --contract <release.json> [--as-of <YYYY-MM-DD>] --out <plan.json>
  desk explain --run <id> --file <plan.json> --id <control-id>
  desk assign --run <id> --file <plan.json> --id <control-id> --owner <team> --note <text> --retest <text> --out <new-plan.json>
  desk waive --run <id> --file <plan.json> --id <control-id> --owner <team> --reason <text> --expires <YYYY-MM-DD> --out <new-plan.json>
  desk retest --run <id> --file <plan.json> --id <control-id> --target <later-id> [--as-of <YYYY-MM-DD>] [--revision <id>] [--out <new-plan.json>]
  desk contract --file <plan.json> --out <new-contract.json>
  desk share --run <id> --file <plan.json> --out <new-directory>
  check --base <id> --target <id> --contract <file.json> [--format json|markdown] [--out <new-file.json>] [--read-only] [--re-eval]
  experience import --run <id> --file <experience.json>
  experience summary --run <id> [--format json|markdown|html] [--read-only]
  benchmark --run <id> --questions <panel.json> [--recorded <recordings.json>] [--split holdout|development|all] [--format markdown|json] [--read-only]
  report export-links --run <id> --out <new-file.jsonl> [--read-only]
  report export --run <id> --out <new-dir> [--re-eval]
  report generate --run <id> [--compare <base-id>] [--out <dir>] [--format all|json|markdown|stakeholder|technical] [--read-only] [--re-eval]
    For report generate, use a new or empty folder with --out, or a report for the same run in the same database.
  compare         --base <id> --target <id> [--locales] [--format markdown|json] [--read-only] [--re-eval]
  query           --run <id> [--indexing|--policy|--inventory|--locales|--entities|--render|--overlap|--graph [--project-origin <https-origin>] [--to <url>|--simulate-links <plan.json>]] [--issue <code>] [--category <cat>] [--severity <sev>] [--url-contains <substr>] [--status <all|code|2xx|3xx|4xx|5xx|broken|blocked|error|network|rate_limited|…>] [--limit <n>] [--format text|markdown|json] [--read-only] [--re-eval]
  analytics import-observations --site <domain-or-id> --file <manifest.json> [--data <export.json|citations.csv>]
  analytics fetch --site <domain-or-id> --file <manifest.json> --token-env <name>
  analytics observations --site <domain-or-id> [--source <source>] [--scope <scope>] [--history] [--read-only]
  analytics compare --site <domain-or-id> --base <observation-id> --target <observation-id> [--read-only]
  analytics import  --site <domain-or-id> --file <snapshot.json> [--source gsc|ga4|ai_referrals|combined]
  analytics summary --site <domain-or-id> [--format text|markdown|json] [--read-only]

Examples:
  site-lens project init --slug my-site --name "My Site" --url https://example.com
  site-lens crawl run https://example.com
  site-lens crawl ai-readiness https://example.com
  site-lens crawl issues --run 1
  site-lens report generate --run 1 --format markdown --read-only --re-eval
  site-lens report generate --run 2 --compare 1 --out ./reports/2026-06-01
  site-lens compare --base 1 --target 2 --format markdown
  site-lens query --run 1 --category AI/GEO --format json --read-only
  site-lens analytics import --site example.com --file ./analytics-snapshot.json
`)
}

// noDatabase is the path of a database that does not exist.
type noDatabase string

func (path noDatabase) Error() string {
	return fmt.Sprintf("there is no Site Lens database at %s. Check --db, or start with site-lens audit <url>", string(path))
}

func (noDatabase) Is(target error) bool { return target == fs.ErrNotExist }

// openSavedDB serves commands that need earlier results. A typing error in --db
// must not leave a new, empty database behind.
func openSavedDB(globalFlags map[string]string) (*storage.DB, *config.Config, error) {
	return openDBAt(globalFlags, func(path string) error {
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.Size() == 0 {
			return noDatabase(path)
		}
		return err
	})
}

func openDB(globalFlags map[string]string) (*storage.DB, *config.Config, error) {
	return openDBAt(globalFlags, func(string) error { return nil })
}

func openDBAt(globalFlags map[string]string, check func(path string) error) (*storage.DB, *config.Config, error) {
	cfg := config.Default()
	if p, ok := globalFlags["config"]; ok {
		var err error
		cfg, err = config.Load(p)
		if err != nil {
			return nil, nil, fmt.Errorf("load config: %w", err)
		}
	}

	dbPath := cfg.DBPath
	if p, ok := globalFlags["db"]; ok {
		dbPath = p
	}

	if err := check(dbPath); err != nil {
		return nil, nil, err
	}
	db, err := storage.Open(dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open database %s: %w", dbPath, err)
	}
	warnDatabase(dbPath)
	return db, cfg, nil
}

// ensureHTTPURL converts friendly CLI input into a fetchable HTTP(S) URL.
//
// Accepted forms:
//
//	example.com/page        -> https://example.com/page
//	//example.com/page      -> https://example.com/page
//	http://example.com      -> http://example.com
//	https://example.com     -> https://example.com
//
// Rejecting non-HTTP schemes here keeps bad CLI input from reaching the
// scheduler, storage, or fetcher where the error would be harder to explain.
func ensureHTTPURL(raw string) (string, *url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, fmt.Errorf("URL is empty")
	}

	candidate := raw
	if strings.HasPrefix(candidate, "//") {
		candidate = defaultScheme + ":" + candidate
	} else if !strings.Contains(candidate, "://") {
		candidate = defaultScheme + "://" + candidate
	}

	parsedURL, err := url.Parse(candidate)
	if err != nil {
		return "", nil, err
	}
	parsedURL.Scheme = strings.ToLower(parsedURL.Scheme)
	parsedURL.Host = strings.ToLower(parsedURL.Host)
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", nil, fmt.Errorf("unsupported URL scheme %q", parsedURL.Scheme)
	}
	if parsedURL.User != nil {
		return "", nil, fmt.Errorf("URL credentials are unsupported")
	}
	if parsedURL.Hostname() == "" {
		return "", nil, fmt.Errorf("URL host is required")
	}
	parsedURL.Host, err = normalize.HTTPHost(parsedURL)
	if err != nil {
		return "", nil, fmt.Errorf("invalid URL host: %w", err)
	}
	normalize.PreserveEncodedPath(parsedURL)
	parsedURL.RawQuery = normalize.EscapeQuery(parsedURL.RawQuery)
	return parsedURL.String(), parsedURL, nil
}

// sitemapURLsFromFlags parses the --sitemap flag into normalized sitemap URLs.
//
// Users can provide either form:
//
//	--sitemap https://example.com/sitemap.xml,https://example.com/blog.xml
//	--sitemap https://example.com/sitemap.xml --sitemap https://example.com/blog.xml
//
// The command parser merges repeated flags; this helper validates, normalizes,
// and dedupes the final list. A bare --sitemap with no value is rejected.
func sitemapURLsFromFlags(flags map[string]string) ([]string, error) {
	value := strings.TrimSpace(flags[sitemapFlagName])
	if value == "" {
		return nil, nil
	}
	if value == flagValueTrue {
		return nil, fmt.Errorf("--sitemap requires a URL")
	}

	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		raw := strings.TrimSpace(part)
		if raw == "" || raw == flagValueTrue {
			continue
		}
		normalized, _, err := ensureHTTPURL(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid sitemap URL %q: %w", raw, err)
		}
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--sitemap requires at least one URL")
	}
	return out, nil
}

func resolveProject(db *storage.DB, flags map[string]string, domain string) (*storage.Project, error) {
	slug := flags["project"]
	if slug == "" {
		slug = siteSlug(domain)
	}

	if flags["project"] == "" {
		// The project that has the site comes first, whatever its name is.
		// example.com and www.example.com are one site to its owner.
		for _, name := range []string{domain, otherName(domain)} {
			if proj, err := siteOwner(db, name); err != nil || proj != nil {
				return proj, err
			}
		}
	}
	var proj *storage.Project
	var err error
	for i, base := 2, slug; ; i++ {
		if proj, err = db.GetProjectBySlug(slug); err != nil {
			return nil, fmt.Errorf("lookup project %q: %w", slug, err)
		}
		if proj == nil {
			break
		}
		if flags["project"] != "" {
			return proj, nil
		}
		// Another site can have a project with this name already.
		sites, err := db.ListSites(proj.ID)
		if err != nil {
			return nil, err
		}
		if len(sites) == 0 || slices.ContainsFunc(sites, func(s *storage.Site) bool { return s.BaseDomain == domain || s.BaseDomain == otherName(domain) }) {
			return proj, nil
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}

	name := flags["name"]
	if name == "" {
		name = domain
	}
	if err := checkNewSlug(slug); err != nil {
		return nil, err
	}
	proj, err = db.CreateProject(slug, name, "")
	if err != nil {
		if winner, lookup := db.GetProjectBySlug(slug); lookup == nil && winner != nil {
			return winner, nil
		}
		return nil, fmt.Errorf("create project %q: %w", slug, err)
	}
	return proj, nil
}

// siteSlug also names the folder of the reports. Windows allows no colon there,
// and a host with a port has one. Version 0.4.0 kept it.
func siteSlug(domain string) string {
	return strings.NewReplacer(".", "-", ":", "-").Replace(domain)
}

// siteOwner finds the project that has this site. Of several, the one named
// after the site wins. Without such a name the choice stays open.
func siteOwner(db *storage.DB, domain string) (*storage.Project, error) {
	projects, err := db.ListProjects()
	if err != nil {
		return nil, err
	}
	var owners []*storage.Project
	for _, p := range projects {
		known, err := hasSite(db, p.ID, domain)
		if err != nil {
			return nil, err
		}
		if known && (p.Slug == siteSlug(domain) || p.Slug == strings.ReplaceAll(domain, ".", "-")) {
			return p, nil
		}
		if known {
			owners = append(owners, p)
		}
	}
	if len(owners) != 1 {
		return nil, nil
	}
	return owners[0], nil
}

// ownerProject finds the project that has the other form of the address
// already. An earlier version could give each form a project of its own.
func ownerProject(db *storage.DB, proj *storage.Project, typed, settled string) (*storage.Project, error) {
	if settled != otherName(typed) {
		return proj, nil
	}
	if known, err := hasSite(db, proj.ID, settled); err != nil || known {
		return proj, err
	}
	owner, err := siteOwner(db, settled)
	if err != nil || owner == nil {
		return proj, err
	}
	return owner, nil
}

func otherName(domain string) string {
	if bare, ok := strings.CutPrefix(domain, "www."); ok {
		return bare
	}
	return "www." + domain
}

func hasSite(db *storage.DB, projectID int64, domains ...string) (bool, error) {
	sites, err := db.ListSites(projectID)
	return slices.ContainsFunc(sites, func(s *storage.Site) bool { return slices.Contains(domains, s.BaseDomain) }), err
}

func resolveSite(db *storage.DB, projectID int64, baseURL, baseDomain string) (*storage.Site, error) {
	return db.ResolveSite(projectID, baseURL, baseDomain)
}

func signalContext() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		select {
		case <-sigCh:
			fmt.Fprintf(os.Stderr, "\nInterrupted — shutting down gracefully...\n")
			cancel()
		case <-ctx.Done():
		}
		signal.Stop(sigCh)
	}()

	return ctx, cancel
}

// ────────────────────────────────────────────────────────────────
// project commands
// ────────────────────────────────────────────────────────────────

func cmdProject(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("project: expected subcommand (init, list)")
	}

	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}

	switch sub {
	case "init":
		if err := validateFlags(args, "name slug url", "", 1); err != nil {
			return err
		}
		return cmdProjectInit(fl, globalFlags)
	case "list":
		if err := validateFlags(args, "", "read-only", 1); err != nil {
			return err
		}
		return cmdProjectList(fl, globalFlags)
	default:
		return fmt.Errorf("project: unknown subcommand %q (try init, list)", sub)
	}
}

func validProjectSlug(slug string) bool {
	return filepath.IsLocal(slug) && filepath.Base(slug) == slug && slug != "." && !strings.ContainsAny(slug, "\\\x00") && len(slug) <= 255
}

var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)

// checkNewSlug also refuses what Windows does not allow in a folder name.
// Projects from older versions can have a colon and keep working.
func checkNewSlug(slug string) error {
	if !validProjectSlug(slug) || strings.ContainsAny(slug, `:*?"<>|`) || strings.ContainsFunc(slug, unicode.IsControl) || strings.TrimRight(slug, ". ") != slug || reservedName.MatchString(slug) {
		return fmt.Errorf("%q cannot be a project folder. Use letters, digits and hyphens in the slug, such as my-site", slug)
	}
	return nil
}

func cmdProjectInit(flags map[string]string, globalFlags map[string]string) error {
	slug := flags["slug"]
	if slug == "" {
		return fmt.Errorf("project init: --slug is required")
	}

	if err := checkNewSlug(slug); err != nil {
		return err
	}
	var normalizedURL string
	var u *url.URL
	if siteURL := flags["url"]; siteURL != "" {
		var err error
		normalizedURL, u, err = ensureHTTPURL(siteURL)
		if err != nil {
			return fmt.Errorf("check the site URL in --url: %w", err)
		}
	}
	name := flags["name"]
	if name == "" {
		name = slug
	}

	db, _, err := openDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	proj, err := db.CreateProject(slug, name, "")
	if err != nil {
		return fmt.Errorf("create project: %w", err)
	}
	printf("Created project %q (id=%d, name=%q)\n", proj.Slug, proj.ID, proj.Name)

	if u != nil {
		site, err := db.CreateSite(proj.ID, normalize.RedactURL(normalizedURL), u.Host, "")
		if err != nil {
			return fmt.Errorf("create site: %w", err)
		}
		printf("Created site %s (id=%d) in project %q\n", site.BaseDomain, site.ID, proj.Slug)
	}

	return nil
}

const noProjects = "No projects. Create one with: site-lens project init --slug <name>"

func cmdProjectList(flags map[string]string, globalFlags map[string]string) error {
	db, _, err := openDBMode(globalFlags, true)
	if errors.Is(err, fs.ErrNotExist) {
		println(noProjects) // Nothing was saved yet.
		return nil
	}
	if err != nil {
		return err
	}
	defer db.Close()

	projects, err := db.ListProjects()
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}

	if len(projects) == 0 {
		println(noProjects)
		return nil
	}

	printf("%-4s %-20s %-20s %s\n", "ID", "Slug", "Name", "Created")
	for _, p := range projects {
		printf("%-4d %-20s %-20s %s\n", p.ID, p.Slug, p.Name, p.CreatedAt)
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// crawl commands
// ────────────────────────────────────────────────────────────────

func cmdCrawl(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("crawl: expected subcommand (run, resume, ai-readiness, issues, rules, status, list)")
	}

	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}

	if strings.ContainsAny(fl["render-worker"], "\r\n") {
		return fmt.Errorf("--render-worker needs a path without line breaks")
	}
	switch sub {
	case "resume":
		if err := validateFlags(args, "run revision pause-after render-worker", "pause-on-interrupt read-again", 1); err != nil {
			return fmt.Errorf("crawl resume: %w", err)
		}
		return cmdCrawlResume(fl, globalFlags)
	case "run":
		if err := validateFlags(args, "user-agent profile workers revalidate pause-after revision render-plan render-worker locale-profile inventory sitemap name project max-urls depth delay", "discover-sitemaps pause-on-interrupt capture-validators", 2); err != nil {
			return fmt.Errorf("crawl run: %w", err)
		}
		return cmdCrawlRun(fl, positional[1:], globalFlags, nil)
	case "ai-readiness":
		if err := validateFlags(args, "format", "", 2); err != nil {
			return err
		}
		switch strings.ToLower(fl["format"]) {
		case "", "text", "json":
		default:
			return fmt.Errorf("use --format text or json")
		}
		return cmdCrawlAIReadiness(fl, positional[1:])
	case "issues", "rules":
		values := "rule"
		if sub == "issues" {
			values = "run rule url"
		}
		if err := validateFlags(args, values, "", 1); err != nil {
			return err
		}
		if sub == "issues" {
			if _, err := requiredRunID("crawl issues", fl); err != nil {
				return err
			}
		}
		if err := validateIssueFilters(fl); err != nil {
			return err
		}
		if sub == "rules" {
			return cmdCrawlRules(fl)
		}
		return cmdCrawlIssues(fl, globalFlags)

	case "status":
		if err := validateFlags(args, "run", "read-only", 1); err != nil {
			return err
		}
		return cmdCrawlStatus(fl, globalFlags)
	case "list":
		if err := validateFlags(args, "project", "read-only", 1); err != nil {
			return err
		}
		return cmdCrawlList(fl, globalFlags)
	default:
		return fmt.Errorf("crawl: unknown subcommand %q (try run, resume, ai-readiness, issues, rules, status, list)", sub)
	}
}

var issueSeverityPrintOrder = []seo.IssueSeverity{
	seo.IssueError,
	seo.IssueWarning,
	seo.IssueInfo,
}

var issueCategoryPrintOrder = []seo.IssueCategory{
	seo.IssueCategorySEO,
	seo.IssueCategoryAIGEO,
	seo.IssueCategoryAccessibility,
	seo.IssueCategoryTechnical,
	seo.IssueCategoryContent,
	seo.IssueCategoryMobile,
	seo.IssueCategorySocial,
	seo.IssueCategoryPerformance,
}

// cmdCrawlRules prints the deterministic rule catalog.
//
// This is the CLI version of a GRC controls page: users can list controls, open
// one control, read why it matters, see evidence fields, and follow remediation
// steps before rerunning `crawl issues --rule ...`.
func cmdCrawlRules(flags map[string]string) error {
	if rawRule := strings.TrimSpace(flags["rule"]); rawRule != "" {
		if rawRule == flagValueTrue {
			return fmt.Errorf("crawl rules: --rule requires an issue code")
		}
		definition, ok := extract.IssueRuleDefinition(rawRule)
		if !ok {
			return fmt.Errorf("crawl rules: unknown issue rule %q", rawRule)
		}
		printIssueRuleDefinition(definition)
		return nil
	}

	definitions := extract.IssueRuleDefinitions()
	println("Deterministic extraction rules")
	println("Use `site-lens crawl rules --rule <code>` to see remediation guidance.")
	println()
	printf("%-34s %-12s %-15s %s\n", "Code", "Severity", "Category", "Title")
	for _, definition := range definitions {
		printf("%-34s %-12s %-15s %s\n", definition.Code, definition.Severity, definition.Category, definition.Title)
	}
	return nil
}

func printIssueRuleDefinition(definition seo.IssueRuleDefinition) {
	printf("Rule:        %s\n", definition.Code)
	printf("Title:       %s\n", definition.Title)
	printf("Severity:    %s\n", definition.Severity)
	printf("Category:    %s\n", definition.Category)
	printf("Summary:     %s\n", definition.Summary)
	printf("Why:         %s\n", definition.WhyItMatters)
	if len(definition.EvidenceFields) > 0 {
		printf("Evidence:    %s\n", strings.Join(definition.EvidenceFields, ", "))
	}
	if len(definition.HowToFix) > 0 {
		println("How to fix:")
		for _, step := range definition.HowToFix {
			printf("  - %s\n", step)
		}
	}
}

func cmdCrawlRun(flags map[string]string, positional []string, globalFlags map[string]string, audit *auditOptions) error {
	if len(positional) == 0 {
		return fmt.Errorf("crawl run: URL is required\nUsage: site-lens crawl run [--project <slug>] <url>")
	}
	rawURL, parsedURL, err := ensureHTTPURL(positional[0])
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", positional[0], err)
	}
	domain := parsedURL.Host

	if slug := flags["project"]; slug != "" && !validProjectSlug(slug) {
		return fmt.Errorf("use one folder name for --project, such as my-site")
	}
	sitemapURLs, err := sitemapURLsFromFlags(flags)
	if err != nil {
		return err
	}

	open := openDB
	if flags["revalidate"] != "" {
		open = openSavedDB
	}
	db, cfg, err := open(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := cfg.ProviderPolicy.Validate(); err != nil {
		return err
	}
	filters, err := cfg.Crawl.Filters.Compile()
	if err != nil {
		return err
	}
	if revision, ok := flags["revision"]; ok && (revision == flagValueTrue || !config.ValidRevision(revision)) {
		return fmt.Errorf("--revision requires a valid source identifier")
	}
	runtimeCfg := seo.RuntimeConfig{
		Growth:         cfg.Crawl.Growth,
		EntityProfiles: cfg.EntityProfiles,
		SourceRevision: flags["revision"], IncludeRules: len(cfg.Crawl.Filters.Include), ExcludeRules: len(cfg.Crawl.Filters.Exclude),
		DiscoverSitemaps:     boolFlag(flags, "discover-sitemaps"),
		SeedURL:              normalize.RedactURL(rawURL),
		NormalizationVersion: normalize.Version,
		MaxRequests:          cfg.Crawl.MaxRequests,
		MaxRequestsPerOrigin: cfg.Crawl.MaxRequestsPerOrigin,
		MaxBytes:             cfg.Crawl.MaxBytes,
		MaxDurationSeconds:   cfg.Crawl.MaxDurationSeconds,
		MaxDepth:             cfg.Crawl.MaxDepth,
		MaxURLs:              cfg.Crawl.MaxURLs,
		Delay:                cfg.Crawl.Delay,
		FollowRedirects:      cfg.Crawl.FollowRedirects,
		CrawlExternal:        cfg.Crawl.CrawlExternal,
		UserAgent:            cfg.Crawl.UserAgent,
		AcceptLanguage:       cfg.Crawl.AcceptLanguage,
		Timeout:              cfg.Crawl.Timeout,
		Retries:              cfg.Crawl.Retries,
		RespectRobots:        cfg.Crawl.RespectRobots,
		Concurrency:          1, // Multi-origin batching is opt-in.
	}

	if name, ok := flags["profile"]; ok {
		p, err := readSiteProfile(name)
		if err != nil {
			return fmt.Errorf("site profile: %w", err)
		}
		if err := config.ValidateProfileDate(p, time.Now().UTC().Format(time.DateOnly)); err != nil {
			return err
		}
		runtimeCfg.SiteProfile = p
	}
	if v, ok := flags["workers"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 8 {
			return fmt.Errorf("--workers requires a value from 1 to 8")
		}
		runtimeCfg.Concurrency = n
	}
	if err := cfg.ApplyLocaleProfile(&runtimeCfg, flags["locale-profile"]); err != nil {
		return err
	}
	if runtimeCfg.IncludeRules+runtimeCfg.ExcludeRules > 0 {
		b, err := json.Marshal(cfg.Crawl.Filters)
		if err != nil {
			return err
		}
		runtimeCfg.FilterDigest = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	if audit != nil && !cfg.MaxURLsSpecified {
		runtimeCfg.MaxURLs = 100
	}
	if v, ok := flags["max-urls"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("--max-urls requires a positive integer")
		}
		runtimeCfg.MaxURLs = n
	}
	if v, ok := flags["depth"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("--depth requires a non-negative integer")
		}
		runtimeCfg.MaxDepth = n
	}
	if v, ok := flags["delay"]; ok {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || f < 0 || f >= float64(math.MaxInt64)/float64(time.Second) {
			return fmt.Errorf("--delay requires non-negative seconds within duration range")
		}
		runtimeCfg.Delay = f
	}
	if runtimeCfg.Timeout <= 0 || int64(runtimeCfg.Timeout) > math.MaxInt64/int64(time.Second) || runtimeCfg.Retries < 0 ||
		runtimeCfg.MaxURLs < 0 || runtimeCfg.MaxDepth < 0 || runtimeCfg.Delay < 0 || runtimeCfg.Delay >= float64(math.MaxInt64)/float64(time.Second) {
		return fmt.Errorf("invalid crawl configuration: check timeout, retries, page limits and delay")
	}
	if value, ok := flags["user-agent"]; ok {
		if strings.ContainsFunc(value, func(r rune) bool { return r < 32 || r == 127 }) {
			return fmt.Errorf("--user-agent needs a name without control characters")
		}
		runtimeCfg.UserAgent = strings.TrimSpace(value)
	}
	if strings.TrimSpace(runtimeCfg.UserAgent) == "" {
		runtimeCfg.UserAgent = config.Default().Crawl.UserAgent
	}
	for _, sitemapURL := range sitemapURLs {
		runtimeCfg.SitemapURLs = append(runtimeCfg.SitemapURLs, normalize.RedactURL(sitemapURL))
	}
	chunk, err := pauseAfter(flags)
	if err != nil {
		return err
	}
	if flags["render-worker"] != "" && flags["render-plan"] == "" {
		return fmt.Errorf("--render-worker requires --render-plan")
	}
	if name := flags["render-plan"]; name != "" {
		runtimeCfg.Render, err = render.LoadPlan(name, runtimeCfg.AcceptLanguage)
		if err != nil {
			return fmt.Errorf("render plan: %w", err)
		}
	}
	if err := configureValidation(db, &runtimeCfg, flags); err != nil {
		return err
	}
	var proj *storage.Project
	if runtimeCfg.RevalidateRunID > 0 && flags["project"] == "" {
		// A named source supplies the default project, even across seed aliases.
		base, err := db.GetRun(runtimeCfg.RevalidateRunID)
		if err != nil {
			return err
		}
		source, err := db.GetSite(base.SiteID)
		if err != nil {
			return err
		}
		proj, err = db.GetProject(source.ProjectID)
	} else {
		proj, err = resolveProject(db, flags, domain)
	}
	if err != nil {
		return err
	}
	known, err := hasSite(db, proj.ID, domain)
	if err != nil {
		return err
	}
	site, err := resolveSite(db, proj.ID, normalize.RedactURL(rawURL), domain)
	if err != nil {
		return err
	}
	typedSite := site.ID

	if file, ok := flags["inventory"]; ok && runtimeCfg.SiteProfile != nil {
		preview := crawl.NewScheduler(runtimeCfg, filters)
		if _, _, err := addInventory(preview, file, rawURL); err != nil {
			return fmt.Errorf("inventory: %w", err)
		}
		if err := checkProfileInventory(runtimeCfg.SiteProfile, preview.Discovery(), parsedURL.Scheme+"://"+parsedURL.Host); err != nil {
			return err
		}
	}
	if audit != nil {
		runtimeCfg.Audit = true
		runtimeCfg.AuditOut = audit.out
	}
	initial, err := storage.MarshalConfig(&runtimeCfg)
	if err != nil {
		return err
	}
	run, err := db.CreateRun(site.ID, initial)
	if err != nil {
		return err
	}
	ready, interrupted := false, false
	defer func() {
		if !ready {
			state := "failed"
			if interrupted {
				state = "stopped"
			}
			_ = db.SetRunState(run.ID, state)
		}
	}()
	ctx, stop, pause := crawlContext(flags)
	fmt.Fprintf(os.Stderr, "Run %d started (%s)\n", run.ID, db.Path())
	ctx, finish := watchCrawl(ctx)
	defer finish()
	defer stop()
	defer func() { interrupted = ctx.Err() != nil }()
	sched := crawl.NewScheduler(runtimeCfg, filters)
	originalSeed := rawURL
	settled := rawURL
	keepSeed := runtimeCfg.CrawlExternal
	for _, m := range sitemapURLs {
		keepSeed = keepSeed || sameOrigin(m, rawURL)
	}
	if !runtimeCfg.CrawlExternal {
		lookup, err := settledBefore(db, runtimeCfg.RevalidateRunID, rawURL)
		if err != nil {
			return err
		}
		if lookup == "" {
			lookup = sched.LookupSeed(ctx, rawURL, nil)
		}
		command := programName() + " crawl run"
		if audit != nil {
			command = programName() + " audit"
			if v := flags["max-urls"]; v != "" {
				command += " --max-urls " + shellQuote(v)
			}
		}
		if ctx.Err() != nil {
			return fmt.Errorf("Stopped before confirming the starting address. Run the command again.")
		}
		settled, err = settleSeed(rawURL, lookup, command)
		if err != nil {
			if !keepSeed {
				return err
			}
			// The starting host may still have pages listed in its sitemap.
			status.clear()
			fmt.Fprintf(os.Stderr, "%v\nKeeping the starting address for its sitemap.\n", err)
			settled = rawURL
		}
	}
	if settled != rawURL {
		if err := checkSeedMove(originalSeed, settled, flags, cfg.ProviderPolicy, nil); err != nil {
			return err
		}
		if audit == nil {
			status.clear()
			printf("%s forwards to %s, so that one is crawled.\n", normalize.RedactURL(rawURL), normalize.RedactURL(settled))
		}
		for i := range sitemapURLs {
			sitemapURLs[i] = crawl.MoveSitemap(sitemapURLs[i], rawURL, settled)
			runtimeCfg.SitemapURLs[i] = normalize.RedactURL(sitemapURLs[i])
		}
		if rawURL, parsedURL, err = ensureHTTPURL(settled); err != nil {
			return fmt.Errorf("invalid URL %q: %w", settled, err)
		}
		if flags["project"] == "" && runtimeCfg.RevalidateRunID == 0 {
			if proj, err = ownerProject(db, proj, domain, parsedURL.Host); err != nil {
				return err
			}
		}
		if parsedURL.Host == otherName(domain) {
			if err := db.MoveSite(proj.ID, run.ID, domain, normalize.RedactURL(rawURL), parsedURL.Host); err != nil {
				return err
			}
		}
		site, err = resolveSite(db, proj.ID, normalize.RedactURL(rawURL), parsedURL.Host)
		if err != nil {
			return err
		}
		runtimeCfg.OriginalSeedURL = normalize.RedactURL(originalSeed)
		runtimeCfg.SeedURL = normalize.RedactURL(rawURL)
		if audit != nil {
			audit.host = parsedURL.Hostname()
		}
	}

	// Apply the settled origin before loading discovery inputs.
	//
	if err := sched.BindSeed(runtimeCfg); err != nil {
		return err
	}
	if runtimeCfg.RevalidateRunID > 0 {
		if err := validateSource(db, runtimeCfg, site.ID); err != nil {
			return err
		}
	}
	var renderer crawl.PageRenderer
	if runtimeCfg.Render != nil {
		renderer, err = render.New(sched, runtimeCfg, flags["render-worker"])
		if err != nil {
			return err
		}
	}
	if err := sched.AddSeed(rawURL, 0); err != nil {
		return fmt.Errorf("seed scheduler: %w", err)
	}
	priorities := []string{rawURL}
	if file, ok := flags["inventory"]; ok {
		urls, digest, err := addInventory(sched, file, rawURL)
		if err != nil {
			return fmt.Errorf("inventory: %w", err)
		}
		if err := checkSeedMove(originalSeed, settled, flags, cfg.ProviderPolicy, sched.Discovery().Inventory); err != nil {
			return err
		}
		runtimeCfg.InventoryDigest = digest
		priorities = append(priorities, urls...)
	}
	if err := checkProfileInventory(runtimeCfg.SiteProfile, sched.Discovery(), parsedURL.Scheme+"://"+parsedURL.Host); err != nil {
		return err
	}
	progress := crawl.ProgressOptions{PauseAfter: chunk, PauseRequested: pause, ClosedFrontier: true}
	if chunk > 0 || pause != nil {
		progress.ConfigHash, err = progressHash(cfg, runtimeCfg, flags["render-worker"])
		if err != nil {
			return err
		}
	}
	if err := cfg.ProviderPolicy.ValidateTargets(priorities); err != nil {
		return err
	}
	progress.ResumeCommand = resumeCommand(run.ID, globalFlags, flags)
	if err := readSitemaps(ctx, sched, sitemapURLs, runtimeCfg, rawURL); err != nil {
		if context.Cause(ctx) != crawl.ErrInterrupt {
			return err
		}
		if !slices.Equal(sitemapURLs, runtimeCfg.SitemapURLs) {
			return errors.New("the crawl stopped before it had read the sitemaps. A sitemap address holds a key. Site Lens never saves keys, so this run cannot continue. Start the crawl again")
		}
		progress.SetupPending = true
	}
	discovery := sched.Discovery()
	status.clear()
	if discovery != nil && discovery.SampleLimit > 0 {
		sitemapLimitNotice(discovery.SampleLimit)
	} else if discovery != nil && discovery.Partial && audit == nil {
		fmt.Fprintln(os.Stderr, "Some addresses may be missing. Check the sitemap addresses in robots.txt.")
	}
	if discovery != nil && audit == nil {
		printf("Discovery: %d expected routes, %d manifests, %d entries, partial=%t\n", len(discovery.Inventory), len(discovery.Manifests), len(discovery.Memberships), discovery.Partial)
	}
	metrics := sched.Metrics()

	if audit == nil {
		printf("Crawl starting...\n")
		printf("  Project: %s (id=%d)\n", proj.Slug, proj.ID)
		printf("  Site:    %s (id=%d)\n", site.BaseDomain, site.ID)
		printf("  URL:     %s\n", runtimeCfg.SeedURL)
		if runtimeCfg.LocaleProfile != "" {
			printf("  Locale profile: %s (%s)\n", runtimeCfg.LocaleProfile, runtimeCfg.AcceptLanguage)
		}
		if runtimeCfg.SourceRevision != "" {
			printf("  Revision: %s\n", runtimeCfg.SourceRevision)
		}
		if runtimeCfg.FilterDigest != "" {
			printf("  Filters: %d include, %d exclude, digest %s\n", runtimeCfg.IncludeRules, runtimeCfg.ExcludeRules, runtimeCfg.FilterDigest)
		}
		if len(sitemapURLs) > 0 {
			printf("  Sitemaps: %s\n", strings.Join(runtimeCfg.SitemapURLs, ", "))
		}
		printf("  Config:  max_urls=%d, max_depth=%d, delay=%.1fs\n",
			runtimeCfg.MaxURLs, runtimeCfg.MaxDepth, runtimeCfg.Delay)
		if p := runtimeCfg.SiteProfile; p != nil {
			printf("  Site profile: %s (%s)\n", p.ID, p.Revision)
		}

		if runtimeCfg.RevalidateRunID > 0 {
			printf("  Conditional GET source: run %d\n", runtimeCfg.RevalidateRunID)
		}
		println(" ", crawl.FormatProgress(0, runtimeCfg.MaxURLs, 0, metrics.Scheduled, 0, seo.NotFailed{}))
		println()

	}
	configJSON, err := storage.MarshalConfig(&runtimeCfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	run.SiteID = site.ID
	err = db.FinishSetup(run.ID, site.ID, configJSON, discovery)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	ready = true
	if !known && typedSite != site.ID {
		// The site was only the address before its redirect. It has no crawls.
		if err := db.DropUnusedSite(typedSite); err != nil {
			return err
		}
	}
	run.ConfigJSON = configJSON
	if audit == nil {
		printf("Created run %d\n", run.ID)

	}
	return executeCrawl(ctx, db, cfg, run, runtimeCfg, sched, renderer, priorities, progress, audit)
}

// Optional transport for offline runs. A nil value keeps the normal page client.
var pageTransport http.RoundTripper
var analysisBoundary = context.Cause

// Both normal crawls and the local demo use the same fetch, extraction,
// persistence and pre-completion checks.
func crawlPipeline(db *storage.DB, cfg *config.Config, run *storage.Run, runtimeCfg seo.RuntimeConfig, sched *crawl.Scheduler, renderer crawl.PageRenderer, priorities []string, progress crawl.ProgressOptions) (crawl.OrchestratorConfig, *adapter.IssueAnalysisResult) {
	// Start from crawl defaults instead of duplicating fetcher constants in the
	// CLI. Runtime config only overrides user-controlled knobs.
	fetcherCfg := crawl.DefaultFetcherConfig()
	fetcherCfg.Transport = pageTransport
	fetcherCfg.Timeout = time.Duration(runtimeCfg.Timeout) * time.Second
	fetcherCfg.Retries = runtimeCfg.Retries
	fetcherCfg.UserAgent = runtimeCfg.UserAgent
	fetcherCfg.AcceptLanguage = runtimeCfg.AcceptLanguage
	fetcher := crawl.NewFetcher(fetcherCfg)

	store := adapter.NewCrawlStore(db)
	extractor := extract.NewHTMLExtractor()

	var issueResult adapter.IssueAnalysisResult
	finalize := func(ctx context.Context) error {
		// A committed snapshot is the completion marker for each policy step.
		// The last step atomically replaces its entire issue family.
		saved, err := db.GetLatestSiteAIReadiness(run.SiteID, &run.ID)
		if err != nil {
			return err
		}
		if saved == nil {
			// Reuse the run's robots evidence and its remaining request budget.
			aiCheck, aiErr := sched.CheckSiteAIReadiness(ctx, priorities[0])
			if aiErr != nil {
				return fmt.Errorf("collect run %d site policy: %w", run.ID, aiErr)
			}
			seedKey, err := normalize.Normalize(priorities[0])
			if err != nil {
				return err
			}
			access, err := adapter.PageAccessURLs(db, run.ID, seedKey)
			if err != nil {
				return err
			}
			sched.CountPageAccess(&aiCheck, cmp.Or(access.Start, priorities[0]), access.Pages, access.Via...)
			aiCheck.SiteID = run.SiteID
			aiCheck.RunID = &run.ID
			if _, err := db.SaveSiteAIReadiness(aiCheck); err != nil {
				return fmt.Errorf("save run %d site policy: %w", run.ID, err)
			}

		}
		// Freeze both views of the same robots rules before yielding.
		// They may expire while this run is paused.
		interrupted := analysisBoundary(ctx)
		policy, err := db.ProviderPolicy(run.ID)
		if err != nil {
			return err
		}
		if policy == nil {
			if err := adapter.CaptureProviderPolicy(db, run.ID, sched, priorities, cfg.ProviderPolicy); err != nil {
				return fmt.Errorf("save run %d provider policy: %w", run.ID, err)
			}

		}
		if interrupted != nil {
			return interrupted
		}
		// All collected pages now have stored facts. Refresh
		// deterministic issues immediately so a new run is useful without a
		// second command. The same refresh remains available as `crawl issues`.
		if err := analysisBoundary(ctx); err != nil {
			return err
		}
		var issueErr error
		issueResult, issueErr = adapter.NewIssueRunner(db).Run(ctx, run.ID)
		if issueErr != nil {
			return fmt.Errorf("analyze issues for run %d: %w", run.ID, issueErr)
		}
		return analysisBoundary(ctx)
	}
	return crawl.OrchestratorConfig{
		Finalize:  finalize,
		Progress:  progress,
		Renderer:  renderer,
		Config:    runtimeCfg,
		Scheduler: sched,
		Fetcher:   fetcher,
		Extractor: extractor,
		Store:     store,
	}, &issueResult
}

var errWorkAtStake = errors.New("going back would remove saved pages")

func executeCrawl(ctx context.Context, db *storage.DB, cfg *config.Config, run *storage.Run, runtimeCfg seo.RuntimeConfig, sched *crawl.Scheduler, renderer crawl.PageRenderer, priorities []string, progress crawl.ProgressOptions, audit *auditOptions) error {
	if progress.ConfigHash != "" {
		progress.RecoveryPoint = db.RecoveryPoint
	}
	pipeline, issueResult := crawlPipeline(db, cfg, run, runtimeCfg, sched, renderer, priorities, progress)
	if audit != nil {
		pipeline.Logger = log.New(io.Discard, "", 0)
	}
	orch := crawl.NewOrchestrator(pipeline)
	if audit == nil && progress.Resume == nil {
		println(orch.StartingConcurrency())
	}
	startTime := time.Now()
	stats, err := orch.Run(ctx, run.ID)
	status.stop()
	for origin, wait := range sched.DeferredOrigins() {
		fmt.Fprintf(os.Stderr, "Deferred remaining addresses at %s. The site asked for Retry-After %q. Try again later.\n", origin, wait)
	}
	elapsed := time.Since(startTime)

	if err != nil && stats != nil && stats.CompletionReason == "stopped" && err != context.Canceled {
		return err
	}
	if err != nil && err != context.Canceled {
		if stats != nil {
			// Pause if nothing happened since the recovery point. Otherwise keep
			// everything as it is. Only a resume that passed its checks may read
			// pages again, and it counts the requests that were already sent.
			got, recoveryErr := db.RecoverRun(run.ID, func(c seo.CrawlCheckpoint, r storage.Recovery) (seo.CrawlCheckpoint, error) {
				if r.Pages+r.Answers > 0 || len(r.Requests) > 0 {
					return c, errWorkAtStake
				}
				return c, nil
			})
			if recoveryErr == nil && got != nil {
				return fmt.Errorf("crawl run %d paused: %w. Fix the write error and try %s", run.ID, err, progress.ResumeCommand)
			}
			if ok, checkErr := db.Recoverable(run.ID); checkErr != nil || ok {
				return fmt.Errorf("crawl run %d stopped early: %w. The pages already read are saved. Fix the write error and try %s", run.ID, err, progress.ResumeCommand)
			}
		}
		return fmt.Errorf("crawl run %d failed: %w", run.ID, err)
	}
	if err == context.Canceled {
		return fmt.Errorf("crawl stopped: %w", err)
	}
	for _, note := range stats.Notices {
		if audit == nil || stats.CompletionReason == "paused" {
			println(note)
		}
	}
	if stats.SavedPages == 0 && stats.CompletionReason != "paused" {
		attempts, err := db.ListAttempts(run.ID)
		if err != nil {
			return err
		}
		why := noPagesReason(attempts, true, stats.CompletionReason)
		if audit != nil && strings.HasPrefix(why, noSite) {
			return fmt.Errorf("%s", why)
		}
		reason := fmt.Errorf("run %d saved no page of %s, so there is nothing to report\n%s", run.ID, runtimeCfg.SeedURL, why)
		if runtimeCfg.SourceRevision != "" && audit == nil {
			for _, a := range attempts {
				if a.StatusCode != nil && *a.StatusCode >= 100 || slices.ContainsFunc(a.Hops, func(h seo.ResponseHop) bool { return h.StatusCode >= 100 }) {
					fmt.Fprintln(os.Stderr, reason)
					return nil
				}
			}
		}
		return reason
	}

	if stats.CompletionReason == "paused" {
		if at := sched.ResumeAfter(); !at.IsZero() {
			println("The site limited requests. Resume after", at.Add(time.Second-1).UTC().Format("2006-01-02 15:04:05 UTC"))
		}
		if stats.RatePaused {
			status := ""
			if stats.RefusalStatus > 0 {
				status = fmt.Sprintf(" (HTTP %d)", stats.RefusalStatus)
			}
			printf("The site refused two addresses in a row%s. We stopped asking. Try again later.\n", status)
		}
		printf("Crawl paused. %s. Resume with %s\n", crawl.FormatProgress(stats.Attempted, runtimeCfg.MaxURLs, stats.SavedPages, stats.QueueLen, stats.FailedAttempts, stats.NotFailed), progress.ResumeCommand)
		if audit != nil && stats.SavedPages > 0 {
			return audit.write(db, run.ID, stats, runtimeCfg, sched.RemainingPageRequests(), sched.PageDelay())
		}
		return nil
	}
	if audit != nil {
		return audit.write(db, run.ID, stats, runtimeCfg, sched.RemainingPageRequests(), sched.PageDelay())
	}
	printf("Crawl completed (%s)\n", stats.CompletionReason)

	println()
	printf("Results for run %d:\n", run.ID)
	printf("  Duration:       %s\n", elapsed.Round(time.Second))
	println(" ", crawl.FormatProgress(stats.Attempted, runtimeCfg.MaxURLs, stats.SavedPages, stats.QueueLen, stats.FailedAttempts, stats.NotFailed))
	printf("  Max depth:      %d\n", stats.MaxDepth)

	if stats.Attempted > 0 {
		speed := float64(stats.Attempted-run.Attempted) / elapsed.Seconds()
		printf("  Speed:          %.1f pages/sec\n", speed)
	}

	println()
	println("Deterministic issue analysis:")
	printIssueAnalysisResult(*issueResult)
	if runtimeCfg.Render != nil {
		results, err := db.ListRenders(run.ID)
		if err != nil {
			return err
		}
		unknown := 0
		for _, obs := range results {
			if obs.Status == "unknown" {
				unknown++
			}
		}
		printf("Browser comparison: %d selected, %d observed, %d unknown. Inspect query --run %d --render.\n", len(results), len(results)-unknown, unknown, run.ID)
	}

	return nil
}

// cmdCrawlIssues re-runs deterministic issue analysis for an existing crawl.
// It is safe to run repeatedly because IssueRunner replaces the current stored
// deterministic issue output instead of appending duplicate rows.
//
// Mental model:
//
//	site-lens crawl issues --run 1
//	    -> read saved_pages for run 1
//	    -> rebuild deterministic findings from stored facts
//	    -> replace the current extraction-issues-v* output
//
//	site-lens crawl issues --run 1 --rule missing_h1 --url https://example.com/about
//	    -> read saved_pages for run 1
//	    -> rebuild findings from stored facts
//	    -> replace only that scoped rule/page evidence
//
// That means this command is a retest, not a second crawler pass. If the live
// site changed, re-crawl first so saved facts reflect the new HTML. If only the
// deterministic rules changed, rerunning this command is enough to refresh the
// stored findings.
//
// Practical examples:
//
//	site-lens crawl issues --run 1
//	    -> refresh every deterministic extraction rule for the run
//
//	site-lens crawl issues --run 1 --rule missing_image_alt
//	    -> retest one control across the run's saved pages
//
//	site-lens crawl issues --run 1 --rule missing_h1 --url https://example.com/about
//	    -> retest one control for one saved page only
//
// The runner validates scoped URLs against saved_pages before replacing
// evidence, so a typo in --url fails safely instead of deleting stored findings.
func cmdCrawlIssues(flags map[string]string, globalFlags map[string]string) error {
	runID, err := requiredRunID("crawl issues", flags)
	if err != nil {
		return err
	}

	db, _, err := openSavedDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	run, err := db.GetRun(runID)
	if err != nil {
		return fmt.Errorf("get run %d: %w", runID, err)
	}
	if run == nil {
		return fmt.Errorf("run %d not found", runID)
	}

	options, err := issueRunOptionsFromFlags(flags)
	if err != nil {
		return err
	}

	if err := savedAddresses(db, run, flags["url"], &options); err != nil {
		return err
	}

	result, err := adapter.NewIssueRunner(db).RunWithOptions(context.Background(), runID, options)
	if err != nil {
		return fmt.Errorf("analyze issues for run %d: %w", runID, err)
	}

	printf("Deterministic issue analysis for run %d\n", runID)
	printf("  State:          %s\n", run.State)
	if len(options.RuleCodes) > 0 || len(options.PageURLs) > 0 {
		printf("  Scope:          %s\n", issueScopeLabel(options))
	}
	printIssueAnalysisResult(result)
	for _, ex := range result.Examples {
		println(ex.Code, normalize.RedactURL(ex.URL))
		for _, element := range ex.Elements {
			println(" ", element)
		}
	}
	return nil
}

// issueRunOptionsFromFlags converts CLI scope flags into runner options.
//
// The CLI accepts friendly page URLs, but the issue runner operates on saved
// normalized URLs. Normalize here so storage and scoped replacement compare the
// same key that saved_pages.normalized_url uses.
func issueRunOptionsFromFlags(flags map[string]string) (adapter.IssueRunOptions, error) {
	var options adapter.IssueRunOptions
	if rawRule := strings.TrimSpace(flags["rule"]); rawRule != "" {
		if rawRule == flagValueTrue {
			return options, fmt.Errorf("crawl issues: --rule requires an issue code")
		}
		for _, code := range strings.Split(rawRule, ",") {
			code = strings.TrimSpace(code)
			if code != "" {
				options.RuleCodes = append(options.RuleCodes, code)
			}
		}
	}
	if rawURL := strings.TrimSpace(flags["url"]); rawURL != "" {
		if rawURL == flagValueTrue {
			return options, fmt.Errorf("crawl issues: --url requires a page URL")
		}
		fetchableURL, _, err := ensureHTTPURL(rawURL)
		if err != nil {
			return options, fmt.Errorf("crawl issues: invalid --url %q: %w", rawURL, err)
		}
		normalizedURL, err := normalize.Normalize(fetchableURL)
		if err != nil {
			return options, fmt.Errorf("crawl issues: normalize --url %q: %w", rawURL, err)
		}
		options.PageURLs = append(options.PageURLs, normalizedURL)
	}
	return options, nil
}

// An older version may have saved an address under another key. Never let
// today's rules pick a different page of that run.
func savedAddresses(db *storage.DB, run *storage.Run, typed string, options *adapter.IssueRunOptions) error {
	typed = strings.TrimSpace(typed)
	if len(options.PageURLs) == 0 {
		return nil
	}
	runID := run.ID
	version, err := db.RunNormalization(runID)
	if err != nil {
		return err
	}
	if version == "" { // A run that is still active or was killed has only its settings.
		if cfg, err := storage.UnmarshalConfig(run.ConfigJSON); err == nil {
			version = cfg.NormalizationVersion
		}
	}
	if version == normalize.Version {
		return nil
	}
	key, err := db.SavedAddress(runID, typed)
	if full, _, urlErr := ensureHTTPURL(typed); err == nil && key == "" && urlErr == nil {
		key, err = db.SavedAddress(runID, full)
	}
	if err == nil && key == "" && strings.Contains(typed, "redacted-") {
		// The lists show a hidden key, and this run still has the key itself.
		key, err = db.HiddenAddress(runID, typed)
	}
	if err != nil {
		return err
	}
	if key == "" {
		return fmt.Errorf("crawl issues: run %d was saved by another version, and it has no page with exactly this address. Copy the address from site-lens query --run %d --status all", runID, runID)
	}
	options.PageURLs = []string{key}
	return nil
}

func issueScopeLabel(options adapter.IssueRunOptions) string {
	parts := make([]string, 0, 2)
	if len(options.RuleCodes) > 0 {
		parts = append(parts, "rule="+strings.Join(options.RuleCodes, ","))
	}
	if len(options.PageURLs) > 0 {
		var urls []string
		for _, u := range options.PageURLs {
			urls = append(urls, normalize.RedactURL(u))
		}
		parts = append(parts, "url="+strings.Join(urls, ","))
	}
	return strings.Join(parts, " ")
}

func requiredRunID(command string, flags map[string]string) (int64, error) {
	runIDStr := flags["run"]
	if runIDStr == "" || runIDStr == flagValueTrue {
		return 0, fmt.Errorf("%s: --run <id> is required", command)
	}
	runID, err := strconv.ParseInt(runIDStr, 10, 64)
	if err != nil || runID <= 0 {
		return 0, fmt.Errorf("%s: invalid run id %q", command, runIDStr)
	}
	return runID, nil
}

// printIssueAnalysisResult keeps CLI output at the same level of detail as a
// post-crawl summary: enough to know what happened, while detailed per-page
// findings remain queryable from the issues table and future reports.
func printIssueAnalysisResult(result adapter.IssueAnalysisResult) {
	printf("  Rule version:   %s\n", result.RuleVersion)
	printf("  Pages scanned:  %d\n", result.SavedPagesScanned)
	printf("  Issues found:   %d\n", result.IssuesFound)

	if result.IssuesFound == 0 {
		println("  No deterministic issues found.")
		return
	}

	println("  By severity:")
	for _, severity := range issueSeverityPrintOrder {
		if count := result.SeverityCounts[severity]; count > 0 {
			printf("    %-8s %d\n", severity, count)
		}
	}

	println("  By category:")
	for _, category := range issueCategoryPrintOrder {
		if count := result.CategoryCounts[category]; count > 0 {
			printf("    %-15s %d\n", category, count)
		}
	}

	codes := sortedIssueCodes(result.CodeCounts)
	if len(codes) == 0 {
		return
	}
	println("  By issue code:")
	for _, code := range codes {
		printf("    %-32s %d\n", code, result.CodeCounts[code])
	}
}

// sortedIssueCodes makes CLI output deterministic. Maps iterate randomly in Go,
// so sorting keeps tests and repeated terminal output stable.
func sortedIssueCodes(counts map[string]int) []string {
	codes := make([]string, 0, len(counts))
	for code, count := range counts {
		if count > 0 {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	return codes
}

func cmdCrawlStatus(flags map[string]string, globalFlags map[string]string) error {
	runID, err := requiredRunID("crawl status", flags)
	if err != nil {
		return err
	}

	db, _, err := openDBMode(globalFlags, true)
	if err != nil {
		return err
	}
	defer db.Close()

	run, err := db.GetRun(runID)
	if err != nil {
		return fmt.Errorf("get run %d: %w", runID, err)
	}
	if run == nil {
		return fmt.Errorf("run %d not found", runID)
	}

	settings, err := storage.UnmarshalConfig(run.ConfigJSON)
	if err != nil {
		return fmt.Errorf("read page limit: %w", err)
	}
	coverage, err := db.RunCoverage(run.ID)
	if err != nil {
		return fmt.Errorf("load coverage: %w", err)
	}
	not, err := db.NotFailed(run.ID)
	if err != nil {
		return err
	}
	printf("Run %d\n", run.ID)
	printf("  State:          %s\n", run.State)
	progress := seo.SummarizeCrawl(run.Scheduled, run.Attempted, run.SavedPages, coverage.CompletionReason, coverage.Dispositions)
	for _, note := range progress.Notices {
		println(note)
	}
	if progress.Reason != "" {
		printf("  Completion:     %s\n", progress.Reason)
	}
	printf("  Site ID:        %d\n", run.SiteID)
	println()
	printf("  Failed: %d\n", not.Failed(run.FailedAttempts))
	println(" ", crawl.FormatProgress(run.Attempted, settings.MaxURLs, run.SavedPages, progress.Waiting, run.FailedAttempts, not))
	println()
	if run.StartedAt != nil {
		printf("  Started:        %s\n", *run.StartedAt)
	}
	if run.PausedAt != nil {
		printf("  Last pause:     %s\n", *run.PausedAt)
	}
	if run.ResumedAt != nil {
		printf("  Last resume:    %s\n", *run.ResumedAt)
	}
	if run.CompletedAt != nil {
		printf("  Completed:      %s\n", *run.CompletedAt)
	}
	if run.FailedAt != nil {
		printf("  Failed:         %s\n", *run.FailedAt)
	}
	if run.StoppedAt != nil {
		printf("  Stopped:        %s\n", *run.StoppedAt)
	}

	return nil
}

const noRuns = "No runs found.\nStart one with: site-lens audit <url>"

func cmdCrawlList(flags map[string]string, globalFlags map[string]string) error {
	db, _, err := openDBMode(globalFlags, true)
	if errors.Is(err, fs.ErrNotExist) && flags["project"] != "" {
		return fmt.Errorf("project %q not found. Nothing was saved in this database yet", flags["project"])
	}
	if errors.Is(err, fs.ErrNotExist) {
		println(noRuns)
		return nil
	}
	if err != nil {
		return err
	}
	defer db.Close()

	projectSlug := flags["project"]
	projects, err := db.ListProjects()
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	if projectSlug != "" {
		proj, err := db.GetProjectBySlug(projectSlug)
		if err != nil {
			return fmt.Errorf("lookup project %q: %w", projectSlug, err)
		}
		if proj == nil {
			return fmt.Errorf("project %q not found", projectSlug)
		}
		projects = []*storage.Project{proj}
	}
	var sites []*storage.Site
	for _, proj := range projects {
		more, err := db.ListSites(proj.ID)
		if err != nil {
			return fmt.Errorf("list sites: %w", err)
		}
		sites = append(sites, more...)
	}

	found := false
	for _, site := range sites {
		runs, err := db.ListRuns(site.ID)
		if err != nil {
			return fmt.Errorf("list runs for site %d: %w", site.ID, err)
		}
		if len(runs) == 0 {
			continue
		}
		found = true
		printf("Site: %s (id=%d)\n", site.BaseDomain, site.ID)
		printf("  %-6s %-12s %-8s %-8s %-8s %s\n", "RunID", "State", "Attempt", "Saved", "Failed", "Created")
		for _, r := range runs {
			not, err := db.NotFailed(r.ID)
			if err != nil {
				return err
			}
			printf("  %-6d %-12s %-8d %-8d %-8d %s\n",
				r.ID, r.State, r.Attempted, r.SavedPages, not.Failed(r.FailedAttempts), r.CreatedAt)
		}
		println()
	}

	if !found && projectSlug == "" {
		println(noRuns)
	} else if !found {
		printf("No runs found for project %q.\n", projectSlug)
		printf("Start one with: site-lens crawl run --project %s <url>\n", projectSlug)
	}

	return nil
}

func readSitemaps(ctx context.Context, sched *crawl.Scheduler, sitemapURLs []string, runtimeCfg seo.RuntimeConfig, rawURL string) error {
	return sched.DiscoveryStep(ctx, func() error {
		var sitemapErr error
		for _, sitemapURL := range sitemapURLs {
			status.clear()
			printf("Loading sitemap: %s\n", normalize.RedactURL(sitemapURL))
			if err := sched.AddSitemapContext(ctx, sitemapURL); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				sitemapErr = fmt.Errorf("could not read sitemap %q: %w", normalize.RedactURL(sitemapURL), err)
				status.clear()
				fmt.Fprintln(os.Stderr, sitemapErr)
			}
		}

		if runtimeCfg.DiscoverSitemaps {
			if err := sched.DiscoverSitemaps(ctx, rawURL); err != nil {
				return fmt.Errorf("discover declared sitemaps: %w", err)
			}
		}

		if sitemapErr != nil && sched.Metrics().Pending == 0 {
			return fmt.Errorf("no addresses left to crawl: %w", sitemapErr)
		}
		return ctx.Err()
	})
}

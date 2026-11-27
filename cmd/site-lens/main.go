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
	"context"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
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

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "site-lens: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	globalFlags, remaining := extractGlobalFlags(args)

	if len(remaining) == 0 {
		printUsage()
		return nil
	}

	command := remaining[0]
	rest := remaining[1:]

	switch command {
	case "help", "-h", "--help":
		printUsage()
		return nil
	case "version", "--version", "-v":
		fmt.Printf("site-lens %s\n", version)
		return nil
	case "project":
		return cmdProject(rest, globalFlags)
	case "crawl":
		return cmdCrawl(rest, globalFlags)
	case "report":
		return cmdReport(rest, globalFlags)
	case "compare":
		return cmdCompare(rest, globalFlags)
	case "query":
		return cmdQuery(rest, globalFlags)
	case "analytics":
		return cmdAnalytics(rest, globalFlags)
	case "serve", "schedule", "ai":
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

func extractGlobalFlags(args []string) (map[string]string, []string) {
	flags := make(map[string]string)
	var remaining []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			remaining = append(remaining, arg)
			continue
		}

		key := strings.TrimPrefix(arg, "--")

		if eqIdx := strings.Index(key, "="); eqIdx != -1 {
			k, v := key[:eqIdx], key[eqIdx+1:]
			if globalFlagNames[k] {
				flags[k] = v
			} else {
				remaining = append(remaining, arg)
			}
			continue
		}

		if globalFlagNames[key] && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			flags[key] = args[i+1]
			i++
		} else if globalFlagNames[key] {
			flags[key] = flagValueTrue
		} else {
			remaining = append(remaining, arg)
		}
	}

	return flags, remaining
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
	fmt.Print(`site-lens — Site Lens

Usage:
  site-lens [--db <path>] [--config <path>] <command> [args...]

Commands:
  project     Manage projects
  crawl       Run and manage crawls
  report      Generate stakeholder, technical, JSON, and Markdown reports
  compare     Compare two crawl runs longitudinally
  query       Query stored issues and URL statuses for automation/Q&A
  analytics   Import and summarize GSC, GA4, and AI/LLM referral snapshots
  version     Print the binary version

Project commands:
  project init    --slug <slug> [--name <name>] [--url <url>]
  project list

Crawl commands:
  crawl run           <url> [--project <slug>] [--max-urls <n>] [--depth <n>] [--delay <s>] [--sitemap <url>[,<url>...]]
  crawl ai-readiness  <url> [--format text|json]
  crawl issues        --run <id> [--rule <code>] [--url <page-url>]
  crawl rules         [--rule <code>]
  crawl status        --run <id>
  crawl list          --project <slug>

Report, Compare, Query & Analytics commands:
  report generate --run <id> [--compare <base-id>] [--out <dir>] [--format all|json|markdown|stakeholder|technical] [--read-only] [--re-eval]
  compare         --base <id> --target <id> [--format markdown|json] [--read-only] [--re-eval]
  query           --run <id> [--issue <code>] [--category <cat>] [--severity <sev>] [--url-contains <substr>] [--status <code|4xx|5xx|broken>] [--limit <n>] [--format text|markdown|json] [--read-only] [--re-eval]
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

func openDB(globalFlags map[string]string) (*storage.DB, *config.Config, error) {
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

	db, err := storage.Open(dbPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open database %s: %w", dbPath, err)
	}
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
	if parsedURL.Host == "" {
		return "", nil, fmt.Errorf("URL host is required")
	}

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
		slug = strings.ReplaceAll(domain, ".", "-")
	}

	proj, err := db.GetProjectBySlug(slug)
	if err != nil {
		return nil, fmt.Errorf("lookup project %q: %w", slug, err)
	}
	if proj != nil {
		return proj, nil
	}

	name := flags["name"]
	if name == "" {
		name = domain
	}
	proj, err = db.CreateProject(slug, name, "")
	if err != nil {
		return nil, fmt.Errorf("create project %q: %w", slug, err)
	}
	fmt.Printf("Created project %q (id=%d)\n", proj.Slug, proj.ID)
	return proj, nil
}

func resolveSite(db *storage.DB, projectID int64, baseURL, baseDomain string) (*storage.Site, error) {
	sites, err := db.ListSites(projectID)
	if err != nil {
		return nil, fmt.Errorf("list sites: %w", err)
	}
	for _, s := range sites {
		if s.BaseDomain == baseDomain {
			return s, nil
		}
	}

	site, err := db.CreateSite(projectID, baseURL, baseDomain, "")
	if err != nil {
		return nil, fmt.Errorf("create site: %w", err)
	}
	fmt.Printf("Created site for %s (id=%d)\n", baseDomain, site.ID)
	return site, nil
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
		return cmdProjectInit(fl, globalFlags)
	case "list":
		return cmdProjectList(fl, globalFlags)
	default:
		return fmt.Errorf("project: unknown subcommand %q (try init, list)", sub)
	}
}

func cmdProjectInit(flags map[string]string, globalFlags map[string]string) error {
	slug := flags["slug"]
	if slug == "" {
		return fmt.Errorf("project init: --slug is required")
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
	fmt.Printf("Created project %q (id=%d, name=%q)\n", proj.Slug, proj.ID, proj.Name)

	if siteURL := flags["url"]; siteURL != "" {
		normalizedURL, u, err := ensureHTTPURL(siteURL)
		if err != nil {
			return fmt.Errorf("parse URL %q: %w", siteURL, err)
		}
		site, err := db.CreateSite(proj.ID, normalizedURL, u.Host, "")
		if err != nil {
			return fmt.Errorf("create site: %w", err)
		}
		fmt.Printf("Created site %s (id=%d) in project %q\n", site.BaseDomain, site.ID, proj.Slug)
	}

	return nil
}

func cmdProjectList(flags map[string]string, globalFlags map[string]string) error {
	db, _, err := openDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	projects, err := db.ListProjects()
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}

	if len(projects) == 0 {
		fmt.Println("No projects. Create one with: site-lens project init --slug <name>")
		return nil
	}

	fmt.Printf("%-4s %-20s %-20s %s\n", "ID", "Slug", "Name", "Created")
	for _, p := range projects {
		fmt.Printf("%-4d %-20s %-20s %s\n", p.ID, p.Slug, p.Name, p.CreatedAt)
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// crawl commands
// ────────────────────────────────────────────────────────────────

func cmdCrawl(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("crawl: expected subcommand (run, issues, rules, status, list)")
	}

	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}

	switch sub {
	case "run":
		return cmdCrawlRun(fl, positional[1:], globalFlags)
	case "ai-readiness":
		return cmdCrawlAIReadiness(fl, positional[1:])
	case "issues":
		return cmdCrawlIssues(fl, globalFlags)
	case "rules":
		return cmdCrawlRules(fl)
	case "status":
		return cmdCrawlStatus(fl, globalFlags)
	case "list":
		return cmdCrawlList(fl, globalFlags)
	default:
		return fmt.Errorf("crawl: unknown subcommand %q (try run, ai-readiness, issues, rules, status, list)", sub)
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
	fmt.Println("Deterministic extraction rules")
	fmt.Println("Use `site-lens crawl rules --rule <code>` to see remediation guidance.")
	fmt.Println()
	fmt.Printf("%-34s %-12s %-15s %s\n", "Code", "Severity", "Category", "Title")
	for _, definition := range definitions {
		fmt.Printf("%-34s %-12s %-15s %s\n", definition.Code, definition.Severity, definition.Category, definition.Title)
	}
	return nil
}

func printIssueRuleDefinition(definition seo.IssueRuleDefinition) {
	fmt.Printf("Rule:        %s\n", definition.Code)
	fmt.Printf("Title:       %s\n", definition.Title)
	fmt.Printf("Severity:    %s\n", definition.Severity)
	fmt.Printf("Category:    %s\n", definition.Category)
	fmt.Printf("Summary:     %s\n", definition.Summary)
	fmt.Printf("Why:         %s\n", definition.WhyItMatters)
	if len(definition.EvidenceFields) > 0 {
		fmt.Printf("Evidence:    %s\n", strings.Join(definition.EvidenceFields, ", "))
	}
	if len(definition.HowToFix) > 0 {
		fmt.Println("How to fix:")
		for _, step := range definition.HowToFix {
			fmt.Printf("  - %s\n", step)
		}
	}
}

func cmdCrawlRun(flags map[string]string, positional []string, globalFlags map[string]string) error {
	if len(positional) == 0 {
		return fmt.Errorf("crawl run: URL is required\nUsage: site-lens crawl run [--project <slug>] <url>")
	}
	rawURL, parsedURL, err := ensureHTTPURL(positional[0])
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", positional[0], err)
	}
	domain := parsedURL.Host

	sitemapURLs, err := sitemapURLsFromFlags(flags)
	if err != nil {
		return err
	}

	db, cfg, err := openDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	runtimeCfg := seo.RuntimeConfig{
		MaxDepth:        cfg.Crawl.MaxDepth,
		MaxURLs:         cfg.Crawl.MaxURLs,
		Delay:           cfg.Crawl.Delay,
		FollowRedirects: cfg.Crawl.FollowRedirects,
		CrawlExternal:   cfg.Crawl.CrawlExternal,
		UserAgent:       cfg.Crawl.UserAgent,
		AcceptLanguage:  cfg.Crawl.AcceptLanguage,
		Timeout:         cfg.Crawl.Timeout,
		Retries:         cfg.Crawl.Retries,
		RespectRobots:   cfg.Crawl.RespectRobots,
		Concurrency:     cfg.Crawl.Concurrency,
	}

	if v, ok := flags["max-urls"]; ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			runtimeCfg.MaxURLs = n
		}
	}
	if v, ok := flags["depth"]; ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			runtimeCfg.MaxDepth = n
		}
	}
	if v, ok := flags["delay"]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			runtimeCfg.Delay = f
		}
	}
	runtimeCfg.SitemapURLs = sitemapURLs

	// Build and expand the scheduler before creating the run row.
	//
	// Why this order matters:
	//   - AddSitemap can fail due to network/XML/input errors.
	//   - If it fails, no queued run should be left behind in storage.
	//   - Once this succeeds, config_json captures the sitemap inputs and the
	//     orchestrator can transition the run normally.
	sched := crawl.NewScheduler(runtimeCfg, nil)
	if err := sched.AddSeed(rawURL, 0); err != nil {
		return fmt.Errorf("seed scheduler: %w", err)
	}
	for _, sitemapURL := range sitemapURLs {
		fmt.Printf("Loading sitemap: %s\n", sitemapURL)
		if err := sched.AddSitemap(sitemapURL); err != nil {
			return fmt.Errorf("load sitemap %q: %w", sitemapURL, err)
		}
	}

	metrics := sched.Metrics()

	proj, err := resolveProject(db, flags, domain)
	if err != nil {
		return err
	}
	site, err := resolveSite(db, proj.ID, rawURL, domain)
	if err != nil {
		return err
	}

	fmt.Printf("Crawl starting...\n")
	fmt.Printf("  Project: %s (id=%d)\n", proj.Slug, proj.ID)
	fmt.Printf("  Site:    %s (id=%d)\n", site.BaseDomain, site.ID)
	fmt.Printf("  URL:     %s\n", rawURL)
	if len(sitemapURLs) > 0 {
		fmt.Printf("  Sitemaps: %s\n", strings.Join(sitemapURLs, ", "))
	}
	fmt.Printf("  Config:  max_urls=%d, max_depth=%d, delay=%.1fs\n",
		runtimeCfg.MaxURLs, runtimeCfg.MaxDepth, runtimeCfg.Delay)
	fmt.Printf("  Seeds:   discovered=%d scheduled=%d pending=%d\n",
		metrics.Discovered, metrics.Scheduled, metrics.Pending)
	fmt.Println()

	configJSON, err := storage.MarshalConfig(&runtimeCfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	run, err := db.CreateRun(site.ID, configJSON)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}
	fmt.Printf("Created run %d\n", run.ID)

	// Start from crawl defaults instead of duplicating fetcher constants in the
	// CLI. Runtime config only overrides user-controlled knobs.
	fetcherCfg := crawl.DefaultFetcherConfig()
	fetcherCfg.Timeout = time.Duration(runtimeCfg.Timeout) * time.Second
	fetcherCfg.Retries = runtimeCfg.Retries
	fetcherCfg.UserAgent = runtimeCfg.UserAgent
	fetcherCfg.AcceptLanguage = runtimeCfg.AcceptLanguage
	fetcher := crawl.NewFetcher(fetcherCfg)

	store := adapter.NewCrawlStore(db)
	extractor := extract.NewHTMLExtractor()

	orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{
		Config:    runtimeCfg,
		Scheduler: sched,
		Fetcher:   fetcher,
		Extractor: extractor,
		Store:     store,
	})

	ctx, stop := signalContext()
	defer stop()

	startTime := time.Now()
	stats, err := orch.Run(ctx, run.ID)
	elapsed := time.Since(startTime)

	fmt.Println()
	if err != nil && err != context.Canceled {
		fmt.Printf("Crawl FAILED: %v\n", err)
		fmt.Printf("Run %d state: check with 'site-lens crawl status --run %d'\n", run.ID, run.ID)
		return nil
	}
	if err == context.Canceled {
		fmt.Println("Crawl stopped (interrupted)")
	} else {
		fmt.Println("Crawl completed successfully!")
	}

	fmt.Println()
	fmt.Printf("Results for run %d:\n", run.ID)
	fmt.Printf("  Duration:       %s\n", elapsed.Round(time.Second))
	fmt.Printf("  URLs attempted: %d\n", stats.Attempted)
	fmt.Printf("  Pages saved:    %d\n", stats.SavedPages)
	fmt.Printf("  Failed:         %d\n", stats.FailedAttempts)
	fmt.Printf("  Max depth:      %d\n", stats.MaxDepth)

	if stats.Attempted > 0 {
		speed := float64(stats.Attempted) / elapsed.Seconds()
		fmt.Printf("  Speed:          %.1f pages/sec\n", speed)
	}

	if err == nil {
		// Record site-level AI crawler & /llms.txt readiness (best-effort so a
		// transient robots/llms timeout never fails a completed crawl).
		if aiCheck, aiErr := crawl.CheckSiteAIReadiness(ctx, rawURL, nil); aiErr == nil {
			aiCheck.SiteID = site.ID
			runIDCopy := run.ID
			aiCheck.RunID = &runIDCopy
			_, _ = db.SaveSiteAIReadiness(aiCheck)
		}

		// A completed crawl has stored facts, but reports need findings. Refresh
		// deterministic issues immediately so a new run is useful without a
		// second command. The same refresh remains available as `crawl issues`.
		issueResult, issueErr := adapter.NewIssueRunner(db).Run(ctx, run.ID)
		if issueErr != nil {
			return fmt.Errorf("analyze issues for run %d: %w", run.ID, issueErr)
		}
		fmt.Println()
		fmt.Println("Deterministic issue analysis:")
		printIssueAnalysisResult(issueResult)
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

	db, _, err := openDB(globalFlags)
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

	result, err := adapter.NewIssueRunner(db).RunWithOptions(context.Background(), runID, options)
	if err != nil {
		return fmt.Errorf("analyze issues for run %d: %w", runID, err)
	}

	fmt.Printf("Deterministic issue analysis for run %d\n", runID)
	fmt.Printf("  State:          %s\n", run.State)
	if len(options.RuleCodes) > 0 || len(options.PageURLs) > 0 {
		fmt.Printf("  Scope:          %s\n", issueScopeLabel(options))
	}
	printIssueAnalysisResult(result)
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

func issueScopeLabel(options adapter.IssueRunOptions) string {
	parts := make([]string, 0, 2)
	if len(options.RuleCodes) > 0 {
		parts = append(parts, "rule="+strings.Join(options.RuleCodes, ","))
	}
	if len(options.PageURLs) > 0 {
		parts = append(parts, "url="+strings.Join(options.PageURLs, ","))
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
	fmt.Printf("  Rule version:   %s\n", result.RuleVersion)
	fmt.Printf("  Pages scanned:  %d\n", result.SavedPagesScanned)
	fmt.Printf("  Issues found:   %d\n", result.IssuesFound)
	fmt.Printf("  Rows inserted:  %d\n", result.IssuesInserted)

	if result.IssuesFound == 0 {
		fmt.Println("  No deterministic issues found.")
		return
	}

	fmt.Println("  By severity:")
	for _, severity := range issueSeverityPrintOrder {
		if count := result.SeverityCounts[severity]; count > 0 {
			fmt.Printf("    %-8s %d\n", severity, count)
		}
	}

	fmt.Println("  By category:")
	for _, category := range issueCategoryPrintOrder {
		if count := result.CategoryCounts[category]; count > 0 {
			fmt.Printf("    %-15s %d\n", category, count)
		}
	}

	codes := sortedIssueCodes(result.CodeCounts)
	if len(codes) == 0 {
		return
	}
	fmt.Println("  By issue code:")
	for _, code := range codes {
		fmt.Printf("    %-32s %d\n", code, result.CodeCounts[code])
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

	db, _, err := openDB(globalFlags)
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

	attempts, saved, unsaved, err := db.AttemptPageStats(runID)
	if err != nil {
		return fmt.Errorf("get stats: %w", err)
	}

	fmt.Printf("Run %d\n", run.ID)
	fmt.Printf("  State:          %s\n", run.State)
	fmt.Printf("  Site ID:        %d\n", run.SiteID)
	fmt.Println()
	fmt.Printf("  Discovered:     %d\n", run.Discovered)
	fmt.Printf("  Scheduled:      %d\n", run.Scheduled)
	fmt.Printf("  Attempted:      %d\n", run.Attempted)
	fmt.Printf("  Saved pages:    %d\n", run.SavedPages)
	fmt.Printf("  Failed:         %d\n", run.FailedAttempts)
	fmt.Printf("  Max depth:      %d\n", run.DepthReached)
	fmt.Println()
	fmt.Printf("  Live stats:     %d attempts, %d saved, %d unsaved\n", attempts, saved, unsaved)
	fmt.Println()

	if run.StartedAt != nil {
		fmt.Printf("  Started:        %s\n", *run.StartedAt)
	}
	if run.CompletedAt != nil {
		fmt.Printf("  Completed:      %s\n", *run.CompletedAt)
	}
	if run.FailedAt != nil {
		fmt.Printf("  Failed:         %s\n", *run.FailedAt)
	}
	if run.StoppedAt != nil {
		fmt.Printf("  Stopped:        %s\n", *run.StoppedAt)
	}

	return nil
}

func cmdCrawlList(flags map[string]string, globalFlags map[string]string) error {
	db, _, err := openDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	projectSlug := flags["project"]
	if projectSlug == "" {
		return fmt.Errorf("crawl list: --project <slug> is required")
	}

	proj, err := db.GetProjectBySlug(projectSlug)
	if err != nil {
		return fmt.Errorf("lookup project %q: %w", projectSlug, err)
	}
	if proj == nil {
		return fmt.Errorf("project %q not found", projectSlug)
	}

	sites, err := db.ListSites(proj.ID)
	if err != nil {
		return fmt.Errorf("list sites: %w", err)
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
		fmt.Printf("Site: %s (id=%d)\n", site.BaseDomain, site.ID)
		fmt.Printf("  %-6s %-12s %-8s %-8s %-8s %s\n", "RunID", "State", "Attempt", "Saved", "Failed", "Created")
		for _, r := range runs {
			fmt.Printf("  %-6d %-12s %-8d %-8d %-8d %s\n",
				r.ID, r.State, r.Attempted, r.SavedPages, r.FailedAttempts, r.CreatedAt)
		}
		fmt.Println()
	}

	if !found {
		fmt.Printf("No runs found for project %q.\n", projectSlug)
		fmt.Printf("Start one with: site-lens crawl run --project %s <url>\n", projectSlug)
	}

	return nil
}

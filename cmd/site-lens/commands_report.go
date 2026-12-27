package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/review"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func openDBMode(globalFlags map[string]string, readOnly bool) (*storage.DB, *config.Config, error) {
	if !readOnly {
		return openSavedDB(globalFlags)
	}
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
	db, err := storage.OpenReadOnly(dbPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, noDatabase(dbPath)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("open read-only database %s: %w", dbPath, err)
	}
	warnDatabase(dbPath)
	return db, cfg, nil
}

func boolFlag(flags map[string]string, name string) bool {
	v, ok := flags[name]
	if !ok {
		return false
	}
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "" || v == "true" || v == "1" || v == "yes"
}

// ────────────────────────────────────────────────────────────────
// crawl ai-readiness
// ────────────────────────────────────────────────────────────────

func cmdCrawlAIReadiness(flags map[string]string, positional []string) error {
	if len(positional) == 0 {
		return fmt.Errorf("crawl ai-readiness: URL is required\nUsage: site-lens crawl ai-readiness <url> [--format text|json]")
	}
	rawURL, _, err := ensureHTTPURL(positional[0])
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", positional[0], err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	check, err := crawl.CheckSiteAIReadiness(ctx, rawURL, nil)
	if err != nil {
		return fmt.Errorf("check AI readiness: %w", err)
	}
	issues := extract.NewIssueRuleEngine().EvaluateSiteAIReadiness(1, check)

	format := strings.ToLower(strings.TrimSpace(flags["format"]))
	if format == "json" {
		payload := struct {
			Check  seo.SiteAIReadiness `json:"check"`
			Issues []seo.DetectedIssue `json:"issues,omitempty"`
		}{Check: check, Issues: issues}
		encoded, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		return printAll(string(encoded) + "\n")
	}

	printf("Site AI/GEO Readiness: %s\n", check.BaseURL)
	printf("  robots.txt:  HTTP %d (%s)\n", check.RobotsStatus, check.RobotsURL)
	printf("  llms.txt:    HTTP %d (%d bytes, %s)\n", check.LLMSTxtStatus, check.LLMSTxtBytes, check.LLMSTxtURL)
	for _, note := range check.DocumentNotes() {
		printf("  %s\n", note)
	}
	println("  AI Crawler Policies:")
	for _, c := range check.Crawlers {
		status := c.AccessSummary()
		switch status {
		case "allowed":
			status = "ALLOW"
		case "blocked":
			status = "BLOCK"
		case "unknown":
			status = "UNKNOWN"
		}
		printf("    %-20s %-10s %-7s %s (%s)\n", c.UserAgent, "["+string(c.Role)+"]", status, c.Target, c.Reason)
	}
	if len(issues) > 0 {
		println("  Deterministic Findings:")
		for _, iss := range issues {
			printf("    [%s] %s — %s\n", iss.Severity, iss.Code, iss.Details)
		}
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// report commands
// ────────────────────────────────────────────────────────────────

func cmdReport(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("report: expected subcommand (generate, export or export-links)")
	}
	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}
	switch sub {
	case "export-links":
		i := slices.Index(args, sub)
		return cmdExportLinks(slices.Concat(args[:i], args[i+1:]), globalFlags)
	case "generate":
		if err := validateFlags(args, "run compare format out", "read-only re-eval update-current", 1); err != nil {
			return err
		}
		return cmdReportGenerate(fl, globalFlags)
	case "export":
		if len(positional) != 1 {
			return fmt.Errorf("report export: unexpected arguments")
		}
		return cmdReportExport(fl, globalFlags)
	default:
		return fmt.Errorf("report: unknown subcommand %q (try generate, export or export-links)", sub)
	}
}

func cmdReportGenerate(flags map[string]string, globalFlags map[string]string) error {
	runID, err := requiredRunID("report generate", flags)
	if err != nil {
		return err
	}

	var compareRunID *int64
	if rawCmp := strings.TrimSpace(flags["compare"]); rawCmp != "" {
		if rawCmp == flagValueTrue {
			return fmt.Errorf("report generate: --compare requires a run id")
		}
		id, err := strconv.ParseInt(rawCmp, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("report generate: invalid --compare run id %q", rawCmp)
		}
		compareRunID = &id
	}

	readOnly := boolFlag(flags, "read-only")
	reEval := boolFlag(flags, "re-eval")
	format := strings.ToLower(strings.TrimSpace(flags["format"]))
	if format == "" {
		format = "all"
	}
	outDir := strings.TrimSpace(flags["out"])
	if outDir != "" && format != "all" {
		return fmt.Errorf("use --out with --format all or omit --out to stream one format")
	}

	db, cfg, err := openDBMode(globalFlags, readOnly)
	if err != nil {
		return err
	}
	defer db.Close()

	if compareRunID == nil {
		if err := requireReportPages(db, runID); err != nil {
			return err
		}
	}
	data, err := adapter.LoadReportData(db, runID, adapter.ReportLoadOptions{
		CompareRunID:       compareRunID,
		EvaluateInMemory:   reEval,
		IncludeSiteHistory: true,
		IncludeAnalytics:   true,
	})
	if err != nil {
		return err
	}

	// Single-format stdout mode when --out is omitted and format != all.
	if outDir == "" && format != "all" {
		switch format {
		case "json":
			b, err := report.RenderJSON(data)
			if err != nil {
				return err
			}
			return printAll(string(b) + "\n")
		case "markdown", "md":
			return printAll(report.RenderMarkdown(data))
		case "stakeholder", "stakeholder-html":
			htmlStr, err := report.RenderStakeholderHTML(data)
			if err != nil {
				return err
			}
			return printAll(htmlStr)
		case "technical", "technical-html":
			htmlStr, err := report.RenderTechnicalHTML(data)
			if err != nil {
				return err
			}
			return printAll(htmlStr)
		default:
			return fmt.Errorf("report generate: unsupported --format %q (use all, json, markdown, stakeholder, technical)", format)
		}
	}

	// Package mode (writes dated package + updates `current` pointer).
	updateCurrent := false
	if outDir == "" {
		slug := data.Project.Slug
		if !filepath.IsLocal(slug) || filepath.Base(slug) != slug || slug == "." {
			return fmt.Errorf("invalid project slug for automatic report directory")
		}
		reportDate := time.Now().UTC().Format("2006-01-02")
		outDir = filepath.Join(cfg.DataDir, "projects", data.Project.Slug, "reports", reportDate)
		updateCurrent = true
	} else {
		updateCurrent = boolFlag(flags, "update-current")
		outDir = filepath.Clean(outDir)
	}
	data.RunKey, err = reportRunKey(db.Path(), data)
	if err != nil {
		return err
	}
	undo, err := claimReportFolder(outDir, data)
	for i := 2; err != nil && flags["out"] == "" && checkReportFolder(outDir, data) != nil && i <= 1000; i++ {
		// Another run or somebody's own files are in today's folder.
		outDir = strings.TrimSuffix(outDir, fmt.Sprintf("-%d", i-1)) + fmt.Sprintf("-%d", i)
		undo, err = claimReportFolder(outDir, data)
	}
	if err != nil {
		return err
	}

	manifest, err := saveBundle(db, data, outDir, updateCurrent, readOnly, "")
	if err != nil {
		if manifest == nil {
			undo()
		}
		return err
	}
	printf("Report package generated for %s (run #%d)\n", data.Site.BaseDomain, data.Run.ID)
	printf("  Directory:        %s\n", manifest.PackageDir)
	if data.Health.Overall != nil {
		printf("  Health Scores:    Overall=%s  SEO=%s  Tech=%s  A11y=%s  AI/GEO=%s\n",
			report.FormatScore(data.Health.Overall), report.FormatScore(data.Health.SEO), report.FormatScore(data.Health.Technical), report.FormatScore(data.Health.Accessibility), report.FormatScore(data.Health.AIGEO))
	} else if data.SampleHealth.Overall != nil {
		println(" ", data.SampleScoreText())
	}
	if data.Health.UnavailableReason != "" {
		printf("  Site scores unavailable: %s\n", data.Health.UnavailableReason)
	}
	printf("  Files:            %s\n", strings.Join(manifest.Files, ", "))
	if manifest.CurrentLink != "" {
		printf("  Current pointer:  %s\n", manifest.CurrentLink)
	}
	return nil
}

func saveBundle(db *storage.DB, data report.ReportData, outDir string, updateCurrent, readOnly bool, reportType string) (*report.PackageManifest, error) {
	manifest, err := writePackage(db.Path(), data, outDir, updateCurrent)
	if err != nil {
		return nil, err
	}

	if !readOnly {
		proj, projErr := db.GetProjectBySlug(data.Project.Slug)
		if projErr != nil {
			return nil, fmt.Errorf("look up report project: %w", projErr)
		}
		if proj == nil {
			return nil, fmt.Errorf("report project missing")
		}
		if reportType == "" {
			reportType = "full"
			if data.Diff != nil {
				reportType = "comparison"
			}
		}
		configJSON := "{}"
		if reportType == "paused_audit" {
			configJSON = auditDigest(manifest.PackageDir)
			if configJSON == "" {
				return nil, fmt.Errorf("could not check the unfinished report files")
			}
		}
		_, saveErr := db.SaveReportPackage(storage.ReportPackageRecord{
			ProjectID:       proj.ID,
			RunID:           data.Run.ID,
			CompareRunID:    manifest.CompareRunID,
			ReportDate:      manifest.ReportDate,
			ReportType:      reportType,
			SchemaVersion:   data.Provenance.SchemaVersion,
			RuleVersion:     data.Provenance.RuleVersion,
			ConfigJSON:      configJSON,
			PackagePath:     manifest.PackageDir,
			StakeholderHTML: manifest.StakeholderFile,
			TechnicalHTML:   manifest.TechnicalFile,
			RawDataJSON:     manifest.RawDataFile,
		})
		if saveErr != nil {
			return manifest, fmt.Errorf("record report package: %w", saveErr)
		}
	}

	return manifest, nil
}

// ────────────────────────────────────────────────────────────────
// compare command
// ────────────────────────────────────────────────────────────────

func cmdCompare(args []string, globalFlags map[string]string) error {
	if err := validateFlags(args, "base target format", "locales read-only re-eval", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args)
	baseStr := strings.TrimSpace(flags["base"])
	targetStr := strings.TrimSpace(flags["target"])
	if baseStr == "" || targetStr == "" || baseStr == flagValueTrue || targetStr == flagValueTrue {
		return fmt.Errorf("compare: --base <run-id> and --target <run-id> are required")
	}
	baseID, err := strconv.ParseInt(baseStr, 10, 64)
	if err != nil || baseID <= 0 {
		return fmt.Errorf("compare: invalid --base run id %q", baseStr)
	}
	targetID, err := strconv.ParseInt(targetStr, 10, 64)
	if err != nil || targetID <= 0 {
		return fmt.Errorf("compare: invalid --target run id %q", targetStr)
	}

	readOnly := boolFlag(flags, "read-only") || boolFlag(flags, "locales")
	reEval := boolFlag(flags, "re-eval")
	format := strings.ToLower(strings.TrimSpace(flags["format"]))
	if format == "" {
		format = "markdown"
	}

	db, _, err := openDBMode(globalFlags, readOnly)
	if err != nil {
		return err
	}
	defer db.Close()

	svc := review.Service{DB: db, Reevaluate: reEval}
	if boolFlag(flags, "locales") {
		baseSnap, err := svc.Run(baseID)
		if err != nil {
			return err
		}
		targetSnap, err := svc.Run(targetID)
		if err != nil {
			return err
		}
		diff, err := report.CompareLocales(baseSnap, targetSnap)
		if err != nil {
			return err
		}
		switch format {
		case "json":
			return json.NewEncoder(os.Stdout).Encode(diff)
		case "markdown", "md", "text":
			err = printAll(report.LocaleComparisonMarkdown(diff))
			return err
		default:
			return fmt.Errorf("unsupported locale comparison format")
		}
	}
	diff, err := svc.Compare(baseID, targetID)
	if err != nil {
		return err
	}

	switch format {
	case "json":
		b, err := report.RenderDiffJSON(diff)
		if err != nil {
			return err
		}
		return printAll(string(b) + "\n")
	case "markdown", "md", "text":
		return printAll(report.RenderDiffMarkdown(diff))
	default:
		return fmt.Errorf("compare: unsupported --format %q (use markdown or json)", format)
	}
}

// ────────────────────────────────────────────────────────────────
// query command (fast machine/agent/operator Q&A over stored runs)
// ────────────────────────────────────────────────────────────────

func cmdQuery(args []string, globalFlags map[string]string) error {
	if err := validateFlags(args, "run project-origin simulate-links to issue category severity url-contains status limit format", "overlap graph render locales entities policy indexing inventory read-only re-eval", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args)
	if raw, ok := flags["status"]; ok {
		status := strings.ToLower(strings.TrimSpace(raw))
		switch status {
		case "all", "2xx", "3xx", "4xx", "5xx", "broken", "error", "blocked", "network", "0", "robots_denied", "robots_unavailable", "budget_exceeded", "filtered_out", "out_of_scope", "rate_limited", "file_too_large":
		default:
			if code, err := strconv.Atoi(status); err != nil || len(status) != 3 || code < 100 || code > 599 {
				return fmt.Errorf("invalid --status. Use all, 100–599, 2xx, 3xx, 4xx, 5xx, broken, error, blocked, network, 0, robots_denied, robots_unavailable, budget_exceeded, filtered_out, out_of_scope, file_too_large or rate_limited")
			}
		}
	}
	filterErr := validateIssueFilters(flags)
	if filterErr != nil && (flags["issue"] == "" || boolFlag(flags, "re-eval")) {
		return filterErr
	}
	runID, err := requiredRunID("query", flags)
	if err != nil {
		return err
	}

	if origin := flags["project-origin"]; origin != "" && (!boolFlag(flags, "graph") || flags["simulate-links"] != "" || !config.ValidHTTPSOrigin(origin)) {
		return fmt.Errorf("--project-origin requires --graph, a normalized HTTPS origin without path, credentials, query or fragment, and no --simulate-links")
	}
	var plan []byte
	if name := flags["simulate-links"]; name != "" {
		if !boolFlag(flags, "graph") || flags["to"] != "" || flags["limit"] != "" || flags["url-contains"] != "" {
			return fmt.Errorf("--simulate-links requires --graph without --to, --limit or --url-contains")
		}
		plan, err = observationFile(name)
		if err != nil {
			return err
		}
		if len(plan) == 0 {
			return fmt.Errorf("empty link plan")
		}
	}
	if flags["to"] != "" && flags["limit"] != "" {
		return fmt.Errorf("--limit applies only to graph rows, not to an individual path")
	}
	limit := 50
	if flags["project-origin"] != "" {
		limit = 0 // The full projection includes all documents unless explicitly limited.
	}
	if v := strings.TrimSpace(flags["limit"]); v != "" && v != flagValueTrue {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("--limit requires a positive integer")
		}
		limit = n
	}

	readOnly := boolFlag(flags, "read-only") || boolFlag(flags, "locales") || boolFlag(flags, "render") || boolFlag(flags, "entities") || boolFlag(flags, "overlap") || boolFlag(flags, "graph")
	reEval := boolFlag(flags, "re-eval")
	format := strings.ToLower(strings.TrimSpace(flags["format"]))
	if format == "" {
		format = "text"
	}

	db, _, err := openDBMode(globalFlags, readOnly)
	if err != nil {
		return err
	}
	defer db.Close()

	if filterErr != nil {
		_, n, err := db.QueryIssues(runID, flags["issue"], "", "", "", 1)
		if err != nil {
			return err
		}
		if n == 0 {
			return filterErr
		}
		code := flags["issue"]
		delete(flags, "issue")
		if err := validateIssueFilters(flags); err != nil {
			return err
		}
		flags["issue"] = code
	}
	result, err := adapter.QueryRun(db, adapter.QueryFilter{
		ProjectOrigin: flags["project-origin"],
		LinkPlan:      plan,
		Graph:         boolFlag(flags, "graph"), Destination: flags["to"], Overlap: boolFlag(flags, "overlap"),
		Render:  boolFlag(flags, "render"),
		Locales: boolFlag(flags, "locales"), Entities: boolFlag(flags, "entities"),
		Policy:           boolFlag(flags, "policy"),
		Indexing:         boolFlag(flags, "indexing"),
		Inventory:        boolFlag(flags, "inventory"),
		RunID:            runID,
		IssueCode:        flags["issue"],
		Category:         flags["category"],
		Severity:         flags["severity"],
		URLContains:      flags["url-contains"],
		StatusFilter:     flags["status"],
		Limit:            limit,
		EvaluateInMemory: reEval,
	})
	if err != nil {
		return err
	}

	switch format {
	case "json":
		b, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		return printAll(string(b) + "\n")
	case "markdown", "md":
		var out strings.Builder
		writeQueryMarkdown(&out, result)
		return printAll(out.String())
	case "text":
		var out strings.Builder
		writeQueryText(&out, result)
		return printAll(out.String())
	default:
		return fmt.Errorf("query: unsupported --format %q (use text, markdown, json)", format)
	}
}

// Include the trail even if the terminal response was a 200. A query for
// 3xx must explain why the URL matched.
func describeAttempt(a report.AttemptFact) string {
	statuses := make([]string, 0, len(a.Hops))
	for _, h := range a.Hops {
		if h.StatusCode > 0 {
			statuses = append(statuses, strconv.Itoa(h.StatusCode))
		} else {
			statuses = append(statuses, h.Termination)
		}
	}
	if len(statuses) == 0 && a.StatusCode != nil {
		statuses = append(statuses, strconv.Itoa(*a.StatusCode))
	}
	if len(statuses) == 0 {
		return a.ErrorType
	}
	summary := strings.Join(statuses, " → ")
	if a.ErrorType != "" && a.ErrorType != "redirect" && a.ErrorType != statuses[len(statuses)-1] {
		summary += " (" + a.ErrorType + ")"
	}
	return summary
}

func writeQueryText(w io.Writer, res adapter.QueryResult) {
	fmt.Fprintf(w, "Query results for %s (run #%d) — %d total matched\n", res.SiteDomain, res.RunID, res.TotalMatched)
	if res.ProjectedGraph != nil {
		fmt.Fprint(w, report.ProjectionMarkdown(res.ProjectedGraph))
		return
	}
	if res.Simulation != nil {
		fmt.Fprint(w, report.LinkSimulationMarkdown(res.Simulation))
		return
	}
	if res.Overlap != nil {
		fmt.Fprint(w, report.OverlapMarkdown(res.Overlap))
		return
	}
	if res.GraphPath != nil {
		fmt.Fprint(w, report.GraphPathMarkdown(res.GraphPath))
		return
	}
	if res.Graph != nil {
		fmt.Fprint(w, report.GraphMarkdown(res.Graph))
		return
	}
	if res.Rendering != nil {
		for _, obs := range res.Rendering.Pages {
			fmt.Fprintf(w, "  %s  %s · %s  %s\n", obs.URL, obs.Status, obs.Reason, strings.Join(obs.Changes, ", "))
		}
		return
	}
	if res.Locale != nil {
		for _, row := range res.Locale.Rows {
			fmt.Fprintf(w, "  %s  %s  lang=%s dir=%s detected=%s  %s\n", row.URL, row.Disposition, row.Declared, row.Direction, row.Detected, strings.Join(row.Reasons, ", "))
		}
		return
	}
	if res.Entities != nil {
		for _, p := range res.Entities.Pages {
			fmt.Fprintf(w, "  %s  %d nodes · %d findings\n", p.URL, len(p.Nodes), len(p.Findings))
		}
		return
	}
	for _, d := range res.Indexing {
		fmt.Fprintf(w, "  %s  crawl=%s  index=%s  preview=%s  as-of=%s\n", d.URL, d.Crawl, d.Index, d.Preview, d.AsOf)
	}
	if res.Policy != nil {
		for _, d := range res.Policy.Decisions {
			fmt.Fprintf(w, "  %s  %s/%s  %s  %s  %s", d.URL, d.Product, d.Purpose, d.State, d.Verdict, d.Reason)
			if d.PreviewState != "" {
				fmt.Fprintf(w, "  %s=%s (%s)", res.Policy.PreviewDate, d.PreviewState, d.PreviewVerdict)
			}
			fmt.Fprintln(w)
		}
	}
	if res.Inventory != nil {
		for _, d := range res.Inventory.Rows {
			fmt.Fprintf(w, "  %s  %s  %s\n", d.Disposition, d.URL, strings.Join(d.Reasons, ", "))
		}
	}
	if len(res.Attempts) > 0 {
		for _, a := range res.Attempts {
			status := describeAttempt(a)
			fmt.Fprintf(w, "  %-12s %s\n", status, a.URL)
		}
		return
	}
	for _, iss := range res.Issues {
		fmt.Fprintf(w, "  [%-7s] %-14s %-32s %s", iss.Severity, iss.Category, iss.Code, iss.URL)
		if iss.Details != "" {
			fmt.Fprintf(w, " (%s)", iss.Details)
		}
		fmt.Fprintln(w)
	}
}

func writeQueryMarkdown(w io.Writer, res adapter.QueryResult) {
	fmt.Fprintf(w, "### Query Results — %s (Run #%d, %d matched)\n\n", res.SiteDomain, res.RunID, res.TotalMatched)
	if res.ProjectedGraph != nil {
		fmt.Fprint(w, report.ProjectionMarkdown(res.ProjectedGraph))
		return
	}
	if res.Simulation != nil {
		fmt.Fprint(w, report.LinkSimulationMarkdown(res.Simulation))
		return
	}
	if res.Overlap != nil {
		fmt.Fprint(w, report.OverlapMarkdown(res.Overlap))
		return
	}
	if res.GraphPath != nil {
		fmt.Fprint(w, report.GraphPathMarkdown(res.GraphPath))
		return
	}
	if res.Graph != nil {
		fmt.Fprint(w, report.GraphMarkdown(res.Graph))
		return
	}
	if res.Rendering != nil {
		fmt.Fprint(w, report.ParityMarkdown(res.Rendering))
		return
	}
	if res.Locale != nil {
		fmt.Fprint(w, report.LocaleMarkdown(res.Locale))
		return
	}
	if res.Entities != nil {
		fmt.Fprint(w, report.EntitiesMarkdown(res.Entities))
		return
	}
	if len(res.Indexing) > 0 {
		fmt.Fprint(w, report.IndexingQueryMarkdown(res.Indexing))
		return
	}
	if res.Policy != nil {
		fmt.Fprint(w, report.ProviderPolicyQueryMarkdown(res.Policy))
		return
	}
	if res.Inventory != nil {
		fmt.Fprint(w, report.DiscoveryQueryMarkdown(res.Inventory))
		return
	}
	if len(res.Attempts) > 0 {
		fmt.Fprintln(w, "| Status / Error | URL |")
		fmt.Fprintln(w, "|---|---|")
		for _, a := range res.Attempts {
			status := describeAttempt(a)
			fmt.Fprintf(w, "| %s | `%s` |\n", status, a.URL)
		}
		return
	}
	fmt.Fprintln(w, "| Severity | Category | Control | URL | Details |")
	fmt.Fprintln(w, "|---|---|---|---|---|")
	for _, iss := range res.Issues {
		fmt.Fprintf(w, "| %s | %s | `%s` | `%s` | %s |\n", iss.Severity, iss.Category, iss.Code, iss.URL, iss.Details)
	}
}

// ────────────────────────────────────────────────────────────────
// analytics commands (GSC / GA4 / AI referral snapshot ingestion)
// ────────────────────────────────────────────────────────────────

func cmdAnalytics(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("analytics: expected import, summary, import-observations, fetch, observations or compare")
	}
	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}
	if _, requested := fl["read-only"]; requested && (sub == "import" || sub == "import-observations" || sub == "fetch") {
		return fmt.Errorf("analytics %s cannot write with --read-only", sub)
	}
	specs := map[string]struct{ values, switches string }{
		"import-observations": {"site file data", ""},
		"fetch":               {"site file token-env", ""},
		"observations":        {"site source scope", "history read-only"},
		"compare":             {"site base target", "read-only"},
		"import":              {"site file source", ""},
		"summary":             {"site format", "read-only"},
	}
	if spec, ok := specs[sub]; ok {
		if err := validateFlags(args, spec.values, spec.switches, 1); err != nil {
			return fmt.Errorf("analytics %s: %w", sub, err)
		}
	}
	switch sub {
	case "import-observations", "fetch", "observations", "compare":
		return cmdObservations(sub, fl, globalFlags)
	case "import":
		return cmdAnalyticsImport(fl, globalFlags)
	case "summary":
		return cmdAnalyticsSummary(fl, globalFlags)
	default:
		return fmt.Errorf("analytics: unknown subcommand %q (try --help)", sub)
	}
}

func cmdAnalyticsImport(flags map[string]string, globalFlags map[string]string) error {
	siteRef := strings.TrimSpace(flags["site"])
	filePath := strings.TrimSpace(flags["file"])
	if siteRef == "" || siteRef == flagValueTrue {
		return fmt.Errorf("analytics import: --site <domain-or-id> is required")
	}
	if filePath == "" || filePath == flagValueTrue {
		return fmt.Errorf("analytics import: --file <snapshot.json> is required")
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read snapshot file: %w", err)
	}
	fallbackSource := seo.AnalyticsSource(strings.ToLower(strings.TrimSpace(flags["source"])))
	snap, err := analytics.ParseSnapshotJSON(raw, fallbackSource)
	if err != nil {
		return err
	}

	db, _, err := openSavedDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	site, err := lookupSiteToChange(db, siteRef)
	if err != nil {
		return err
	}
	snap.SiteID = site.ID

	saved, err := db.SaveAnalyticsSnapshot(snap)
	if err != nil {
		return fmt.Errorf("save analytics snapshot: %w", err)
	}
	printf("Imported %s analytics snapshot #%d for %s (%s to %s)\n",
		saved.Source, saved.ID, site.BaseDomain, saved.PeriodStart, saved.PeriodEnd)
	return nil
}

func cmdAnalyticsSummary(flags map[string]string, globalFlags map[string]string) error {
	siteRef := strings.TrimSpace(flags["site"])
	if siteRef == "" || siteRef == flagValueTrue {
		return fmt.Errorf("analytics summary: --site <domain-or-id> is required")
	}
	readOnly := boolFlag(flags, "read-only")
	format := strings.ToLower(strings.TrimSpace(flags["format"]))
	if format == "" {
		format = "text"
	}
	if format != "text" && format != "json" && format != "markdown" && format != "md" {
		return fmt.Errorf("analytics summary: unsupported --format %q (use text, markdown or json)", format)
	}

	db, _, err := openDBMode(globalFlags, readOnly)
	if err != nil {
		return err
	}
	defer db.Close()

	site, err := lookupSiteByRef(db, siteRef)
	if err != nil {
		return err
	}
	snaps, err := db.ListAnalyticsSnapshots(site.ID)
	if err != nil {
		return err
	}
	for i := range snaps {
		for j := range snaps[i].TopPages {
			item := &snaps[i].TopPages[j]
			item.URL = normalize.RedactURL(item.URL)
		}
	}
	summary := analytics.SummarizeLongitudinal(snaps)

	if format == "json" {
		b, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return err
		}
		return printAll(string(b) + "\n")
	}

	if summary == nil || summary.Latest == nil {
		printf("No analytics snapshots recorded for %s.\n", site.BaseDomain)
		return nil
	}
	var out strings.Builder
	title, mark := "", "  "
	if format == "markdown" || format == "md" {
		title, mark = "## ", "- "
	}
	fmt.Fprintf(&out, "%sAnalytics summary for %s (%d snapshots)\n", title, site.BaseDomain, summary.SnapshotCount)
	if title != "" {
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "%sLatest period: %s to %s (%s)\n", mark, summary.Latest.PeriodStart, summary.Latest.PeriodEnd, summary.Latest.Source)
	for _, line := range summary.Lines() {
		fmt.Fprintf(&out, "%s%s: %s\n", mark, line.Name, line.Text)
	}
	return printAll(out.String())
}

// lookupSiteToChange takes the exact name or the number alone. Numbers under the
// other form of the address could belong to another site.
func lookupSiteToChange(db *storage.DB, ref string) (*storage.Site, error) {
	site, err := lookupSiteByRef(db, ref)
	if err != nil {
		return nil, err
	}
	if _, err := strconv.ParseInt(ref, 10, 64); err != nil && !strings.EqualFold(strings.TrimSpace(ref), site.BaseDomain) {
		return nil, fmt.Errorf("site %q not found. To import for %s, use --site %s", ref, site.BaseDomain, site.BaseDomain)
	}
	return site, nil
}

func lookupSiteByRef(db *storage.DB, ref string) (*storage.Site, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		site, err := db.GetSite(id)
		if err != nil {
			return nil, err
		}
		if site == nil {
			return nil, fmt.Errorf("site id %d not found", id)
		}
		return site, nil
	}
	projects, err := db.ListProjects()
	if err != nil {
		return nil, err
	}
	wantDomain := strings.TrimSpace(ref)
	var match, partner *storage.Site
	partners := 0
	for _, p := range projects {
		sites, err := db.ListSites(p.ID)
		if err != nil {
			return nil, err
		}
		for _, s := range sites {
			if strings.EqualFold(s.BaseDomain, wantDomain) {
				if match != nil {
					return nil, fmt.Errorf("multiple sites match %q; use a numeric site ID", ref)
				}
				match = s
			}
			if strings.EqualFold(s.BaseDomain, otherName(strings.ToLower(wantDomain))) {
				partner = s
				partners++
			}
		}
	}
	if match != nil {
		return match, nil
	}
	if partners == 1 {
		return partner, nil // example.com for www.example.com
	}
	if partners > 1 {
		return nil, fmt.Errorf("multiple sites match %q; use a numeric site ID", ref)
	}
	return nil, fmt.Errorf("site %q not found", ref)
}

// Check saved rows even when a run stopped before its counters were updated.
// Comparisons and release checks handle missing evidence separately.
func requireReportPages(db *storage.DB, id int64) error {
	_, pages, _, err := db.AttemptPageStats(id)
	if err != nil {
		return fmt.Errorf("count saved pages: %w", err)
	}
	if pages > 0 {
		return nil
	}
	r, err := db.GetRun(id)
	if err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("run %d not found", id)
	}
	attempts, err := db.ListAttempts(id)
	if err != nil {
		return err
	}
	coverage, err := db.RunCoverage(id)
	if err != nil {
		return err
	}
	reason := noPagesReason(attempts, false, coverage.CompletionReason)
	return fmt.Errorf("run %d saved no pages. There is nothing to report. %s", id, reason)
}

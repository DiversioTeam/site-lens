package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func openDBMode(globalFlags map[string]string, readOnly bool) (*storage.DB, *config.Config, error) {
	if !readOnly {
		return openDB(globalFlags)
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
	if err != nil {
		return nil, nil, fmt.Errorf("open read-only database %s: %w", dbPath, err)
	}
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
		fmt.Println(string(encoded))
		return nil
	}

	fmt.Printf("Site AI/GEO Readiness: %s\n", check.BaseURL)
	fmt.Printf("  robots.txt:  HTTP %d (%s)\n", check.RobotsStatus, check.RobotsURL)
	fmt.Printf("  llms.txt:    HTTP %d (%d bytes, %s)\n", check.LLMSTxtStatus, check.LLMSTxtBytes, check.LLMSTxtURL)
	fmt.Println("  AI Crawler Policies (root '/'):")
	for _, c := range check.Crawlers {
		status := "ALLOW"
		if !c.Allowed {
			status = "BLOCK"
		}
		fmt.Printf("    %-20s %-10s %s\n", c.UserAgent, "["+string(c.Role)+"]", status)
	}
	if len(issues) > 0 {
		fmt.Println("  Deterministic Findings:")
		for _, iss := range issues {
			fmt.Printf("    [%s] %s — %s\n", iss.Severity, iss.Code, iss.Details)
		}
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// report commands
// ────────────────────────────────────────────────────────────────

func cmdReport(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("report: expected subcommand (generate)")
	}
	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}
	switch sub {
	case "generate":
		return cmdReportGenerate(fl, globalFlags)
	default:
		return fmt.Errorf("report: unknown subcommand %q (try generate)", sub)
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

	db, cfg, err := openDBMode(globalFlags, readOnly)
	if err != nil {
		return err
	}
	defer db.Close()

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
			fmt.Println(string(b))
			return nil
		case "markdown", "md":
			fmt.Print(report.RenderMarkdown(data))
			return nil
		case "stakeholder", "stakeholder-html":
			htmlStr, err := report.RenderStakeholderHTML(data)
			if err != nil {
				return err
			}
			fmt.Print(htmlStr)
			return nil
		case "technical", "technical-html":
			htmlStr, err := report.RenderTechnicalHTML(data)
			if err != nil {
				return err
			}
			fmt.Print(htmlStr)
			return nil
		default:
			return fmt.Errorf("report generate: unsupported --format %q (use all, json, markdown, stakeholder, technical)", format)
		}
	}

	// Package mode (writes dated package + updates `current` pointer).
	updateCurrent := false
	if outDir == "" {
		reportDate := time.Now().UTC().Format("2006-01-02")
		outDir = filepath.Join(cfg.DataDir, "projects", data.Project.Slug, "reports", reportDate)
		updateCurrent = true
	} else {
		updateCurrent = boolFlag(flags, "update-current")
	}

	manifest, err := report.WritePackage(data, outDir, updateCurrent)
	if err != nil {
		return err
	}

	if !readOnly {
		if proj, projErr := db.GetProjectBySlug(data.Project.Slug); projErr == nil && proj != nil {
			reportType := "full"
			if data.Diff != nil {
				reportType = "comparison"
			}
			_, _ = db.SaveReportPackage(storage.ReportPackageRecord{
				ProjectID:       proj.ID,
				RunID:           data.Run.ID,
				CompareRunID:    manifest.CompareRunID,
				ReportDate:      manifest.ReportDate,
				ReportType:      reportType,
				SchemaVersion:   data.Provenance.SchemaVersion,
				RuleVersion:     data.Provenance.RuleVersion,
				ConfigJSON:      "{}",
				PackagePath:     manifest.PackageDir,
				StakeholderHTML: manifest.StakeholderFile,
				TechnicalHTML:   manifest.TechnicalFile,
				RawDataJSON:     manifest.RawDataFile,
			})
		}
	}

	fmt.Printf("Report package generated for %s (run #%d)\n", data.Site.BaseDomain, data.Run.ID)
	fmt.Printf("  Directory:        %s\n", manifest.PackageDir)
	fmt.Printf("  Health Scores:    Overall=%d  SEO=%d  Tech=%d  A11y=%d  AI/GEO=%d\n",
		data.Health.Overall, data.Health.SEO, data.Health.Technical, data.Health.Accessibility, data.Health.AIGEO)
	fmt.Printf("  Files:            %s\n", strings.Join(manifest.Files, ", "))
	if manifest.CurrentLink != "" {
		fmt.Printf("  Current pointer:  %s\n", manifest.CurrentLink)
	}
	return nil
}

// ────────────────────────────────────────────────────────────────
// compare command
// ────────────────────────────────────────────────────────────────

func cmdCompare(args []string, globalFlags map[string]string) error {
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

	readOnly := boolFlag(flags, "read-only")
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

	baseSnap, err := adapter.LoadRunSnapshot(db, baseID, reEval)
	if err != nil {
		return err
	}
	targetSnap, err := adapter.LoadRunSnapshot(db, targetID, reEval)
	if err != nil {
		return err
	}
	diff := report.Compare(baseSnap, targetSnap)

	switch format {
	case "json":
		b, err := report.RenderDiffJSON(diff)
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	case "markdown", "md", "text":
		fmt.Print(report.RenderDiffMarkdown(diff))
		return nil
	default:
		return fmt.Errorf("compare: unsupported --format %q (use markdown or json)", format)
	}
}

// ────────────────────────────────────────────────────────────────
// query command (fast machine/agent/operator Q&A over stored runs)
// ────────────────────────────────────────────────────────────────

func cmdQuery(args []string, globalFlags map[string]string) error {
	flags, _ := parseFlags(args)
	runID, err := requiredRunID("query", flags)
	if err != nil {
		return err
	}

	limit := 50
	if v := strings.TrimSpace(flags["limit"]); v != "" && v != flagValueTrue {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	readOnly := boolFlag(flags, "read-only")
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

	result, err := adapter.QueryRun(db, adapter.QueryFilter{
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
		fmt.Println(string(b))
		return nil
	case "markdown", "md":
		printQueryMarkdown(result)
		return nil
	case "text":
		printQueryText(result)
		return nil
	default:
		return fmt.Errorf("query: unsupported --format %q (use text, markdown, json)", format)
	}
}

func printQueryText(res adapter.QueryResult) {
	fmt.Printf("Query results for %s (run #%d) — %d total matched\n", res.SiteDomain, res.RunID, res.TotalMatched)
	if len(res.Attempts) > 0 {
		for _, a := range res.Attempts {
			status := a.ErrorType
			if a.StatusCode != nil {
				status = fmt.Sprintf("HTTP %d", *a.StatusCode)
			}
			fmt.Printf("  %-12s %s\n", status, a.URL)
		}
		return
	}
	for _, iss := range res.Issues {
		fmt.Printf("  [%-7s] %-14s %-32s %s", iss.Severity, iss.Category, iss.Code, iss.URL)
		if iss.Details != "" {
			fmt.Printf(" (%s)", iss.Details)
		}
		fmt.Println()
	}
}

func printQueryMarkdown(res adapter.QueryResult) {
	fmt.Printf("### Query Results — %s (Run #%d, %d matched)\n\n", res.SiteDomain, res.RunID, res.TotalMatched)
	if len(res.Attempts) > 0 {
		fmt.Println("| Status / Error | URL |")
		fmt.Println("|---|---|")
		for _, a := range res.Attempts {
			status := a.ErrorType
			if a.StatusCode != nil {
				status = fmt.Sprintf("HTTP %d", *a.StatusCode)
			}
			fmt.Printf("| %s | `%s` |\n", status, a.URL)
		}
		return
	}
	fmt.Println("| Severity | Category | Control | URL | Details |")
	fmt.Println("|---|---|---|---|---|")
	for _, iss := range res.Issues {
		fmt.Printf("| %s | %s | `%s` | `%s` | %s |\n", iss.Severity, iss.Category, iss.Code, iss.URL, iss.Details)
	}
}

// ────────────────────────────────────────────────────────────────
// analytics commands (GSC / GA4 / AI referral snapshot ingestion)
// ────────────────────────────────────────────────────────────────

func cmdAnalytics(args []string, globalFlags map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("analytics: expected subcommand (import, summary)")
	}
	fl, positional := parseFlags(args)
	sub := ""
	if len(positional) > 0 {
		sub = positional[0]
	}
	switch sub {
	case "import":
		return cmdAnalyticsImport(fl, globalFlags)
	case "summary":
		return cmdAnalyticsSummary(fl, globalFlags)
	default:
		return fmt.Errorf("analytics: unknown subcommand %q (try import, summary)", sub)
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

	db, _, err := openDB(globalFlags)
	if err != nil {
		return err
	}
	defer db.Close()

	site, err := lookupSiteByRef(db, siteRef)
	if err != nil {
		return err
	}
	snap.SiteID = site.ID

	saved, err := db.SaveAnalyticsSnapshot(snap)
	if err != nil {
		return fmt.Errorf("save analytics snapshot: %w", err)
	}
	fmt.Printf("Imported %s analytics snapshot #%d for %s (%s to %s)\n",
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
	summary := analytics.SummarizeLongitudinal(snaps)

	if format == "json" {
		b, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}

	if summary == nil || summary.Latest == nil {
		fmt.Printf("No analytics snapshots recorded for %s.\n", site.BaseDomain)
		return nil
	}
	m := summary.Latest.Metrics
	fmt.Printf("Analytics Longitudinal Summary — %s (%d snapshots)\n", site.BaseDomain, summary.SnapshotCount)
	fmt.Printf("  Latest Window:     %s to %s (%s)\n", summary.Latest.PeriodStart, summary.Latest.PeriodEnd, summary.Latest.Source)
	fmt.Printf("  GSC:               %d clicks | %d impressions | %d backlinks (%d domains)\n",
		m.Clicks, m.Impressions, m.ExternalBacklinks, m.ReferringDomains)
	fmt.Printf("  Web Analytics:     %d views | %d sessions | %d key events\n",
		m.Views, m.Sessions, m.KeyEvents)
	fmt.Printf("  AI/LLM Referrals:  %d sessions | %d key events (%.2f%% CVR)\n",
		m.AIReferralSessions, m.AIReferralKeyEvents, m.AIReferralConvRate*100.0)
	if summary.Deltas != nil {
		fmt.Printf("  vs Previous:       Clicks %+d | Views %+d | AI Sessions %+d\n",
			summary.Deltas.Clicks, summary.Deltas.Views, summary.Deltas.AIReferralSessions)
	}
	return nil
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
	wantDomain := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ref)), "www.")
	for _, p := range projects {
		sites, err := db.ListSites(p.ID)
		if err != nil {
			return nil, err
		}
		for _, s := range sites {
			if strings.TrimPrefix(strings.ToLower(s.BaseDomain), "www.") == wantDomain {
				return s, nil
			}
		}
	}
	return nil, fmt.Errorf("site %q not found", ref)
}

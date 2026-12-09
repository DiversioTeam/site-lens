package adapter

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// ReportLoadOptions configures how LoadReportData hydrates a run, optional
// comparison baseline, longitudinal trend history, and analytics snapshots.
type ReportLoadOptions struct {
	CompareRunID        *int64
	EvaluateInMemory    bool
	IncludeSiteHistory  bool
	IncludeAnalytics    bool
	GeneratedAtOverride string
}

// LoadReportData reads stored crawl facts from SQLite and builds a complete,
// storage-agnostic report.ReportData.
//
// When EvaluateInMemory is true (or when the run has no stored issues yet, e.g.
// in strict read-only mode against an older crawl DB), it runs the current
// deterministic IssueRuleEngine in memory without mutating the database.
func LoadReportData(db *storage.DB, runID int64, opts ReportLoadOptions) (report.ReportData, error) {
	if db == nil {
		return report.ReportData{}, fmt.Errorf("storage DB is required")
	}
	currentSnap, err := LoadRunSnapshot(db, runID, opts.EvaluateInMemory)
	if err != nil {
		return report.ReportData{}, err
	}

	buildOpts := report.BuildOptions{
		SchemaVersion: fmt.Sprintf("%d", storage.SchemaVersion),
		RuleVersion:   resolveReportRuleVersion(currentSnap.Issues, opts.EvaluateInMemory),
		GeneratedAt:   opts.GeneratedAtOverride,
	}

	var allSiteRuns []*storage.Run
	if opts.CompareRunID != nil || opts.IncludeSiteHistory {
		allSiteRuns, err = db.ListRuns(currentSnap.SiteID)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("list runs for site %d: %w", currentSnap.SiteID, err)
		}
	}

	// Resolve explicit compare run or automatic previous completed run.
	var baselineID int64
	if opts.CompareRunID != nil && *opts.CompareRunID > 0 {
		baselineID = *opts.CompareRunID
	} else if opts.IncludeSiteHistory {
		for _, r := range allSiteRuns {
			if r.ID != runID && r.State == string(seo.RunCompleted) && r.ID < runID {
				baselineID = r.ID
				break
			}
		}
	}
	if baselineID > 0 {
		baseSnap, err := LoadRunSnapshot(db, baselineID, opts.EvaluateInMemory)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("load baseline run %d: %w", baselineID, err)
		}
		buildOpts.BaselineRun = &baseSnap
	}

	if opts.IncludeSiteHistory && len(allSiteRuns) > 0 {
		history := make([]report.RunSnapshot, 0, len(allSiteRuns))
		for _, r := range allSiteRuns {
			if r.ID == runID {
				history = append(history, currentSnap)
				continue
			}
			if r.State != string(seo.RunCompleted) {
				continue
			}
			snap, err := LoadRunSnapshot(db, r.ID, opts.EvaluateInMemory)
			if err != nil {
				continue
			}
			history = append(history, snap)
		}
		buildOpts.HistoryRuns = history
	}

	if opts.IncludeAnalytics {
		snaps, err := db.ListAnalyticsSnapshots(currentSnap.SiteID)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("list analytics snapshots: %w", err)
		}
		buildOpts.Analytics = snaps
	}

	return report.Build(currentSnap, buildOpts), nil
}

// LoadRunSnapshot hydrates one run into report.RunSnapshot.
func LoadRunSnapshot(db *storage.DB, runID int64, evaluateInMemory bool) (report.RunSnapshot, error) {
	run, err := db.GetRun(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("get run %d: %w", runID, err)
	}
	if run == nil {
		return report.RunSnapshot{}, fmt.Errorf("run %d not found", runID)
	}
	site, err := db.GetSite(run.SiteID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("get site %d: %w", run.SiteID, err)
	}
	if site == nil {
		return report.RunSnapshot{}, fmt.Errorf("site %d not found", run.SiteID)
	}
	project, err := db.GetProject(site.ProjectID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("get project %d: %w", site.ProjectID, err)
	}
	projectSlug := site.BaseDomain
	projectName := site.BaseDomain
	if project != nil {
		projectSlug = project.Slug
		projectName = project.Name
	}

	pages, err := db.ListPages(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("list pages for run %d: %w", runID, err)
	}
	attempts, err := db.ListAttempts(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("list attempts for run %d: %w", runID, err)
	}
	links, err := db.ListLinks(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("list links for run %d: %w", runID, err)
	}
	siteAI, err := db.GetLatestSiteAIReadiness(site.ID, &runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("get site AI readiness: %w", err)
	}

	buildEngine := func() extract.IssueRuleEngine {
		engine := extract.NewIssueRuleEngine()
		if refYear := parseRunReferenceYear(run.CreatedAt); refYear > 0 {
			engine.ReferenceYear = refYear
		}
		return engine
	}

	var issues []seo.DetectedIssue
	if evaluateInMemory {
		inputs, err := issuePagesFromRunData(pages, links, attempts)
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("map run facts for in-memory issue evaluation: %w", err)
		}
		engine := buildEngine()
		issues = engine.AnalyzePages(inputs)
		if siteAI != nil {
			issues = append(issues, engine.EvaluateSiteAIReadiness(runID, *siteAI)...)
		}
	} else {
		issues, err = db.ListIssues(runID)
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("list issues for run %d: %w", runID, err)
		}
		if len(issues) == 0 && len(pages) > 0 {
			inputs, err := issuePagesFromRunData(pages, links, attempts)
			if err != nil {
				return report.RunSnapshot{}, fmt.Errorf("map run facts: %w", err)
			}
			engine := buildEngine()
			issues = engine.AnalyzePages(inputs)
			if siteAI != nil {
				issues = append(issues, engine.EvaluateSiteAIReadiness(runID, *siteAI)...)
			}
		}
	}

	pageFacts := make([]report.PageFact, 0, len(pages))
	for _, p := range pages {
		payloads, err := p.ExtractionPayloads()
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("decode payloads for %q: %w", p.NormalizedURL, err)
		}
		hasValidJSONLD := len(payloads.SchemaOrg) > 0
		invalidJSONLD := 0
		for _, rec := range payloads.JSONLD {
			if rec.Valid && strings.TrimSpace(rec.Raw) != "" {
				hasValidJSONLD = true
			} else if !rec.Valid {
				invalidJSONLD++
			}
		}
		pageFacts = append(pageFacts, report.PageFact{
			ID:                 p.ID,
			URL:                p.NormalizedURL,
			CanonicalURL:       p.CanonicalURL,
			StatusCode:         p.StatusCode,
			ContentType:        p.ContentType,
			Title:              p.Title,
			H1:                 p.H1,
			H1Count:            p.H1Count,
			WordCount:          p.WordCount,
			RobotsMeta:         p.RobotsMeta,
			HasValidJSONLD:     hasValidJSONLD,
			InvalidJSONLDCount: invalidJSONLD,
			InternalLinksCount: p.InternalLinksCount,
			ExternalLinksCount: p.ExternalLinksCount,
			Depth:              p.Depth,
			ResponseTimeMs:     p.ResponseTimeMs,
		})
	}

	attemptFacts := make([]report.AttemptFact, 0, len(attempts))
	for _, a := range attempts {
		var chain []string
		if strings.TrimSpace(a.RedirectChainJSON) != "" {
			_ = json.Unmarshal([]byte(a.RedirectChainJSON), &chain)
		}
		attemptFacts = append(attemptFacts, report.AttemptFact{
			URL:           a.NormalizedURL,
			StatusCode:    a.StatusCode,
			ErrorType:     a.ErrorType,
			ErrorMessage:  a.ErrorMessage,
			RedirectChain: chain,
		})
	}

	linkFacts := make([]report.LinkFact, 0, len(links))
	for _, l := range links {
		linkFacts = append(linkFacts, report.LinkFact{
			SourceURL:  l.SourceURL,
			TargetURL:  l.TargetURL,
			IsInternal: l.IsInternal,
			Placement:  l.Placement,
		})
	}

	snap := report.RunSnapshot{
		ProjectSlug:     projectSlug,
		ProjectName:     projectName,
		SiteID:          site.ID,
		BaseURL:         site.BaseURL,
		BaseDomain:      site.BaseDomain,
		RunID:           run.ID,
		State:           run.State,
		ConfigJSON:      run.ConfigJSON,
		CreatedAt:       run.CreatedAt,
		Discovered:      run.Discovered,
		Scheduled:       run.Scheduled,
		Attempted:       run.Attempted,
		SavedPagesCount: run.SavedPages,
		FailedAttempts:  run.FailedAttempts,
		DepthReached:    run.DepthReached,
		Pages:           pageFacts,
		Attempts:        attemptFacts,
		Links:           linkFacts,
		Issues:          issues,
		SiteAIReadiness: siteAI,
	}
	if run.StartedAt != nil {
		snap.StartedAt = *run.StartedAt
	}
	if run.CompletedAt != nil {
		snap.CompletedAt = *run.CompletedAt
	}
	return snap, nil
}

// resolveReportRuleVersion derives the provenance rule version that actually
// produced the findings shown in a report. When evaluateInMemory is true, the
// current engine ran directly; otherwise we inspect the distinct rule_version
// values stored on the loaded findings and label mixed sets explicitly.
func resolveReportRuleVersion(issues []seo.DetectedIssue, evaluateInMemory bool) string {
	if evaluateInMemory {
		return extract.DefaultIssueRuleVersion
	}
	seen := make(map[string]struct{}, 2)
	versions := make([]string, 0, 2)
	for _, iss := range issues {
		v := strings.TrimSpace(iss.RuleVersion)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		versions = append(versions, v)
	}
	if len(versions) == 0 {
		return extract.DefaultIssueRuleVersion
	}
	if len(versions) == 1 {
		return versions[0]
	}
	sort.Strings(versions)
	return "mixed (" + strings.Join(versions, ", ") + ")"
}

// QueryFilter filters stored findings or URL attempts for interactive Q&A and
// automation workflows (`site-lens query`).
type QueryFilter struct {
	RunID            int64
	IssueCode        string
	Category         string
	Severity         string
	URLContains      string
	StatusFilter     string // e.g. "404", "4xx", "5xx", "3xx"
	Limit            int
	EvaluateInMemory bool
}

// QueryResult is the structured payload returned by QueryRun.
type QueryResult struct {
	RunID        int64                `json:"run_id"`
	SiteDomain   string               `json:"site_domain"`
	TotalMatched int                  `json:"total_matched"`
	Issues       []seo.DetectedIssue  `json:"issues,omitempty"`
	Attempts     []report.AttemptFact `json:"attempts,omitempty"`
}

// QueryRun executes a fast, deterministic read-only query against a crawl run.
func QueryRun(db *storage.DB, filter QueryFilter) (QueryResult, error) {
	snap, err := LoadRunSnapshot(db, filter.RunID, filter.EvaluateInMemory)
	if err != nil {
		return QueryResult{}, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}

	res := QueryResult{
		RunID:      snap.RunID,
		SiteDomain: snap.BaseDomain,
	}
	urlSub := strings.ToLower(strings.TrimSpace(filter.URLContains))

	if strings.TrimSpace(filter.StatusFilter) != "" {
		sf := strings.ToLower(strings.TrimSpace(filter.StatusFilter))
		latest := make(map[string]report.AttemptFact, len(snap.Attempts))
		for _, a := range snap.Attempts {
			latest[a.URL] = a
		}
		var matched []report.AttemptFact
		for _, a := range latest {
			if urlSub != "" && !strings.Contains(strings.ToLower(a.URL), urlSub) {
				continue
			}
			if matchesStatusFilter(a, sf) {
				matched = append(matched, a)
			}
		}
		sort.Slice(matched, func(i, j int) bool { return matched[i].URL < matched[j].URL })
		res.TotalMatched = len(matched)
		if len(matched) > limit {
			matched = matched[:limit]
		}
		res.Attempts = matched
		return res, nil
	}

	code := strings.TrimSpace(filter.IssueCode)
	cat := strings.ToLower(strings.TrimSpace(filter.Category))
	sev := strings.ToLower(strings.TrimSpace(filter.Severity))
	var matched []seo.DetectedIssue
	for _, iss := range snap.Issues {
		if code != "" && iss.Code != code {
			continue
		}
		if cat != "" && strings.ToLower(string(iss.Category)) != cat {
			continue
		}
		if sev != "" && strings.ToLower(string(iss.Severity)) != sev {
			continue
		}
		if urlSub != "" && !strings.Contains(strings.ToLower(iss.URL), urlSub) {
			continue
		}
		matched = append(matched, iss)
	}
	res.TotalMatched = len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	res.Issues = matched
	return res, nil
}

func matchesStatusFilter(a report.AttemptFact, sf string) bool {
	if sf == "error" || sf == "broken" {
		return a.StatusCode == nil || *a.StatusCode >= 400
	}
	if a.StatusCode == nil {
		return sf == "network" || sf == "0"
	}
	code := *a.StatusCode
	switch sf {
	case "2xx":
		return code >= 200 && code < 300
	case "3xx":
		return code >= 300 && code < 400
	case "4xx":
		return code >= 400 && code < 500
	case "5xx":
		return code >= 500 && code < 600
	default:
		return fmt.Sprintf("%d", code) == sf
	}
}

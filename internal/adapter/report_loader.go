package adapter

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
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
// An explicit replay, or a run without either issues or evaluation metadata,
// uses the current deterministic evaluator without mutating the database.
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
		RuleVersion:   currentSnap.RuleVersion,
		GeneratedAt:   opts.GeneratedAtOverride,
	}

	var allSiteRuns []*storage.Run
	if opts.CompareRunID != nil || opts.IncludeSiteHistory {
		allSiteRuns, err = db.ReportRuns(currentSnap.SiteID)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("list runs for site %d: %w", currentSnap.SiteID, err)
		}
	}

	// Resolve explicit compare run or automatic previous completed run.
	var baselineID int64
	var candidates []int64
	explicit := opts.CompareRunID != nil && *opts.CompareRunID > 0
	if explicit {
		candidates = []int64{*opts.CompareRunID}
	} else if opts.IncludeSiteHistory {
		for _, r := range allSiteRuns {
			if r.State == string(seo.RunCompleted) && r.ID < runID {
				candidates = append(candidates, r.ID)
			}
		}
	}
	newer := map[int64]bool{} // Only a newer version can read these runs.
	for _, id := range candidates {
		baseSnap, err := LoadRunSnapshot(db, id, opts.EvaluateInMemory)
		if !explicit && errors.Is(err, storage.ErrUnknownField) {
			newer[id] = true
			continue
		}
		if err != nil {
			return report.ReportData{}, fmt.Errorf("load baseline run %d: %w", id, err)
		}
		baselineID, buildOpts.BaselineRun = id, &baseSnap
		break
	}

	var trend report.TrendBuilder
	if opts.IncludeSiteHistory && len(allSiteRuns) > 0 {
		sort.Slice(allSiteRuns, func(i, j int) bool {
			a, b := allSiteRuns[i], allSiteRuns[j]
			if a.CreatedAt != b.CreatedAt {
				return a.CreatedAt < b.CreatedAt
			}
			return a.ID < b.ID
		})
		for _, r := range allSiteRuns {
			switch {
			case r.ID == runID:
				trend.Add(currentSnap)
			case r.State != string(seo.RunCompleted) || newer[r.ID]:
				continue
			case r.ID == baselineID:
				trend.Add(*buildOpts.BaselineRun)
			default:
				snap, err := LoadRunSnapshot(db, r.ID, opts.EvaluateInMemory)
				if errors.Is(err, storage.ErrUnknownField) {
					newer[r.ID] = true
					continue
				}
				if err != nil {
					return report.ReportData{}, fmt.Errorf("load historical run %d: %w", r.ID, err)
				}
				trend.Add(snap)
			}
		}
	}

	if opts.IncludeAnalytics {
		snaps, err := db.ListAnalyticsSnapshots(currentSnap.SiteID)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("list analytics snapshots: %w", err)
		}
		for i := range snaps {
			for j := range snaps[i].TopPages {
				page := &snaps[i].TopPages[j]
				page.URL = normalize.RedactURL(page.URL)
			}
		}
		buildOpts.Analytics = snaps
	}

	// Build the graph only for the displayed run. Historical scores never
	// require a second pass over the earlier runs' anchor occurrences.
	data := report.Build(currentSnap, buildOpts)
	if len(trend.Points) > 0 {
		data.Trend = trend.Points
	}
	if len(newer) > 0 {
		data.Run.Notices = append(data.Run.Notices, fmt.Sprintf("The history leaves out runs of a newer version of Site Lens (%d). Update Site Lens to see them.", len(newer)))
	}
	if currentSnap.CapturedValidators {
		n, err := db.ValidatorCount(runID)
		if err != nil {
			return report.ReportData{}, err
		}
		data.Coverage.ValidatorsCaptured = &n
	}
	var settings seo.RuntimeConfig
	if currentSnap.ConfigJSON != "" && json.Unmarshal([]byte(currentSnap.ConfigJSON), &settings) != nil {
		return report.ReportData{}, fmt.Errorf("invalid run settings")
	}
	if settings.SiteProfile != nil {
		data.Profile, err = AuditProfile(currentSnap, settings.SiteProfile)
		if err != nil {
			return report.ReportData{}, fmt.Errorf("stored site profile: %w", err)
		}
	}
	data.Graph, err = AuditGraph(db, runID, currentSnap)
	if err != nil {
		return report.ReportData{}, fmt.Errorf("navigation graph: %w", err)
	}
	data.Overlap, err = AuditOverlap(db, runID, currentSnap)
	if err != nil {
		return report.ReportData{}, fmt.Errorf("content overlap: %w", err)
	}
	return data, nil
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
	siteAI, err := runPolicy(db, site.ID, runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("get site AI readiness: %w", err)
	}

	indexing, controls, err := indexDocuments(pages, attempts, run.CreatedAt)
	if err != nil {
		return report.RunSnapshot{}, err
	}
	// A partial evaluation before a pause can predate the current facts.
	if run.PausedAt != nil && run.State != string(seo.RunCompleted) {
		evaluateInMemory = true
	}
	var issues []seo.DetectedIssue
	var evaluations []storage.IssueEvaluation
	if !evaluateInMemory {
		issues, err = db.ListIssues(runID)
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("list issues for run %d: %w", runID, err)
		}
		evaluations, err = db.ListIssueEvaluations(runID)
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("list issue evaluations for run %d: %w", runID, err)
		}
	}
	// Before evaluation metadata existed, no findings could also mean
	// analysis never ran. Only those runs need a read-only fallback.
	ruleVersion := extract.DefaultIssueRuleVersion
	if evaluateInMemory || (len(issues) == 0 && len(evaluations) == 0) {
		asWritten, err := linksAsWritten(run.ConfigJSON)
		if err != nil {
			return report.RunSnapshot{}, err
		}
		inputs, err := issuePagesFromRunData(pages, links, attempts, controls, asWritten)
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("map run facts for in-memory issue evaluation: %w", err)
		}
		issues, err = evaluateRun(extract.NewIssueRuleEngine(), run, inputs, attempts, siteAI, extract.IssueAnalysisOptions{})
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("evaluate run %d: %w", runID, err)
		}
	} else {
		ruleVersion = resolveReportRuleVersion(issues, evaluations)
	}

	linkRules := linkRuleVersion(issues, evaluations, ruleVersion)

	coverage, err := db.RunCoverage(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("read run coverage: %w", err)
	}
	if coverage.NormalizationVersion == "" {
		coverage.NormalizationVersion = "url-v1"
		if cfg, err := storage.UnmarshalConfig(run.ConfigJSON); err == nil && cfg.NormalizationVersion != "" {
			coverage.NormalizationVersion = cfg.NormalizationVersion
		}
	}
	// Older read-only snapshots can contain unredacted URL examples.
	for i := range issues {
		issues[i].URL = normalize.RedactURL(issues[i].URL)
		issues[i].Details = normalize.Redact(issues[i].Details)
	}
	version, _ := strconv.Atoi(strings.TrimPrefix(ruleVersion, extractionIssueRuleVersionPrefix))
	legacyJSONLD := version > 0 && version < 19
	pageFacts := make([]report.PageFact, 0, len(pages))
	for _, p := range pages {
		payloads, err := p.ExtractionPayloads()
		if err != nil {
			return report.RunSnapshot{}, fmt.Errorf("decode payloads for %q: %w", p.NormalizedURL, err)
		}
		hasValidJSONLD, invalidJSONLD := extract.JSONLDStats(payloads.JSONLD, legacyJSONLD)
		meta := extract.RobotsMetaDirectives(p.RobotsMeta, payloads.MetaTags)
		control := controls[normalize.RedactURL(p.NormalizedURL)]
		header, observed := control.header, control.observed
		for i := range payloads.Images {
			payloads.Images[i].URL = normalize.RedactURL(payloads.Images[i].URL)
		}
		pageFacts = append(pageFacts, report.PageFact{
			AlternateCount: len(payloads.Hreflang) + len(control.alternates), JSONLDCount: len(payloads.JSONLD),
			ID:                  p.ID,
			URL:                 normalize.RedactURL(p.NormalizedURL),
			MetaDescription:     normalize.Redact(p.MetaDescription),
			TextHash:            p.TextHash,
			TextUnits:           extract.TextUnits(p.WordCount, p.MainText),
			Accessible:          payloads.Accessibility,
			Images:              payloads.Images,
			RefreshURL:          payloads.ContentSignals.RefreshURL,
			EmptyBody:           payloads.ContentSignals.EmptyBody,
			ScriptOnly:          payloads.ContentSignals.ScriptOnly,
			Media:               payloads.ContentSignals.Media,
			ContentWords:        payloads.ContentSignals.ContentWords,
			NormalizedTokenHash: payloads.ContentSignals.NormalizedTokenHash,
			CanonicalURL:        control.preferred,
			CanonicalCount:      len(control.canonicals),
			Lang:                p.Lang,
			StatusCode:          p.StatusCode,
			ContentType:         p.ContentType,
			Title:               normalize.Redact(p.Title),
			H1:                  normalize.Redact(p.H1),
			H1Count:             p.H1Count,
			WordCount:           p.WordCount,
			RobotsMeta:          p.RobotsMeta,
			DirectivesObserved:  observed,
			NoIndex:             meta.NoIndex != "" || header.NoIndex != "" || version >= 25 && control.expiredSource != "",
			NoSnippet:           meta.NoSnippet != "" || header.NoSnippet != "",
			HasValidJSONLD:      hasValidJSONLD,
			InvalidJSONLDCount:  invalidJSONLD,
			InternalLinksCount:  p.InternalLinksCount,
			ExternalLinksCount:  p.ExternalLinksCount,
			Depth:               p.Depth,
			ResponseTimeMs:      p.ResponseTimeMs,
		})
	}

	attemptFacts, err := mapAttempts(attempts)
	if err != nil {
		return report.RunSnapshot{}, err
	}
	var settings seo.RuntimeConfig
	if run.ConfigJSON != "" {
		if err := json.Unmarshal([]byte(run.ConfigJSON), &settings); err != nil {
			return report.RunSnapshot{}, fmt.Errorf("invalid saved run settings: %w", err)
		}
	}
	linkFacts := make([]report.LinkFact, 0, len(links))
	for _, l := range links {
		linkFacts = append(linkFacts, report.LinkFact{
			SourceURL:  normalize.RedactURL(l.SourceURL),
			AnchorText: normalize.Redact(l.AnchorText),
			TargetURL:  normalize.RedactURL(l.TargetURL),
			IsInternal: l.IsInternal,
			Placement:  l.Placement,
			AsWritten:  settings.CrawlExternal || oldRules(linkRules),
		})
	}

	discovery, err := db.RunDiscovery(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("read discovery inputs: %w", err)
	}
	policy, err := db.ProviderPolicy(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("read provider policy: %w", err)
	}
	locale, err := LocaleAudit(run.ConfigJSON, pages, attempts, indexing, discovery)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("locale audit: %w", err)
	}
	entities, err := AuditEntities(db, runID, pages, run.ConfigJSON)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("entity audit: %w", err)
	}
	renders, err := db.ListRenders(runID)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("load browser evidence: %w", err)
	}
	var axe []seo.AxeScan
	for _, observation := range renders {
		if observation.Axe != nil && observation.Status == "observed" {
			axe = append(axe, *observation.Axe)
		}
	}
	experience, err := LoadExperience(db, runID, axe...)
	if err != nil {
		return report.RunSnapshot{}, fmt.Errorf("load experience: %w", err)
	}
	// An earlier version may have saved a key that is hidden today.
	dispositions := make(map[string]string, len(coverage.Dispositions))
	for address, d := range coverage.Dispositions {
		dispositions[normalize.RedactURL(address)] = d
	}
	if coverage.Dispositions == nil {
		dispositions = nil
	}
	snap := report.RunSnapshot{
		CapturedValidators:   settings.CaptureValidators,
		Rendering:            report.RenderEvidence(settings.Render, renders),
		Experience:           experience,
		Locale:               locale,
		Entities:             entities,
		Discovery:            discovery,
		Indexing:             indexing,
		ProviderPolicy:       policy,
		CompletionReason:     seo.SummarizeCrawl(run.Scheduled, run.Attempted, run.SavedPages, coverage.CompletionReason, coverage.Dispositions).Reason,
		Dispositions:         dispositions,
		NormalizationVersion: coverage.NormalizationVersion,
		RuleVersion:          ruleVersion,
		LinkRules:            linkRules,
		ProjectSlug:          projectSlug,
		ProjectName:          projectName,
		SiteID:               site.ID,
		BaseURL:              normalize.RedactURL(site.BaseURL),
		BaseDomain:           site.BaseDomain,
		RunID:                run.ID,
		State:                run.State,
		ConfigJSON:           run.ConfigJSON,
		CreatedAt:            run.CreatedAt,
		Discovered:           run.Discovered,
		Scheduled:            run.Scheduled,
		Attempted:            run.Attempted,
		SavedPagesCount:      run.SavedPages,
		FailedAttempts:       run.FailedAttempts,
		DepthReached:         run.DepthReached,
		Pages:                pageFacts,
		Attempts:             attemptFacts,
		Links:                linkFacts,
		Issues:               issues,
		SiteAIReadiness:      siteAI,
	}
	if run.State == "paused" && siteAI == nil {
		if cp, err := db.LoadCheckpoint(runID); err == nil && cp != nil {
			seed, _ := normalize.Normalize(settings.SeedURL)
			access, err := PageAccessURLs(db, runID, seed)
			if err != nil {
				return report.RunSnapshot{}, err
			}
			snap.PausedAccess = crawl.PausedAccess(cp, cmp.Or(access.Start, settings.SeedURL), access.Pages, access.Via...)
		}
	}
	if run.StartedAt != nil {
		snap.StartedAt = *run.StartedAt
	}
	if run.CompletedAt != nil {
		snap.CompletedAt = *run.CompletedAt
	}
	return snap, nil
}

// linkRuleVersion gives the rules behind the verdicts about links. The check for
// broken links can run again without the others, and may then find nothing.
func linkRuleVersion(issues []seo.DetectedIssue, evaluations []storage.IssueEvaluation, all string) string {
	for _, e := range evaluations {
		if e.Links {
			return e.RuleVersion
		}
	}
	var versions []string
	for _, i := range issues {
		if i.Code == extract.IssueCodeBrokenInternalLink && !slices.Contains(versions, i.RuleVersion) {
			versions = append(versions, i.RuleVersion)
		}
	}
	return cmp.Or(strings.Join(versions, ", "), all)
}

// A scoped pass can contribute a rule version even if it left no finding.
// A full evaluation supersedes the family's older versions and scopes.
func resolveReportRuleVersion(issues []seo.DetectedIssue, evaluations []storage.IssueEvaluation) string {
	seen := make(map[string]bool)
	full := false
	for _, evaluation := range evaluations {
		full = full || evaluation.Full
		seen[evaluation.RuleVersion] = true
	}
	for _, issue := range issues {
		v := strings.TrimSpace(issue.RuleVersion)
		if v == "" {
			v = "unknown"
		}
		seen[v] = true
	}
	versions := make([]string, 0, len(seen))
	for v := range seen {
		versions = append(versions, v)
	}
	sort.Strings(versions)
	switch len(versions) {
	case 0:
		return "unknown"
	case 1:
		if len(evaluations) > 0 && !full {
			return "partial (" + versions[0] + ")"
		}
		return versions[0]
	default:
		return "mixed (" + strings.Join(versions, ", ") + ")"
	}
}

// QueryFilter filters stored findings or URL attempts for interactive Q&A and
// automation workflows (`site-lens query`).
type QueryFilter struct {
	ProjectOrigin    string
	LinkPlan         []byte
	Overlap          bool
	Graph            bool
	Destination      string
	Render           bool
	Locales          bool
	Entities         bool
	Policy           bool
	Inventory        bool
	Indexing         bool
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
	ProjectedGraph *report.GraphProjection     `json:"projected_graph,omitempty"`
	Simulation     *report.LinkSimulation      `json:"simulation,omitempty"`
	Overlap        *seo.OverlapAudit           `json:"overlap,omitempty"`
	Graph          *seo.GraphAudit             `json:"graph,omitempty"`
	GraphPath      *seo.GraphPath              `json:"graph_path,omitempty"`
	Rendering      *report.RenderAudit         `json:"rendering,omitempty"`
	Locale         *seo.LocaleAudit            `json:"locale,omitempty"`
	Entities       *seo.EntityAudit            `json:"entities,omitempty"`
	Policy         *seo.ProviderPolicySnapshot `json:"provider_policy,omitempty"`
	Inventory      *report.DiscoveryAudit      `json:"discovery,omitempty"`
	Indexing       []seo.IndexingDecision      `json:"indexing,omitempty"`
	RunID          int64                       `json:"run_id"`
	SiteDomain     string                      `json:"site_domain"`
	TotalMatched   int                         `json:"total_matched"`
	Issues         []seo.DetectedIssue         `json:"issues,omitempty"`
	Attempts       []report.AttemptFact        `json:"attempts,omitempty"`
}

// QueryRun executes a fast, deterministic read-only query against a crawl run.
func QueryRun(db *storage.DB, filter QueryFilter) (QueryResult, error) {
	views := 0
	for _, enabled := range []bool{filter.Overlap, filter.Graph, filter.Render, filter.Locales, filter.Entities, filter.Indexing, filter.Policy, filter.Inventory, filter.StatusFilter != "", filter.Severity != "" || filter.IssueCode != "" || filter.Category != ""} {
		if enabled {
			views++
		}
	}
	if views > 1 {
		return QueryResult{}, fmt.Errorf("choose one query view: overlap, graph, render, locales, entities, indexing, policy, inventory, status or issue filters")
	}
	if filter.ProjectOrigin != "" && (!filter.Graph || filter.LinkPlan != nil) {
		return QueryResult{}, fmt.Errorf("--project-origin requires --graph and cannot be combined with --simulate-links")
	}
	if filter.LinkPlan != nil && (!filter.Graph || filter.Destination != "" || filter.URLContains != "") {
		return QueryResult{}, fmt.Errorf("simulation requires a full graph")
	}
	if filter.Destination != "" && (!filter.Graph || filter.URLContains != "") {
		return QueryResult{}, fmt.Errorf("--to requires --graph without --url-contains")
	}
	if !filter.Overlap && !filter.Graph && !filter.Render && !filter.Locales && !filter.Entities && !filter.Indexing && !filter.Policy && !filter.Inventory {
		if result, handled, err := queryStored(db, filter); handled || err != nil {
			return result, err
		}
	}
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

	if filter.Overlap {
		overlap, err := AuditOverlap(db, filter.RunID, snap)
		if err != nil {
			return res, err
		}
		if overlap == nil {
			return res, fmt.Errorf("run %d has no document text for overlap analysis", filter.RunID)
		}
		res.Overlap, res.TotalMatched = report.FilterOverlap(overlap, urlSub, limit)
		return res, nil
	}
	if filter.Graph {
		graph, err := AuditGraph(db, filter.RunID, snap)
		if err != nil {
			return res, err
		}
		if graph == nil {
			return res, fmt.Errorf("run %d has no navigation graph", filter.RunID)
		}
		if filter.ProjectOrigin != "" {
			res.ProjectedGraph, res.TotalMatched, err = projectGraph(snap, graph, filter)
			return res, err
		}
		if filter.LinkPlan != nil {
			res.Simulation, err = SimulateLinks(snap, graph, filter.LinkPlan)
			if err != nil {
				return res, err
			}
			res.TotalMatched = res.Simulation.Improved
			return res, nil
		}
		if filter.Destination != "" {
			res.GraphPath, err = report.GraphPath(graph, filter.Destination)
			if err != nil {
				return res, err
			}
			if res.GraphPath.Destination != "" {
				res.TotalMatched = 1
			}
			return res, nil
		}
		res.Graph, res.TotalMatched = report.FilterGraph(graph, urlSub, limit)
		return res, nil
	}
	if filter.Render {
		if snap.Rendering == nil {
			return res, fmt.Errorf("run %d has no browser observations; use --render-plan on a new crawl", filter.RunID)
		}
		var rows []seo.RenderObservation
		for _, row := range snap.Rendering.Pages {
			if !strings.Contains(strings.ToLower(row.URL), urlSub) {
				continue
			}
			res.TotalMatched++
			if len(rows) < limit {
				rows = append(rows, row)
			}
		}
		res.Rendering = report.RenderEvidence(snap.Rendering.Plan, rows)
		return res, nil
	}
	if filter.Locales {
		if snap.Locale == nil {
			return res, fmt.Errorf("run %d has no locale evidence", filter.RunID)
		}
		v := *snap.Locale
		v.Rows = nil
		for _, row := range snap.Locale.Rows {
			if !strings.Contains(strings.ToLower(row.URL), urlSub) {
				continue
			}
			res.TotalMatched++
			if len(v.Rows) < limit {
				v.Rows = append(v.Rows, row)
			}
		}
		v.Recount()
		res.Locale = &v
		return res, nil
	}
	if filter.Entities {
		if snap.Entities == nil {
			return res, fmt.Errorf("run %d has no entity evidence", filter.RunID)
		}
		res.Entities, res.TotalMatched = report.FilterEntities(snap.Entities, urlSub, limit)
		return res, nil
	}
	if filter.Policy {
		if snap.ProviderPolicy == nil {
			return res, fmt.Errorf("run %d has no provider policy snapshot", filter.RunID)
		}
		snapshot := *snap.ProviderPolicy
		snapshot.Decisions = nil
		for _, r := range snap.ProviderPolicy.Decisions {
			if !strings.Contains(strings.ToLower(r.URL), urlSub) {
				continue
			}
			res.TotalMatched++
			if len(snapshot.Decisions) < limit {
				snapshot.Decisions = append(snapshot.Decisions, r)
			}
		}
		res.Policy = &snapshot
		return res, nil
	}
	if filter.Inventory {
		audit := report.AuditDiscovery(snap)
		if audit == nil {
			return res, fmt.Errorf("run %d has no discovery or canonical audit evidence", filter.RunID)
		}
		matches := make([]report.RouteCheck, 0, min(limit, len(audit.Rows)))
		for _, r := range audit.Rows {
			if !strings.Contains(strings.ToLower(r.URL), urlSub) {
				continue
			}
			res.TotalMatched++
			if len(matches) < limit {
				matches = append(matches, r)
			}
		}
		audit.Rows = matches
		res.Inventory = audit
		return res, nil
	}
	if filter.Indexing {
		for _, d := range snap.Indexing {
			if urlSub != "" && !strings.Contains(strings.ToLower(d.URL), urlSub) {
				continue
			}
			res.TotalMatched++
			if len(res.Indexing) < limit {
				res.Indexing = append(res.Indexing, d)
			}
		}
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

func mapAttempts(attempts []storage.URLAttempt) ([]report.AttemptFact, error) {
	var err error
	attemptFacts := make([]report.AttemptFact, 0, len(attempts))
	for _, a := range attempts {
		var chain []string
		if strings.TrimSpace(a.RedirectChainJSON) != "" {
			if err := json.Unmarshal([]byte(a.RedirectChainJSON), &chain); err != nil {
				return nil, fmt.Errorf("decode redirect chain: %w", err)
			}
			for i := range chain {
				chain[i] = normalize.RedactURL(chain[i])
			}
		}
		finalURL := normalize.RedactURL(a.FinalURL)
		if finalURL != "" {
			finalURL, err = normalize.Normalize(finalURL)
			if err != nil {
				return nil, fmt.Errorf("invalid final URL: %w", err)
			}
		}
		header, observed := terminalDirectives(a)
		attemptFacts = append(attemptFacts, report.AttemptFact{
			ContentType:        a.ContentType,
			DirectivesObserved: observed,
			NoIndex:            header.NoIndex != "",
			NoSnippet:          header.NoSnippet != "",
			FinalURL:           finalURL,
			Redirected:         a.RedirectStatus() != 0 || len(chain) > 0,
			Hops:               safeHops(a.Hops),
			URL:                normalize.RedactURL(a.NormalizedURL),
			StatusCode:         a.StatusCode,
			ErrorType:          a.ErrorType,
			ErrorMessage:       normalize.Redact(a.ErrorMessage),
			RedirectChain:      chain,
		})
	}

	return attemptFacts, nil
}

// safeHops hides keys that an earlier version saved with the answers.
func safeHops(hops []seo.ResponseHop) []seo.ResponseHop {
	hops = slices.Clone(hops)
	for i := range hops {
		h := &hops[i]
		h.RequestURL, h.Location, h.ResolvedURL = normalize.RedactURL(h.RequestURL), normalize.RedactURL(h.Location), normalize.RedactURL(h.ResolvedURL)
		h.Links = slices.Clone(h.Links)
		for j := range h.Links {
			h.Links[j] = normalize.Redact(h.Links[j])
		}
	}
	return hops
}

// A missing evaluation on an older run and a paused crawl both need
// the same read-only rule replay as a full report.
func queryStored(db *storage.DB, f QueryFilter) (QueryResult, bool, error) {
	var result QueryResult
	status := strings.ToLower(strings.TrimSpace(f.StatusFilter))
	if status == "" && f.EvaluateInMemory {
		return result, false, nil
	}
	run, err := db.GetRun(f.RunID)
	if err != nil {
		return result, false, err
	}
	if run == nil {
		return result, false, fmt.Errorf("run %d not found", f.RunID)
	}
	site, err := db.GetSite(run.SiteID)
	if err != nil {
		return result, false, err
	}
	if site == nil {
		return result, false, fmt.Errorf("site %d not found", run.SiteID)
	}
	result.RunID, result.SiteDomain = run.ID, site.BaseDomain
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	contains := strings.ToLower(strings.TrimSpace(f.URLContains))
	if status != "" {
		attempts, total, err := db.QueryAttempts(run.ID, status, contains, limit)
		if err != nil {
			return result, false, err
		}
		result.TotalMatched = total
		result.Attempts, err = mapAttempts(attempts)
		return result, true, err
	}
	if run.PausedAt != nil && run.State != string(seo.RunCompleted) {
		return result, false, nil
	}
	stored, err := db.HasIssues(run.ID)
	if err != nil {
		return result, false, err
	}
	if !stored {
		evals, err := db.ListIssueEvaluations(run.ID)
		if err != nil || len(evals) == 0 {
			return result, false, err
		}
		return result, true, nil
	}
	result.Issues, result.TotalMatched, err = db.QueryIssues(run.ID, strings.TrimSpace(f.IssueCode), strings.ToLower(strings.TrimSpace(f.Category)), strings.ToLower(strings.TrimSpace(f.Severity)), contains, limit)
	for i := range result.Issues {
		issue := &result.Issues[i]
		issue.URL = normalize.RedactURL(issue.URL)
		issue.Details = normalize.Redact(issue.Details)
	}
	return result, true, err
}

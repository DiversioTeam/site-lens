package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// IssueAnalysisResult summarizes one deterministic issue-rule run.
//
// The runner stores issues in SQLite, but callers still need a small typed
// summary for CLI output, admin UI status, and tests. Counts are derived from
// the issues generated before persistence, while IssuesInserted is the number
// of rows SQLite accepted after replacing the old rows for the same rule
// version.
type IssueAnalysisResult struct {
	Examples          []ElementEvidence
	RuleVersion       string
	SavedPagesScanned int
	IssuesFound       int
	IssuesInserted    int
	SeverityCounts    map[seo.IssueSeverity]int
	CategoryCounts    map[seo.IssueCategory]int
	CodeCounts        map[string]int
}

// IssueRunOptions scopes a deterministic issue refresh.
//
// Empty options mean "refresh the whole deterministic issue family." Supplying
// RuleCodes, PageURLs, or both means "rerun only this control/page evidence,"
// which is the SEO/GEO-control equivalent of retesting one failed GRC control
// after a user fixes it.
//
// PageURLs must be saved-page normalized URLs. The CLI normalizes --url before
// calling the runner; API/admin callers should do the same.
type IssueRunOptions struct {
	RuleCodes []string
	PageURLs  []string
}

func (o IssueRunOptions) hasScope() bool {
	return len(o.RuleCodes) > 0 || len(o.PageURLs) > 0
}

// IssueRunner maps stored saved-page facts into the deterministic issue-rule
// engine and writes the resulting report facts back to storage.
//
// It lives in adapter because it is boundary glue:
//
//	storage.SavedPage ──▶ extract.IssuePage ──▶ seo.DetectedIssue ──▶ storage
//
// Keeping this outside internal/crawl preserves the crawl boundary: crawling
// fetches and stores facts, but it does not import the concrete extractor or
// decide report issue semantics.
//
// extractionIssueRuleVersionPrefix marks the deterministic extraction issue
// family that should behave like "one current issue set per run" instead of
// "keep every historical version side by side".
//
// Why the runner needs a family prefix at all:
//
//	extraction-issues-v4 -> old rule set
//	extraction-issues-v5 -> current rule set
//
// Current CLI/admin/report workflows want the latest deterministic extraction
// findings for a run, not both versions mixed together. The storage layer still
// exposes the exact-version replace primitive, and the adapter opts into the
// stronger family-level behavior only for this known rule family.
const extractionIssueRuleVersionPrefix = "extraction-issues-v"

type ElementEvidence struct {
	URL, Code string
	Elements  []string
}

type IssueRunner struct {
	db     *storage.DB
	engine extract.IssueRuleEngine
}

// NewIssueRunner returns an issue runner with the default deterministic rule
// engine.
func NewIssueRunner(db *storage.DB) *IssueRunner {
	return NewIssueRunnerWithEngine(db, extract.NewIssueRuleEngine())
}

// NewIssueRunnerWithEngine returns an issue runner with a caller-supplied rule
// engine. Tests use this to set tiny thresholds or custom rule-version labels
// without changing production defaults.
func NewIssueRunnerWithEngine(db *storage.DB, engine extract.IssueRuleEngine) *IssueRunner {
	return &IssueRunner{db: db, engine: normalizeIssueEngine(engine)}
}

// Run refreshes deterministic issues for one crawl run.
//
// First principle: deterministic rule output is reproducible. Therefore Run
// replaces stored findings instead of appending new copies each time the same
// command is executed.
//
// The whole workflow is intentionally boring and visible:
//
//	List saved pages ─▶ map to rule inputs ─▶ run rules ─▶ replace stored issues
//
// There are two storage modes:
//
//	default rule set              -> replace one exact rule_version
//	extraction-issues-v* family   -> replace the whole family atomically
//
// That second mode exists because current deterministic extraction findings are
// operational output, not archival history. If the active family version bumps
// from one extraction-issues-v* version to the next, most callers want the run
// to show one current extraction issue set, not both versions at once.
//
// If any step fails, callers keep the crawl facts that already exist; only the
// issue refresh fails.
func (r *IssueRunner) Run(ctx context.Context, runID int64) (IssueAnalysisResult, error) {
	return r.RunWithOptions(ctx, runID, IssueRunOptions{})
}

// RunWithOptions refreshes deterministic issues for one crawl run with an
// optional control/page scope.
//
// Full run:
//
//	RunWithOptions(ctx, runID, IssueRunOptions{})
//	  -> replace the current extraction-issues-v* family
//
// Scoped rerun:
//
//	RunWithOptions(ctx, runID, IssueRunOptions{RuleCodes: []string{"missing_h1"}, PageURLs: []string{"https://example.com/a"}})
//	  -> evaluate stored facts, then replace only that rule/page evidence
func (r *IssueRunner) RunWithOptions(ctx context.Context, runID int64, options IssueRunOptions) (IssueAnalysisResult, error) {
	if r == nil || r.db == nil {
		return IssueAnalysisResult{}, fmt.Errorf("issue runner storage is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if runID <= 0 {
		return IssueAnalysisResult{}, fmt.Errorf("run id is required")
	}
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}

	options, err := normalizeIssueRunOptions(options)
	if err != nil {
		return IssueAnalysisResult{}, err
	}

	run, err := r.db.GetRun(runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("get run %d: %w", runID, err)
	}
	if run == nil {
		return IssueAnalysisResult{}, fmt.Errorf("run %d not found", runID)
	}
	siteAI, err := runPolicy(r.db, run.SiteID, runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("get site check for run %d: %w", runID, err)
	}
	pages, err := r.db.ListPages(runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("list saved pages for run %d: %w", runID, err)
	}
	links, err := r.db.ListLinks(runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("list links for run %d: %w", runID, err)
	}
	attempts, err := r.db.ListAttempts(runID)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("list attempts for run %d: %w", runID, err)
	}
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}
	_, controls, err := indexDocuments(pages, attempts, run.CreatedAt)
	if err != nil {
		return IssueAnalysisResult{}, err
	}
	asWritten, err := linksAsWritten(run.ConfigJSON)
	if err != nil {
		return IssueAnalysisResult{}, err
	}
	inputs, err := issuePagesFromRunData(pages, links, attempts, controls, asWritten)
	if err != nil {
		return IssueAnalysisResult{}, fmt.Errorf("map run facts to issue inputs for run %d: %w", runID, err)
	}
	if err := ensureScopedPageURLsExist(inputs, options.PageURLs); err != nil {
		return IssueAnalysisResult{}, err
	}
	issues, err := evaluateRun(r.engine, run, inputs, attempts, siteAI, extract.IssueAnalysisOptions{
		RuleCodes: options.RuleCodes,
		PageURLs:  options.PageURLs,
	})
	if err != nil {
		return IssueAnalysisResult{}, err
	}
	var identities []extract.PageIdentity
	byURL := make(map[string]*extract.IssuePage, len(inputs))
	for i := range inputs {
		p := &inputs[i]
		byURL[p.URL] = p
		if p.ContentSignals.RefreshURL == "" {
			identities = append(identities, p.Identity())
		}
	}
	counts := extract.CountIssues(issues, extract.PageKeys(identities))
	result := IssueAnalysisResult{RuleVersion: r.engine.RuleVersion, SavedPagesScanned: len(pages), IssuesFound: counts.Total, SeverityCounts: counts.Severity, CategoryCounts: counts.Category, CodeCounts: counts.Code}
	for _, issue := range issues {
		if p := byURL[issue.URL]; p != nil {
			if examples := p.ElementExamples(issue.Code); len(examples) > 0 {
				result.Examples = append(result.Examples, ElementEvidence{p.URL, issue.Code, examples})
			}
		}
	}
	select {
	case <-ctx.Done():
		return IssueAnalysisResult{}, ctx.Err()
	default:
	}

	inserted := 0
	if strings.HasPrefix(r.engine.RuleVersion, extractionIssueRuleVersionPrefix) {
		if options.hasScope() {
			inserted, err = r.db.ReplaceIssuesForRunVersionFamilyScope(runID, extractionIssueRuleVersionPrefix, r.engine.RuleVersion, storage.IssueReplacementScope{
				IssueCodes: options.RuleCodes,
				URLs:       options.PageURLs,
			}, issues)
		} else {
			inserted, err = r.db.ReplaceIssuesForRunVersionFamily(runID, extractionIssueRuleVersionPrefix, r.engine.RuleVersion, issues)
		}
		if err != nil {
			return IssueAnalysisResult{}, fmt.Errorf("replace issue family for run %d: %w", runID, err)
		}
	} else {
		if options.hasScope() {
			return IssueAnalysisResult{}, fmt.Errorf("scoped issue reruns require rule version prefix %q", extractionIssueRuleVersionPrefix)
		}
		inserted, err = r.db.ReplaceIssuesForRunVersion(runID, r.engine.RuleVersion, issues)
		if err != nil {
			return IssueAnalysisResult{}, fmt.Errorf("replace issues for run %d: %w", runID, err)
		}
	}
	result.IssuesInserted = inserted
	return result, nil
}

// runPolicy translates historical collection conventions at the adapter
// boundary. Keep the original database rows and stored issue versions intact.
func runPolicy(db *storage.DB, siteID, runID int64) (*seo.SiteAIReadiness, error) {
	siteAI, err := db.GetLatestSiteAIReadiness(siteID, &runID)
	if err != nil {
		return nil, err
	}
	if siteAI != nil {
		// Old snapshots classified ChatGPT-User as search and treated failed
		// robots fetches as permission. Interpret these fields consistently on all read paths.
		for i := range siteAI.Crawlers {
			c := &siteAI.Crawlers[i]
			if strings.EqualFold(c.UserAgent, "ChatGPT-User") {
				c.Role = seo.AICrawlerRoleUser
			}
			if c.Target == "" && siteAI.RobotsStatus != 404 && siteAI.RobotsStatus != 410 && (siteAI.RobotsStatus < 200 || siteAI.RobotsStatus >= 300) {
				c.Allowed = false
				c.Unknown = true
				c.Reason = "unavailable_legacy_policy"
			}
		}
	}
	return siteAI, nil
}

// Both a refresh and a read-only replay use the original run's reference
// year. Only the writer replaces persisted evidence.
func evaluateRun(engine extract.IssueRuleEngine, run *storage.Run, pages []extract.IssuePage, attempts []storage.URLAttempt, siteAI *seo.SiteAIReadiness, options extract.IssueAnalysisOptions) ([]seo.DetectedIssue, error) {
	if engine.ReferenceYear <= 0 {
		engine.ReferenceYear = parseRunReferenceYear(run.CreatedAt)
	}
	var cfg seo.RuntimeConfig
	if json.Unmarshal([]byte(run.ConfigJSON), &cfg) == nil && cfg.SeedURL != "" {
		moves := map[string]string{}
		for _, a := range attempts {
			if a.FinalURL != "" && a.FinalURL != a.NormalizedURL {
				moves[a.NormalizedURL], _ = normalize.Normalize(a.FinalURL)
			}
		}
		for _, p := range pages {
			if p.ContentSignals.RefreshURL != "" {
				moves[p.URL], _ = normalize.Normalize(p.ContentSignals.RefreshURL)
			}
		}
		options.StartURL = normalize.Destination(cfg.SeedURL, moves)
	}
	applyTemplateThresholds(pages, run.ConfigJSON)
	return engine.AnalyzeRun(run.ID, pages, siteAI, options)
}

// ensureScopedPageURLsExist protects scoped reruns from URL typos.
//
// Without this guard, a user could run:
//
//	site-lens crawl issues --run 1 --rule missing_h1 --url https://example.com/typo
//
// and accidentally delete old evidence for a URL that is not part of the run.
// A GRC-style retest should be explicit: only saved-page URLs can be retested.
func ensureScopedPageURLsExist(inputs []extract.IssuePage, pageURLs []string) error {
	if len(pageURLs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		seen[input.URL] = true
	}
	for _, pageURL := range pageURLs {
		if !seen[pageURL] {
			return fmt.Errorf("scoped issue rerun URL %q is not a saved page in this run", normalize.RedactURL(pageURL))
		}
	}
	return nil
}

// normalizeIssueRunOptions trims/dedupes requested controls and validates rule
// codes against the catalog before any storage replacement can happen.
func normalizeIssueRunOptions(options IssueRunOptions) (IssueRunOptions, error) {
	options.RuleCodes = normalizedStrings(options.RuleCodes)
	options.PageURLs = normalizedStrings(options.PageURLs)
	for _, code := range options.RuleCodes {
		if _, ok := extract.IssueRuleDefinition(code); !ok {
			return IssueRunOptions{}, fmt.Errorf("unknown issue rule %q", code)
		}
	}
	return options, nil
}

func normalizedStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// normalizeIssueEngine applies production defaults at the boundary. This lets
// tests pass partial engines while keeping persisted issue rows versioned and
// thresholded consistently.
//
// Boundary rule:
//
//	callers may omit knobs
//	adapter must persist a fully specified engine configuration
//
// That keeps the DB-facing behavior stable even when a test or CLI caller only
// sets the one field it cares about.
func parseRunReferenceYear(createdAt string) int {
	trimmed := strings.TrimSpace(createdAt)
	if len(trimmed) < 4 {
		return 0
	}
	year, err := strconv.Atoi(trimmed[:4])
	if err != nil || year < 2000 || year > 2100 {
		return 0
	}
	return year
}

func normalizeIssueEngine(engine extract.IssueRuleEngine) extract.IssueRuleEngine {
	engine.RuleVersion = strings.TrimSpace(engine.RuleVersion)
	if engine.RuleVersion == "" {
		engine.RuleVersion = extract.DefaultIssueRuleVersion
	}
	if engine.ThinContentWordThreshold <= 0 {
		engine.ThinContentWordThreshold = extract.DefaultThinContentWordThreshold
	}
	if engine.DuplicateContentMinWordCount <= 0 {
		engine.DuplicateContentMinWordCount = extract.DefaultDuplicateContentMinWordCount
	}
	return engine
}

// issuePagesFromRunData is the explicit storage-to-rules mapping.
//
// Keep this boring. If a rule needs a new stored fact, add it to IssuePage and
// map that field here instead of letting the rule engine import storage or read
// SQLite directly.
//
// Current examples:
//
//	stored scalar h1_count
//	        │ copy directly into rule input
//	        ▼
//	extract.IssuePage.H1Count
//	        │ checked by page-local rules
//	        ▼
//	multiple_h1
//
//	saved_pages.content_signals_json
//	        │ decode + validate at storage boundary
//	        ▼
//	storage.ExtractionPayloads.ContentSignals
//	        │ copy into rule input
//	        ▼
//	extract.IssuePage.ContentSignals
//	        │ grouped by IssueRuleEngine
//	        ▼
//	duplicate_content_normalized
//
//	saved_pages.images_json
//	        │ decode + validate at storage boundary
//	        ▼
//	storage.ExtractionPayloads.Images
//	        │ copy into rule input
//	        ▼
//	extract.IssuePage.Images
//	        │ checked by page-local rules
//	        ▼
//	missing_image_alt
//
//	saved_pages.lang / charset / viewport + og/tw payloads
//	        │ copy/decode at the adapter boundary
//	        ▼
//	extract.IssuePage metadata/social facts
//	        │ checked by page-local rules
//	        ▼
//	html_lang_missing / viewport_missing / charset_missing / og_* / twitter_card_missing
//
// Why this mapping lives here:
//
//	extractor/storage own how facts are captured and persisted
//	rule engine owns how facts are judged
//	adapter owns how stored facts become rule inputs
//
// That keeps the rule engine deterministic and SQLite-free.
//
// If stored JSON has drifted, this function returns an error before rules run.
// That is intentional: reports should not be produced from facts with an
// unknown shape.
func issuePagesFromRunData(pages []storage.SavedPage, links []storage.Link, attempts []storage.URLAttempt, controls map[string]pageControls, asWritten bool) ([]extract.IssuePage, error) {
	inputs := make([]extract.IssuePage, 0, len(pages))
	inputIndexByURL := make(map[string]int, len(pages))
	canonicalByURL := make(map[string]string, len(pages))
	for _, page := range pages {
		payloads, err := page.ExtractionPayloads()
		if err != nil {
			return nil, fmt.Errorf("decode extraction payloads for page %q: %w", page.NormalizedURL, err)
		}
		control := controls[normalize.RedactURL(page.NormalizedURL)]
		var markup *seo.EntityMarkup
		var locale *seo.LocaleEvidence
		if page.Indexing != nil {
			markup = page.Indexing.Markup
			locale = page.Indexing.Locale
		}
		inputs = append(inputs, extract.IssuePage{Markup: markup,
			Alternates: append(payloads.Hreflang, control.alternates...), Locale: locale,
			ID:              page.ID,
			RunID:           page.RunID,
			URL:             page.NormalizedURL,
			StatusCode:      page.StatusCode,
			ContentType:     page.ContentType,
			Title:           page.Title,
			MetaDescription: page.MetaDescription,
			H1:              page.H1,
			H1Count:         page.H1Count,
			H2:              page.H2,
			H3:              page.H3,
			CanonicalURL:    control.preferred,
			Canonicals:      control.canonicals,
			RobotsMeta:      page.RobotsMeta,
			MetaTags:        payloads.MetaTags,
			RobotsHeader:    control.header, ExpiredSource: control.expiredSource,
			WordCount:      page.WordCount,
			TextHash:       page.TextHash,
			MainText:       page.MainText,
			Lang:           page.Lang,
			Charset:        page.Charset,
			Viewport:       page.Viewport,
			OGTags:         payloads.OGTags,
			TwitterTags:    payloads.TwitterTags,
			JSONLD:         payloads.JSONLD,
			SchemaOrgCount: len(payloads.SchemaOrg),
			ContentSignals: payloads.ContentSignals,
			Accessibility:  payloads.Accessibility,
			Images:         payloads.Images,
		})
		inputIndexByURL[page.NormalizedURL] = len(inputs) - 1
	}

	attemptStateByURL := latestAttemptByURL(attempts)
	for i, p := range inputs {
		if key, err := normalize.Normalize(p.CanonicalURL); err == nil && key != "" {
			a := attemptStateByURL[key]
			inputs[i].CanonicalStatus = a.statusCode
			inputs[i].CanonicalError = a.errorType
			inputs[i].CanonicalRedirect = a.redirectStatus
			inputs[i].CanonicalMoved = a.moved
			inputs[i].CanonicalFinal = a.final
			if j, saved := inputIndexByURL[key]; saved && a.statusCode != nil && *a.statusCode == 200 && !a.moved && a.redirectStatus == 0 && (a.final == "" || a.final == key) && (a.errorType == "" || a.errorType == string(seo.AttemptSuccess)) {
				target := inputs[j]
				if next := target.ContentSignals.RefreshURL; next != "" {
					// The preferred page sends visitors on, like a redirect.
					inputs[i].CanonicalMoved = true
					inputs[i].CanonicalFinal, _ = normalize.Normalize(next)
					continue
				}
				self, _ := normalize.Normalize(target.CanonicalURL)
				if !target.ExcludedFromSearch() && target.StatusCode == 200 && (self == key || len(target.Canonicals) == 0 && target.CanonicalURL == "") {
					canonicalByURL[p.URL] = key
				}
			}
		}
	}

	for _, link := range links {
		sourceIdx, ok := inputIndexByURL[link.SourceURL]
		if !ok {
			continue
		}
		// An old HTTP link of an HTTPS page is read at its HTTPS address.
		read, internal := link.TargetURL, link.IsInternal
		if key := (report.LinkFact{SourceURL: link.SourceURL, TargetURL: read, IsInternal: internal, AsWritten: asWritten}).ReadURL(); key != "" {
			read, internal = key, true
		}
		state, preferred := attemptStateByURL[read], canonicalByURL[read]
		if read != link.TargetURL && preferred == read {
			preferred = "" // Only the scheme of the link is old.
		}
		inputs[sourceIdx].OutboundLinks = append(inputs[sourceIdx].OutboundLinks, extract.IssueLink{
			TargetURL:          link.TargetURL,
			ReadURL:            read,
			AnchorText:         link.AnchorText,
			Placement:          link.Placement,
			IsInternal:         internal,
			TargetStatusCode:   state.statusCode,
			RedirectStatus:     state.redirectStatus,
			TargetErrorType:    state.errorType,
			TargetFailed:       state.downgraded,
			CanonicalVerified:  preferred != "",
			TargetCanonicalURL: preferred,
		})
	}
	return inputs, nil
}

// linksAsWritten reports a crawl that also reads other sites. It asks for an
// old HTTP link as it is written.
func linksAsWritten(config string) (bool, error) {
	if config == "" {
		return false, nil
	}
	var settings seo.RuntimeConfig
	if err := json.Unmarshal([]byte(config), &settings); err != nil {
		return false, fmt.Errorf("invalid saved run settings: %w", err)
	}
	return settings.CrawlExternal, nil
}

// LinksAsWritten reports a run whose report leaves old HTTP links apart from
// their HTTPS address.
func LinksAsWritten(db *storage.DB, id int64) (bool, error) {
	run, err := db.GetRun(id)
	if err != nil {
		return false, err
	}
	written, err := linksAsWritten(run.ConfigJSON)
	if err != nil || written {
		return written, err
	}
	evaluations, err := db.ListIssueEvaluations(id)
	if err != nil {
		return false, err
	}
	// A large run has too many findings to load them for this.
	versions, err := db.IssueRuleVersions(id)
	if err != nil {
		return false, err
	}
	issues := make([]seo.DetectedIssue, len(versions))
	for i, v := range versions {
		issues[i].RuleVersion = v
	}
	return oldRules(resolveReportRuleVersion(issues, evaluations)), nil
}

type attemptTargetState struct {
	moved          bool
	final          string
	redirectStatus int
	statusCode     *int
	errorType      string
	downgraded     bool // forwards from HTTPS to HTTP on its own host
}

// latestAttemptByURL selects the final recorded attempt per normalized target
// URL in insertion order, keeping target-status hydration explicit and
// deterministic even when retries occur.
func latestAttemptByURL(attempts []storage.URLAttempt) map[string]attemptTargetState {
	attemptStateByURL := make(map[string]attemptTargetState, len(attempts))
	for _, attempt := range attempts {
		final, _ := normalize.Normalize(attempt.FinalURL)
		// Legacy attempts can have a chain but no individual hops or final URL.
		var chain []string
		if attempt.RedirectChainJSON != "" {
			_ = json.Unmarshal([]byte(attempt.RedirectChainJSON), &chain)
		}
		if final == "" && len(chain) > 0 {
			final, _ = normalize.Normalize(chain[len(chain)-1])
		}
		attemptStateByURL[attempt.NormalizedURL] = attemptTargetState{final: final, moved: len(chain) > 0,
			statusCode:     attempt.StatusCode,
			redirectStatus: attempt.RedirectStatus(),
			errorType:      attempt.ErrorType,
			downgraded:     attempt.ErrorType == string(seo.AttemptOutOfScope) && seo.Fails(seo.AttemptOutOfScope, 0, attempt.RawURL, attempt.Hops),
		}
	}
	for _, a := range attempts {
		if len(a.Hops) == 0 || a.FinalURL == "" || a.StatusCode == nil || *a.StatusCode < 200 || *a.StatusCode >= 300 || a.ErrorType != "" && a.ErrorType != string(seo.AttemptSuccess) {
			continue
		}
		key, err := normalize.Normalize(a.FinalURL)
		if _, direct := attemptStateByURL[key]; !direct && err == nil && a.Hops[len(a.Hops)-1].StatusCode == *a.StatusCode {
			attemptStateByURL[key] = attemptTargetState{statusCode: a.StatusCode}
		}
	}
	return attemptStateByURL
}

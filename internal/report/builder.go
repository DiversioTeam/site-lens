package report

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	maxIssueExamplesPerGroup = 10
	maxReferringPagesSample  = 5
	maxPriorityFixes         = 12
	maxDiffURLExamples       = 50
)

// Build produces a complete, deterministic ReportData from one RunSnapshot plus
// optional baseline run, historical trend runs, and analytics snapshots.
func Build(current RunSnapshot, opts BuildOptions) ReportData {
	generatedAt := strings.TrimSpace(opts.GeneratedAt)
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	ruleVersion := strings.TrimSpace(opts.RuleVersion)
	if ruleVersion == "" {
		ruleVersion = inferRuleVersion(current.Issues)
	}
	schemaVersion := strings.TrimSpace(opts.SchemaVersion)
	if schemaVersion == "" {
		schemaVersion = "3"
	}

	coverage, brokenURLs := buildCoverage(current)
	sevCounts, catCounts, codeCounts, groups := buildIssueGroups(current.Issues, coverage.SavedHTMLPages)
	health := computeHealthScores(coverage, groups)
	aiGEO := buildAIGEOSummary(current, coverage.SavedHTMLPages, codeCounts)
	a11y := buildAccessibilitySummary(codeCounts)
	priorityFixes := buildPriorityFixes(brokenURLs, groups, coverage.SavedHTMLPages)

	data := ReportData{
		Provenance: ReportProvenance{
			GeneratorVersion: GeneratorVersion,
			ScoreModel:       ScoreModel,
			RuleVersion:      ruleVersion,
			SchemaVersion:    schemaVersion,
			GeneratedAt:      generatedAt,
		},
		Project: ProjectSummary{
			Slug: current.ProjectSlug,
			Name: current.ProjectName,
		},
		Site: SiteSummary{
			ID:         current.SiteID,
			BaseURL:    current.BaseURL,
			BaseDomain: current.BaseDomain,
		},
		Run: RunSummary{
			ID:             current.RunID,
			State:          current.State,
			CreatedAt:      current.CreatedAt,
			StartedAt:      current.StartedAt,
			CompletedAt:    current.CompletedAt,
			Discovered:     current.Discovered,
			Scheduled:      current.Scheduled,
			Attempted:      current.Attempted,
			SavedPages:     current.SavedPagesCount,
			FailedAttempts: current.FailedAttempts,
			DepthReached:   current.DepthReached,
		},
		Health:         health,
		Coverage:       coverage,
		BrokenURLs:     brokenURLs,
		SeverityCounts: sevCounts,
		CategoryCounts: catCounts,
		IssueGroups:    groups,
		PriorityFixes:  priorityFixes,
		AIGEO:          aiGEO,
		Accessibility:  a11y,
	}

	if opts.BaselineRun != nil {
		diff := Compare(*opts.BaselineRun, current)
		data.Diff = &diff
	}
	if len(opts.HistoryRuns) > 0 {
		data.Trend = BuildTrend(opts.HistoryRuns)
	} else {
		data.Trend = BuildTrend([]RunSnapshot{current})
	}
	if len(opts.Analytics) > 0 {
		data.Analytics = analytics.SummarizeLongitudinal(opts.Analytics)
	}
	return data
}

// Compare computes deterministic coverage, score, URL, and issue deltas between
// a baseline run and a newer target run.
func Compare(base, target RunSnapshot) RunDiff {
	baseCov, baseBroken := buildCoverage(base)
	targetCov, targetBroken := buildCoverage(target)

	_, _, baseCodes, baseGroups := buildIssueGroups(base.Issues, baseCov.SavedHTMLPages)
	_, _, targetCodes, targetGroups := buildIssueGroups(target.Issues, targetCov.SavedHTMLPages)

	baseHealth := computeHealthScores(baseCov, baseGroups)
	targetHealth := computeHealthScores(targetCov, targetGroups)

	baseURLSet := make(map[string]bool, len(base.Pages))
	for _, p := range base.Pages {
		baseURLSet[p.URL] = true
	}
	targetURLSet := make(map[string]bool, len(target.Pages))
	for _, p := range target.Pages {
		targetURLSet[p.URL] = true
	}

	var addedURLs, removedURLs []string
	for u := range targetURLSet {
		if !baseURLSet[u] {
			addedURLs = append(addedURLs, u)
		}
	}
	for u := range baseURLSet {
		if !targetURLSet[u] {
			removedURLs = append(removedURLs, u)
		}
	}
	sort.Strings(addedURLs)
	sort.Strings(removedURLs)
	if len(addedURLs) > maxDiffURLExamples {
		addedURLs = addedURLs[:maxDiffURLExamples]
	}
	if len(removedURLs) > maxDiffURLExamples {
		removedURLs = removedURLs[:maxDiffURLExamples]
	}

	baseBrokenSet := make(map[string]bool, len(baseBroken))
	for _, b := range baseBroken {
		baseBrokenSet[b.URL] = true
	}
	targetBrokenSet := make(map[string]bool, len(targetBroken))
	for _, b := range targetBroken {
		targetBrokenSet[b.URL] = true
	}
	var newlyBroken, fixedBroken []string
	for u := range targetBrokenSet {
		if !baseBrokenSet[u] {
			newlyBroken = append(newlyBroken, u)
		}
	}
	for u := range baseBrokenSet {
		if !targetBrokenSet[u] {
			fixedBroken = append(fixedBroken, u)
		}
	}
	sort.Strings(newlyBroken)
	sort.Strings(fixedBroken)

	allCodes := make(map[string]bool)
	for code := range baseCodes {
		allCodes[code] = true
	}
	for code := range targetCodes {
		allCodes[code] = true
	}
	var codeDeltas []IssueCodeDelta
	for code := range allCodes {
		bc := baseCodes[code]
		tc := targetCodes[code]
		if bc == tc {
			continue
		}
		def, _ := extract.IssueRuleDefinition(code)
		title := def.Title
		if title == "" {
			title = code
		}
		cat := def.Category
		if cat == "" {
			cat = seo.IssueCategoryTechnical
		}
		codeDeltas = append(codeDeltas, IssueCodeDelta{
			Code:        code,
			Title:       title,
			Category:    cat,
			BaseCount:   bc,
			TargetCount: tc,
			Delta:       tc - bc,
		})
	}
	sort.Slice(codeDeltas, func(i, j int) bool {
		absI := int(math.Abs(float64(codeDeltas[i].Delta)))
		absJ := int(math.Abs(float64(codeDeltas[j].Delta)))
		if absI != absJ {
			return absI > absJ
		}
		return codeDeltas[i].Code < codeDeltas[j].Code
	})

	return RunDiff{
		BaseRunID:         base.RunID,
		BaseCreatedAt:     base.CreatedAt,
		TargetRunID:       target.RunID,
		TargetCreatedAt:   target.CreatedAt,
		SavedPagesDelta:   len(target.Pages) - len(base.Pages),
		BrokenURLsDelta:   len(targetBroken) - len(baseBroken),
		TotalIssuesDelta:  len(target.Issues) - len(base.Issues),
		OverallScoreDelta: targetHealth.Overall - baseHealth.Overall,
		SEOScoreDelta:     targetHealth.SEO - baseHealth.SEO,
		A11yScoreDelta:    targetHealth.Accessibility - baseHealth.Accessibility,
		AIGEOScoreDelta:   targetHealth.AIGEO - baseHealth.AIGEO,
		AddedURLs:         addedURLs,
		RemovedURLs:       removedURLs,
		NewlyBrokenURLs:   newlyBroken,
		FixedBrokenURLs:   fixedBroken,
		IssueCodeDeltas:   codeDeltas,
	}
}

// BuildTrend computes a chronological series of longitudinal health points
// across multiple runs of the same site.
func BuildTrend(runs []RunSnapshot) []TrendPoint {
	ordered := make([]RunSnapshot, len(runs))
	copy(ordered, runs)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].CreatedAt != ordered[j].CreatedAt {
			return ordered[i].CreatedAt < ordered[j].CreatedAt
		}
		return ordered[i].RunID < ordered[j].RunID
	})

	points := make([]TrendPoint, 0, len(ordered))
	for _, run := range ordered {
		cov, _ := buildCoverage(run)
		_, _, codeCounts, groups := buildIssueGroups(run.Issues, cov.SavedHTMLPages)
		health := computeHealthScores(cov, groups)
		aiGEO := buildAIGEOSummary(run, cov.SavedHTMLPages, codeCounts)

		dateLabel := run.CreatedAt
		if len(dateLabel) >= 10 {
			dateLabel = dateLabel[:10]
		}
		points = append(points, TrendPoint{
			RunID:         run.RunID,
			Date:          dateLabel,
			State:         run.State,
			SavedPages:    cov.SavedHTMLPages,
			BrokenURLs:    cov.BrokenURLCount,
			TotalIssues:   len(run.Issues),
			Health:        health,
			JSONLDPercent: aiGEO.StructuredDataCoverage,
		})
	}
	return points
}

func buildCoverage(run RunSnapshot) (CoverageSummary, []BrokenURLEntry) {
	buckets := map[string]int{
		"2xx":           0,
		"3xx":           0,
		"4xx":           0,
		"5xx":           0,
		"network_error": 0,
		"robots_denied": 0,
	}

	// Deduplicate attempts by normalized URL (latest attempt wins).
	latestAttempt := make(map[string]AttemptFact, len(run.Attempts))
	for _, a := range run.Attempts {
		latestAttempt[a.URL] = a
	}

	referrers := make(map[string][]string)
	seenRef := make(map[string]map[string]bool)
	for _, l := range run.Links {
		if !l.IsInternal {
			continue
		}
		if seenRef[l.TargetURL] == nil {
			seenRef[l.TargetURL] = make(map[string]bool)
		}
		if !seenRef[l.TargetURL][l.SourceURL] {
			seenRef[l.TargetURL][l.SourceURL] = true
			referrers[l.TargetURL] = append(referrers[l.TargetURL], l.SourceURL)
		}
	}

	var broken []BrokenURLEntry
	redirectCount := 0
	for _, a := range latestAttempt {
		switch {
		case a.ErrorType == string(seo.AttemptRobotsDenied):
			buckets["robots_denied"]++
		case a.StatusCode == nil:
			buckets["network_error"]++
			broken = append(broken, makeBrokenEntry(a, referrers[a.URL]))
		case *a.StatusCode >= 200 && *a.StatusCode < 300:
			buckets["2xx"]++
		case *a.StatusCode >= 300 && *a.StatusCode < 400:
			buckets["3xx"]++
			redirectCount++
		case *a.StatusCode >= 400 && *a.StatusCode < 500:
			buckets["4xx"]++
			broken = append(broken, makeBrokenEntry(a, referrers[a.URL]))
		case *a.StatusCode >= 500:
			buckets["5xx"]++
			broken = append(broken, makeBrokenEntry(a, referrers[a.URL]))
		}
	}

	sort.Slice(broken, func(i, j int) bool {
		if broken[i].ReferringCount != broken[j].ReferringCount {
			return broken[i].ReferringCount > broken[j].ReferringCount
		}
		return broken[i].URL < broken[j].URL
	})

	htmlCount := 0
	noindexCount := 0
	nonCanonicalCount := 0
	var wordCounts []int
	totalRespMs := 0
	respSamples := 0

	for _, p := range run.Pages {
		if isHTMLContentType(p.ContentType) && p.StatusCode >= 200 && p.StatusCode < 300 {
			htmlCount++
			if p.WordCount > 0 {
				wordCounts = append(wordCounts, p.WordCount)
			}
			lowerRobots := strings.ToLower(p.RobotsMeta)
			if strings.Contains(lowerRobots, "noindex") || strings.Contains(lowerRobots, "none") {
				noindexCount++
			}
			if p.CanonicalURL != "" && !strings.EqualFold(strings.TrimRight(p.CanonicalURL, "/"), strings.TrimRight(p.URL, "/")) {
				nonCanonicalCount++
			}
		}
		if p.ResponseTimeMs > 0 {
			totalRespMs += p.ResponseTimeMs
			respSamples++
		}
	}

	medianWords := 0
	if len(wordCounts) > 0 {
		sort.Ints(wordCounts)
		medianWords = wordCounts[len(wordCounts)/2]
	}
	avgRespMs := 0
	if respSamples > 0 {
		avgRespMs = totalRespMs / respSamples
	}

	return CoverageSummary{
		SavedHTMLPages:    htmlCount,
		StatusBuckets:     buckets,
		BrokenURLCount:    len(broken),
		RedirectURLCount:  redirectCount,
		NoindexPages:      noindexCount,
		NonCanonicalPages: nonCanonicalCount,
		MedianWordCount:   medianWords,
		AvgResponseTimeMs: avgRespMs,
	}, broken
}

func makeBrokenEntry(a AttemptFact, refs []string) BrokenURLEntry {
	sortedRefs := append([]string(nil), refs...)
	sort.Strings(sortedRefs)
	sample := sortedRefs
	if len(sample) > maxReferringPagesSample {
		sample = sample[:maxReferringPagesSample]
	}
	return BrokenURLEntry{
		URL:            a.URL,
		StatusCode:     a.StatusCode,
		ErrorType:      a.ErrorType,
		ErrorMessage:   a.ErrorMessage,
		ReferringCount: len(sortedRefs),
		ReferringPages: sample,
	}
}

func buildIssueGroups(issues []seo.DetectedIssue, htmlPages int) (
	map[seo.IssueSeverity]int,
	map[seo.IssueCategory]int,
	map[string]int,
	[]IssueGroupSummary,
) {
	sevCounts := map[seo.IssueSeverity]int{
		seo.IssueError:   0,
		seo.IssueWarning: 0,
		seo.IssueInfo:    0,
	}
	catCounts := make(map[seo.IssueCategory]int)
	codeCounts := make(map[string]int)
	grouped := make(map[string]*IssueGroupSummary)

	for _, iss := range issues {
		sevCounts[iss.Severity]++
		catCounts[iss.Category]++
		codeCounts[iss.Code]++

		g := grouped[iss.Code]
		if g == nil {
			def, ok := extract.IssueRuleDefinition(iss.Code)
			title := iss.Title
			if ok && def.Title != "" {
				title = def.Title
			}
			g = &IssueGroupSummary{
				Code:           iss.Code,
				Title:          title,
				Severity:       iss.Severity,
				Category:       iss.Category,
				Summary:        def.Summary,
				WhyItMatters:   def.WhyItMatters,
				HowToFix:       def.HowToFix,
				EvidenceFields: def.EvidenceFields,
			}
			grouped[iss.Code] = g
		}
		g.Count++
		if len(g.Examples) < maxIssueExamplesPerGroup {
			g.Examples = append(g.Examples, IssueExample{
				URL:     iss.URL,
				Details: iss.Details,
			})
		}
	}

	out := make([]IssueGroupSummary, 0, len(grouped))
	for _, g := range grouped {
		if htmlPages > 0 {
			g.AffectedPct = round1(math.Min(100.0, float64(g.Count)*100.0/float64(htmlPages)))
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		wi := severityRank(out[i].Severity)
		wj := severityRank(out[j].Severity)
		if wi != wj {
			return wi > wj
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Code < out[j].Code
	})
	return sevCounts, catCounts, codeCounts, out
}

// computeHealthScores computes transparent, bounded 0-100 deterministic scores
// normalized by page count so sites of different sizes remain comparable across
// runs throughout the year.
func computeHealthScores(cov CoverageSummary, groups []IssueGroupSummary) HealthScores {
	denom := float64(cov.SavedHTMLPages)
	if denom < 1 {
		denom = 1
	}

	penalties := map[string]float64{
		"seo":       0,
		"technical": 0,
		"a11y":      0,
		"ai_geo":    0,
	}

	for _, g := range groups {
		rate := math.Min(1.0, float64(g.Count)/denom)
		weight := 18.0
		switch g.Severity {
		case seo.IssueError:
			weight = 35.0
		case seo.IssueWarning:
			weight = 18.0
		case seo.IssueInfo:
			weight = 7.0
		}
		penalty := rate * weight

		switch g.Category {
		case seo.IssueCategorySEO, seo.IssueCategoryContent, seo.IssueCategorySocial:
			penalties["seo"] += penalty
		case seo.IssueCategoryTechnical, seo.IssueCategoryMobile, seo.IssueCategoryPerformance:
			penalties["technical"] += penalty
		case seo.IssueCategoryAccessibility:
			penalties["a11y"] += penalty
		case seo.IssueCategoryAIGEO:
			penalties["ai_geo"] += penalty
		}
	}

	// Factor confirmed broken URLs directly into Technical & SEO health.
	if cov.BrokenURLCount > 0 {
		brokenRate := math.Min(1.0, float64(cov.BrokenURLCount)/denom)
		penalties["technical"] += math.Min(40.0, brokenRate*120.0+float64(minInt(cov.BrokenURLCount, 10))*1.5)
		penalties["seo"] += math.Min(25.0, brokenRate*80.0)
	}

	seoScore := clampScore(100.0 - penalties["seo"])
	techScore := clampScore(100.0 - penalties["technical"])
	a11yScore := clampScore(100.0 - penalties["a11y"])
	aiGeoScore := clampScore(100.0 - penalties["ai_geo"])
	overall := clampScore(0.35*float64(seoScore) + 0.25*float64(techScore) + 0.20*float64(a11yScore) + 0.20*float64(aiGeoScore))

	return HealthScores{
		Overall:       overall,
		SEO:           seoScore,
		Technical:     techScore,
		Accessibility: a11yScore,
		AIGEO:         aiGeoScore,
	}
}

func buildAIGEOSummary(run RunSnapshot, htmlPages int, codeCounts map[string]int) AIGEOSummary {
	validJSONLD := 0
	for _, p := range run.Pages {
		if isHTMLContentType(p.ContentType) && p.StatusCode >= 200 && p.StatusCode < 300 && p.HasValidJSONLD {
			validJSONLD++
		}
	}
	pct := 0.0
	if htmlPages > 0 {
		pct = round1(float64(validJSONLD) * 100.0 / float64(htmlPages))
	}
	return AIGEOSummary{
		PagesWithValidJSONLD:    validJSONLD,
		StructuredDataCoverage:  pct,
		MissingStructuredData:   codeCounts[extract.IssueCodeStructuredDataMissing],
		InvalidJSONLDPages:      codeCounts[extract.IssueCodeJSONLDInvalid],
		RawMarkupPollutionPages: codeCounts[extract.IssueCodeRawMarkupPollution],
		WeakAnswerReadiness:     codeCounts[extract.IssueCodeAnswerReadinessWeak],
		SiteCheck:               run.SiteAIReadiness,
	}
}

func buildAccessibilitySummary(codeCounts map[string]int) AccessibilitySummary {
	return AccessibilitySummary{
		MissingH1:             codeCounts[extract.IssueCodeMissingH1],
		MultipleH1:            codeCounts[extract.IssueCodeMultipleH1],
		MissingHTMLLang:       codeCounts[extract.IssueCodeHTMLLangMissing],
		MissingImageAlt:       codeCounts[extract.IssueCodeMissingImageAlt],
		EmptyAnchorText:       codeCounts[extract.IssueCodeEmptyAnchorText],
		UnlabelledLinks:       codeCounts[extract.IssueCodeUnlabelledLink],
		MissingMainLandmark:   codeCounts[extract.IssueCodeMainLandmarkMissing],
		MultipleMainLandmarks: codeCounts[extract.IssueCodeMultipleMainLandmarks],
		HeadingLevelSkips:     codeCounts[extract.IssueCodeHeadingLevelSkip],
	}
}

func buildPriorityFixes(broken []BrokenURLEntry, groups []IssueGroupSummary, htmlPages int) []PriorityFix {
	fixes := make([]PriorityFix, 0, maxPriorityFixes)

	if len(broken) > 0 {
		samples := make([]string, 0, 5)
		for i := 0; i < len(broken) && i < 5; i++ {
			samples = append(samples, broken[i].URL)
		}
		pct := 0.0
		if htmlPages > 0 {
			pct = round1(math.Min(100.0, float64(len(broken))*100.0/float64(htmlPages)))
		}
		fixes = append(fixes, PriorityFix{
			Priority:     "P0",
			Code:         "broken_urls",
			Title:        fmt.Sprintf("Fix %d broken URLs (4xx/5xx or fetch errors)", len(broken)),
			Category:     seo.IssueCategoryTechnical,
			Severity:     seo.IssueError,
			Affected:     len(broken),
			AffectedPct:  pct,
			WhyItMatters: "Broken URLs drop user journeys, leak backlink and crawl equity, and prevent search and AI engines from citing affected destinations.",
			HowToFix: []string{
				"Restore valid pages or implement clean 301 redirects to the closest canonical replacement.",
				"Update internal links on referring pages so they point directly to live 200 URLs.",
			},
			SampleURLs: samples,
		})
	}

	for _, g := range groups {
		if len(fixes) >= maxPriorityFixes {
			break
		}
		priority := "P2"
		switch {
		case g.Severity == seo.IssueError:
			priority = "P0"
		case g.Code == extract.IssueCodeBrokenInternalLink ||
			g.Code == extract.IssueCodeRawMarkupPollution ||
			g.Code == extract.IssueCodeAISearchCrawlerBlocked ||
			(g.Severity == seo.IssueWarning && g.AffectedPct >= 20):
			priority = "P0"
		case g.Severity == seo.IssueWarning:
			priority = "P1"
		}
		samples := make([]string, 0, 5)
		for i := 0; i < len(g.Examples) && i < 5; i++ {
			samples = append(samples, g.Examples[i].URL)
		}
		fixes = append(fixes, PriorityFix{
			Priority:     priority,
			Code:         g.Code,
			Title:        g.Title,
			Category:     g.Category,
			Severity:     g.Severity,
			Affected:     g.Count,
			AffectedPct:  g.AffectedPct,
			WhyItMatters: g.WhyItMatters,
			HowToFix:     g.HowToFix,
			SampleURLs:   samples,
		})
	}

	sort.SliceStable(fixes, func(i, j int) bool {
		pi := priorityRank(fixes[i].Priority)
		pj := priorityRank(fixes[j].Priority)
		if pi != pj {
			return pi > pj
		}
		return fixes[i].Affected > fixes[j].Affected
	})
	if len(fixes) > maxPriorityFixes {
		fixes = fixes[:maxPriorityFixes]
	}
	return fixes
}

func inferRuleVersion(issues []seo.DetectedIssue) string {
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

func isHTMLContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if idx := strings.Index(ct, ";"); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	return ct == "text/html" || ct == "application/xhtml+xml"
}

func severityRank(s seo.IssueSeverity) int {
	switch s {
	case seo.IssueError:
		return 3
	case seo.IssueWarning:
		return 2
	default:
		return 1
	}
}

func priorityRank(p string) int {
	switch p {
	case "P0":
		return 3
	case "P1":
		return 2
	default:
		return 1
	}
}

func clampScore(v float64) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return int(math.Round(v))
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

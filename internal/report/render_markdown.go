package report

import (
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// RenderMarkdown produces a concise, chat- and issue-tracker-friendly Markdown
// summary (suitable for Slack, GitHub, email digests, or AI agent responses).
func RenderMarkdown(data ReportData) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# Site Lens Audit Report — %s\n\n", data.Site.BaseDomain)
	fmt.Fprintf(&b, "- **Project:** %s (`%s`)\n", data.Project.Name, data.Project.Slug)
	fmt.Fprintf(&b, "- **Run:** `#%d` (%s) | Created: `%s`\n", data.Run.ID, data.Run.State, data.Run.CreatedAt)
	words := "words " + uncountedWords(data.Coverage)
	if n := data.Coverage.MedianWordCount; n != nil {
		words = fmt.Sprintf("median %d words/page", *n)
		if skipped := data.Coverage.UncountedPages; skipped > 0 {
			words += fmt.Sprintf(", words not counted on %d pages", skipped)
		}
	}
	fmt.Fprintf(&b, "- **Coverage:** %d HTML pages saved (%d attempted, %d broken URLs, %s)\n",
		data.Coverage.SavedHTMLPages, data.Run.Attempted, data.Coverage.BrokenURLCount, words)
	if n := data.Coverage.UnreadOmitted; n > 0 {
		fmt.Fprintf(&b, "- **Unread addresses:** %d left out of the report. See the database for the full list.\n", n)
	}
	fmt.Fprintf(&b, "- **Rule Engine:** `%s` | **Score Model:** `%s`\n\n",
		data.Provenance.RuleVersion, data.Provenance.ScoreModel)

	for _, note := range data.Run.Notices {
		fmt.Fprintln(&b, note+"\n")
	}
	if data.Run.CompletionReason != "" {
		fmt.Fprintf(&b, "Crawl stopped with reason %s. %d waiting. %d requests had an observed outcome. %d URLs redirected.\n\n", data.Run.CompletionReason, data.Run.Waiting, data.Coverage.ObservedURLs, data.Coverage.RedirectURLCount)
	}
	fmt.Fprintf(&b, "HTML restrictions · %d noindex, %d nosnippet. Header evidence for %d of %d saved pages.\n\n",
		data.Coverage.NoindexPages, data.Coverage.NoSnippetPages, data.Coverage.HTMLWithHeaderEvidence, data.Coverage.Content())
	if data.Coverage.ValidatorsCaptured != nil {
		fmt.Fprintf(&b, "Stored validators · %d.\n\n", *data.Coverage.ValidatorsCaptured)
	}
	if data.Coverage.ConditionalRequests > 0 {
		fmt.Fprintf(&b, "Conditional requests · %d attempts · %d representations reused after HTTP 304 · %d full retries requested. Status totals describe effective responses.\n\n", data.Coverage.ConditionalRequests, data.Coverage.RevalidatedPages, data.Coverage.ValidationRetries)
	}
	if data.Coverage.NonHTMLWithHeaderEvidence > 0 {
		fmt.Fprintf(&b, "Non-HTML restrictions · %d noindex, %d nosnippet across %d resources with header evidence.\n\n",
			data.Coverage.NoindexNonHTML, data.Coverage.NoSnippetNonHTML, data.Coverage.NonHTMLWithHeaderEvidence)
	}
	b.WriteString("## Deterministic Health Scores (0–100)\n\n")
	if data.Health.UnavailableReason != "" {
		fmt.Fprintf(&b, "Site scores unavailable. %s.\n\n", data.Health.UnavailableReason)
		if data.SampleHealth.Overall != nil {
			fmt.Fprintln(&b, data.SampleScoreText())
			b.WriteString("\n")
		}
	}
	health, column := data.Health, "Score"
	if data.Health.UnavailableReason != "" && data.SampleHealth.Overall != nil {
		health, column = data.SampleHealth, "Sample score"
	}
	b.WriteString("| Dimension | " + column + " |")
	if data.Diff != nil {
		b.WriteString(" Delta vs Run #" + fmt.Sprintf("%d", data.Diff.BaseRunID) + " |")
	}
	b.WriteString("\n|---|---:|")
	if data.Diff != nil {
		b.WriteString("---:|")
	}
	b.WriteString("\n")

	writeScoreRow(&b, "Overall", health.Overall, health.Causes["overall"], data.Diff != nil, func() *int { return data.Diff.OverallScoreDelta })
	writeScoreRow(&b, "SEO", health.SEO, health.Causes["seo"], data.Diff != nil, func() *int { return data.Diff.SEOScoreDelta })
	writeScoreRow(&b, "Technical", health.Technical, health.Causes["technical"], data.Diff != nil, func() *int { return data.Diff.TechnicalScoreDelta })
	writeScoreRow(&b, "Accessibility", health.Accessibility, health.Causes["accessibility"], data.Diff != nil, func() *int { return data.Diff.A11yScoreDelta })
	writeScoreRow(&b, "AI / GEO Readiness", health.AIGEO, health.Causes["ai_geo"], data.Diff != nil, func() *int { return data.Diff.AIGEOScoreDelta })
	b.WriteString("\n")

	fmt.Fprintln(&b, data.Accessibility.Scope)
	b.WriteString("\n")
	if data.Diff != nil {
		b.WriteString(RenderDiffMarkdown(*data.Diff))
		b.WriteString("\n")
	}

	b.WriteString(DiscoveryMarkdown(data.Discovery))
	b.WriteString("## Top Priority Fixes\n\n" + priorityGuide + "\n\n")
	if len(data.PriorityFixes) == 0 && data.Coverage.SavedHTMLPages == 0 {
		b.WriteString("No pages to check. Review the crawl and try again.\n\n")
	} else if len(data.PriorityFixes) == 0 {
		b.WriteString("No deterministic issues detected in this run.\n\n")
	} else {
		b.WriteString("| Priority | Control | Category | Affected | Share |\n")
		b.WriteString("|---|---|---|---:|---:|\n")
		for _, fix := range data.PriorityFixes {
			if fix.Code == "meta_refresh_redirect" || fix.Code == "meta_refresh_loop" {
				fmt.Fprintf(&b, "| **%s** | %s (`%s`) | %s | %d | — |\n", fix.Priority, fix.Title, fix.Code, fix.Category, fix.Affected)
				continue
			}
			denominator := data.Coverage.ObservedURLs
			for _, group := range data.IssueGroups {
				if group.Code == fix.Code {
					denominator = group.EligibleCount
					break
				}
			}
			fmt.Fprintf(&b, "| **%s** | %s (`%s`) | %s | %d of %d | %.1f%% |\n",
				fix.Priority, fix.Title, fix.Code, fix.Category, fix.Affected, denominator, fix.AffectedPct)
		}
		b.WriteString("\n")
	}

	counts := data.Coverage.DispositionCounts
	deferred, incomplete := counts["rate_limited"]+counts["robots_unavailable"], counts["incomplete_body"]+counts["file_too_large"]
	if deferred+incomplete > 0 {
		fmt.Fprintf(&b, "%d deferred, %d incomplete. Inspect responses with `site-lens query --run %d --status all` and the same `--db` as for this report.\n\n", deferred, incomplete, data.Run.ID)
	}
	b.WriteString("## Broken URLs & Fetch Failures\n\n")
	if len(data.BrokenURLs) == 0 && data.Coverage.SavedHTMLPages == 0 {
		b.WriteString("No pages to check. Review the saved attempts.\n\n")
	} else if len(data.BrokenURLs) == 0 {
		b.WriteString("No confirmed broken URLs.\n\n")
	} else {
		b.WriteString("| URL | Status / Error | Referring Internal Pages |\n")
		b.WriteString("|---|---|---:|\n")
		limit := len(data.BrokenURLs)
		if limit > 15 {
			limit = 15
		}
		for _, entry := range data.BrokenURLs[:limit] {
			status := statusLabel(entry.StatusCode, entry.ErrorType)
			fmt.Fprintf(&b, "| `%s` | %s | %d |\n", entry.URL, status, entry.ReferringCount)
		}
		if len(data.BrokenURLs) > limit {
			fmt.Fprintf(&b, "\n_Showing top %d of %d broken URLs._\n", limit, len(data.BrokenURLs))
		}
		b.WriteString("\n")
	}
	if n := len(data.ClosedURLs); n > 0 {
		fmt.Fprintf(&b, "Sign-in or access refused: %d. Not counted as broken. Check in a private window whether visitors should see these pages.\n\n", n)
		for _, entry := range data.ClosedURLs[:min(n, 15)] {
			fmt.Fprintf(&b, "- `%s` (%s)\n", entry.URL, statusLabel(entry.StatusCode, entry.ErrorType))
		}
		if n > 15 {
			fmt.Fprintf(&b, "\n_Showing 15 of %d._\n", n)
		}
		b.WriteString("\n")
	}
	if note := oldAddressNote(data.Run); note != "" {
		b.WriteString(note + "\n\n")
	}

	b.WriteString("## AI / GEO Readiness Snapshot\n\n")
	if data.Coverage.Content() == 0 {
		b.WriteString("- Typed JSON-LD coverage unavailable. No eligible HTML pages.\n")
	} else {
		fmt.Fprintf(&b, "- Typed JSON-LD coverage · %d / %d HTML pages (%.1f%%)\n",
			data.AIGEO.PagesWithValidJSONLD, data.Coverage.Content(), data.AIGEO.StructuredDataCoverage)
	}
	fmt.Fprintf(&b, "- **Invalid JSON-LD Pages:** %d\n", data.AIGEO.InvalidJSONLDPages)
	fmt.Fprintf(&b, "- **Unrendered Shortcode / Encoded Markup Pollution:** %d pages\n", data.AIGEO.RawMarkupPollutionPages)
	fmt.Fprintf(&b, "- **Weak Answer-Engine Structure (no H2/H3 & no JSON-LD):** %d pages\n", data.AIGEO.WeakAnswerReadiness)
	if data.AIGEO.SiteCheck != nil {
		sc := data.AIGEO.SiteCheck
		for _, note := range sc.DocumentNotes() {
			fmt.Fprintf(&b, "- %s\n", note)
		}
		if sc.LLMSTxtStatus == 0 {
			b.WriteString("- /llms.txt status unavailable.\n")
		} else if sc.LLMSTxtBytes == 0 {
			fmt.Fprintf(&b, "- **/llms.txt:** HTTP %d at `%s`\n", sc.LLMSTxtStatus, sc.LLMSTxtURL)
		} else {
			fmt.Fprintf(&b, "- **/llms.txt:** HTTP %d (%d bytes) at `%s`\n", sc.LLMSTxtStatus, sc.LLMSTxtBytes, sc.LLMSTxtURL)
		}
		for _, c := range sc.Crawlers {
			if c.Pages > 0 {
				fmt.Fprintf(&b, "- **%s** (%s) %s\n", c.UserAgent, c.Role, c.AccessSummary())
				continue
			}
			fmt.Fprintf(&b, "- **%s** (%s) %s on `%s`\n", c.UserAgent, c.Role, c.AccessSummary(), crawlerPath(c))
		}
	}
	b.WriteString("\n")

	if data.ProviderPolicy != nil {
		b.WriteString(ProviderPolicyMarkdown(data.ProviderPolicy))
	}
	if len(data.Indexing) > 0 {
		b.WriteString(IndexingMarkdown(data.Indexing))
	}
	if data.Locale != nil {
		b.WriteString(LocaleMarkdown(data.Locale))
	}
	if data.Overlap != nil {
		b.WriteString(OverlapMarkdown(data.Overlap))
	}
	if data.Profile != nil {
		b.WriteString(ProfileMarkdown(data.Profile))
	}
	if data.Graph != nil {
		b.WriteString(GraphMarkdown(data.Graph))
	}
	if data.Entities != nil {
		b.WriteString(EntitiesMarkdown(data.Entities))
	}
	if data.Rendering != nil {
		b.WriteString(ParityMarkdown(data.Rendering))
	}
	if data.Experience != nil {
		b.WriteString(ExperienceMarkdown(data.Experience))
	}
	b.WriteString("## Accessibility Snapshot\n\n")
	if n := data.Accessibility.UnnamedButtons; n != nil {
		fmt.Fprintf(&b, "- **%d** unnamed buttons on all pages\n", *n)
	}
	if n := data.Accessibility.UnlabelledFields; n != nil {
		fmt.Fprintf(&b, "- **%d** fields without a label on all pages\n", *n)
	}
	fmt.Fprintf(&b, "The numbers below count pages.\n\n- Missing `<h1>`: **%d** | Multiple `<h1>`: **%d** | Missing `<html lang>`: **%d**\n",
		data.Accessibility.MissingH1, data.Accessibility.MultipleH1, data.Accessibility.MissingHTMLLang)
	fmt.Fprintf(&b, "- With images missing `alt`: **%d** | With empty anchor text: **%d** | With unlabelled links: **%d**\n",
		data.Accessibility.MissingImageAlt, data.Accessibility.EmptyAnchorText, data.Accessibility.UnlabelledLinks)
	fmt.Fprintf(&b, "- Missing `<main>`: **%d** | Multiple `<main>`: **%d** | Heading skips: **%d**\n\n",
		data.Accessibility.MissingMainLandmark, data.Accessibility.MultipleMainLandmarks, data.Accessibility.HeadingLevelSkips)

	if len(data.Trend) > 1 {
		b.WriteString("## Longitudinal Crawl Trend\n\n")
		b.WriteString("| Date | Run | Pages | Broken | Issues | Overall | SEO | A11y | AI/GEO |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		broken := false
		for _, pt := range data.Trend {
			run := fmt.Sprintf("#%d", pt.RunID)
			if pt.BreakReason != "" {
				run += " ¹"
				broken = true
			}
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %s | %s | %s | %s |\n",
				pt.Date, run, pt.SavedPages, pt.BrokenURLs, pt.TotalIssues,
				FormatScore(pt.Health.Overall), FormatScore(pt.Health.SEO), FormatScore(pt.Health.Accessibility), FormatScore(pt.Health.AIGEO))
		}
		b.WriteString("\n")
		if broken {
			b.WriteString("¹ Not comparable with the row before. The rules, settings or version of the crawl changed.\n\n")
		}
	}

	if data.Analytics != nil && data.Analytics.Latest != nil {
		latest := data.Analytics.Latest
		b.WriteString("## Search, Web & AI Referral Analytics\n\n")
		fmt.Fprintf(&b, "- **Window:** `%s` to `%s` (source: `%s`, %d snapshots recorded)\n",
			latest.PeriodStart, latest.PeriodEnd, latest.Source, data.Analytics.SnapshotCount)
		for _, line := range data.Analytics.Lines() {
			fmt.Fprintf(&b, "- **%s:** %s\n", line.Name, line.Text)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Issues by Severity & Category\n\n")
	fmt.Fprintf(&b, "- **Severity:** Error %d | Warning %d | Info %d\n",
		data.SeverityCounts[seo.IssueError], data.SeverityCounts[seo.IssueWarning], data.SeverityCounts[seo.IssueInfo])
	var catParts []string
	for _, cat := range []seo.IssueCategory{
		seo.IssueCategorySEO,
		seo.IssueCategoryAIGEO,
		seo.IssueCategoryAccessibility,
		seo.IssueCategoryContent,
		seo.IssueCategoryTechnical,
		seo.IssueCategoryMobile,
		seo.IssueCategorySocial,
		seo.IssueCategoryPerformance,
	} {
		if c := data.CategoryCounts[cat]; c > 0 {
			catParts = append(catParts, fmt.Sprintf("%s: %d", cat, c))
		}
	}
	if len(catParts) > 0 {
		fmt.Fprintf(&b, "- **Category:** %s\n", strings.Join(catParts, " | "))
	}

	return b.String()
}

// RenderDiffMarkdown renders a concise run-over-run comparison block.
func RenderDiffMarkdown(diff RunDiff) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Run Comparison (Run #%d -> Run #%d)\n\n", diff.BaseRunID, diff.TargetRunID)
	if diff.IncompatibleReason != "" {
		fmt.Fprintf(&b, "Comparison unavailable. %s.\n", diff.IncompatibleReason)
		return b.String()
	}
	if diff.DiscoveryNote != "" {
		fmt.Fprintln(&b, diff.DiscoveryNote+"\n")
	}
	if totals := diff.Totals; totals != nil {
		fmt.Fprintf(&b, "- Pages %d → %d (change %s) · Issues %d → %d (change %s)\n", totals.BasePages, totals.TargetPages, signedDelta(diff.SavedPagesDelta), totals.BaseIssues, totals.TargetIssues, signedDelta(diff.TotalIssuesDelta))
	} else {
		fmt.Fprintf(&b, "- Changes in totals · Pages %s · Issues %s\n", signedDelta(diff.SavedPagesDelta), signedDelta(diff.TotalIssuesDelta))
	}
	if c := diff.FindingCounts; len(c) > 0 {
		fmt.Fprintf(&b, "- New %d · Fixed %d · Still there %d · Not looked at again %d · Excluded from search %d\n", c["introduced"], c["fixed"], c["still_failing"], c["unobserved"], c["excluded_from_search"])
		if c["first_seen"]+c["moved"]+c["withdrawn"] > 0 {
			fmt.Fprintf(&b, "- First seen without an earlier check %d · Moved %d · Withdrawn %d\n", c["first_seen"], c["moved"], c["withdrawn"])
		}
		if diff.CountsTargets() {
			b.WriteString("- Issue totals group findings. Changes count individual links and other affected items separately.\n")
		}
	}
	fmt.Fprintf(&b, "\n- Change in broken addresses %s\n", signedDelta(diff.BrokenURLsDelta))
	if diff.ScoreUnavailableReason != "" {
		what := "Score changes unavailable"
		if diff.TechnicalScoreDelta != nil || diff.A11yScoreDelta != nil {
			what = "Some score changes unavailable"
		}
		fmt.Fprintf(&b, "- %s. %s.\n", what, diff.ScoreUnavailableReason)
	}
	if diff.ScoreUnavailableReason == "" || diff.TechnicalScoreDelta != nil || diff.A11yScoreDelta != nil {
		fmt.Fprintf(&b, "- **Score changes** · Overall %s | SEO %s | Technical %s | Accessibility %s | AI/GEO %s\n",
			scoreDelta(diff.OverallScoreDelta), scoreDelta(diff.SEOScoreDelta), scoreDelta(diff.TechnicalScoreDelta),
			scoreDelta(diff.A11yScoreDelta), scoreDelta(diff.AIGEOScoreDelta))
	}
	u := diff.URLCounts
	fmt.Fprintf(&b, "- **URL coverage** · %d shared HTML addresses, %d added, %d removed, %d moved, %d withdrawn, %d unobserved\n",
		diff.ComparablePages, u.Added, u.Removed, u.Moved, u.Withdrawn, u.Unobserved)
	fmt.Fprintf(&b, "- **Broken URLs** · %d newly broken, %d first seen broken, %d still broken, %d fixed, %d unobserved\n",
		u.NewlyBroken, u.FirstSeenBroken, u.StillBroken, u.FixedBroken, u.UnobservedBroken)
	if u.NowClosed > 0 {
		fmt.Fprintf(&b, "- **Now ask for a sign-in or refuse the crawl** · %d: %s\n", u.NowClosed, strings.Join(diff.NowClosedURLs[:min(3, len(diff.NowClosedURLs))], ", "))
	}
	if len(diff.IssueCodeDeltas) > 0 {
		b.WriteString("\n| Check | Before | After | Change |\n|---|---:|---:|---:|\n")
		limit := len(diff.IssueCodeDeltas)
		if limit > 10 {
			limit = 10
		}
		for _, d := range diff.IssueCodeDeltas[:limit] {
			fmt.Fprintf(&b, "| %s (`%s`) | %d | %d | %s |\n", d.Title, d.Code, d.BaseCount, d.TargetCount, signedDelta(d.Delta))
		}
		if rest := diff.IssueCodeDeltas[limit:]; len(rest) > 0 {
			before, after := 0, 0
			for _, d := range rest {
				before += d.BaseCount
				after += d.TargetCount
			}
			noun := "checks"
			if len(rest) == 1 {
				noun = "check"
			}
			fmt.Fprintf(&b, "| and %d more %s | %d | %d | %s |\n", len(rest), noun, before, after, signedDelta(after-before))
		}
	}
	return b.String()
}

// FormatScore renders unavailable scores without conflating them with zero.
func FormatScore(score *int) string {
	if score == nil {
		return "N/A"
	}
	return fmt.Sprint(*score)
}

func scoreDelta(v *int) string {
	if v == nil {
		return "N/A"
	}
	return signedDelta(*v)
}

func writeScoreRow(b *strings.Builder, label string, score *int, causes []string, showDelta bool, deltaFn func() *int) {
	if len(causes) > 0 {
		label += "<br>" + strings.Join(causes, " ")
	}
	fmt.Fprintf(b, "| %s | **%s** |", label, FormatScore(score))
	if showDelta {
		fmt.Fprintf(b, " %s |", scoreDelta(deltaFn()))
	}
	b.WriteString("\n")
}

func crawlerPath(c seo.AICrawlerPolicy) string {
	if c.Target == "" {
		return "/"
	}
	return c.Target
}

func signedDelta(v int) string {
	if v > 0 {
		return fmt.Sprintf("+%d", v)
	}
	return fmt.Sprintf("%d", v)
}

func statusLabel(code *int, errType string) string {
	if code != nil {
		if seo.AttemptStatus(errType).IsRedirectFailure() {
			return fmt.Sprintf("HTTP %d (%s)", *code, errType)
		}
		return fmt.Sprintf("HTTP %d", *code)
	}
	if errType != "" {
		return errType
	}
	return "unknown"
}

// SampleScoreText labels the scope of a score outside the HTML report.
func (data ReportData) SampleScoreText() string {
	noun := "pages"
	if data.Coverage.PageCount() == 1 {
		noun = "page"
	}
	return fmt.Sprintf("Sample score for the %d %s read is %s/100.", data.Coverage.PageCount(), noun, FormatScore(data.SampleHealth.Overall))
}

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
	fmt.Fprintf(&b, "- **Coverage:** %d HTML pages saved (%d attempted, %d broken URLs, median %d words/page)\n",
		data.Coverage.SavedHTMLPages, data.Run.Attempted, data.Coverage.BrokenURLCount, data.Coverage.MedianWordCount)
	fmt.Fprintf(&b, "- **Rule Engine:** `%s` | **Score Model:** `%s`\n\n",
		data.Provenance.RuleVersion, data.Provenance.ScoreModel)

	b.WriteString("## Deterministic Health Scores (0–100)\n\n")
	b.WriteString("| Dimension | Score |")
	if data.Diff != nil {
		b.WriteString(" Delta vs Run #" + fmt.Sprintf("%d", data.Diff.BaseRunID) + " |")
	}
	b.WriteString("\n|---|---:|")
	if data.Diff != nil {
		b.WriteString("---:|")
	}
	b.WriteString("\n")

	writeScoreRow(&b, "Overall", data.Health.Overall, data.Diff != nil, func() int { return data.Diff.OverallScoreDelta })
	writeScoreRow(&b, "SEO", data.Health.SEO, data.Diff != nil, func() int { return data.Diff.SEOScoreDelta })
	writeScoreRow(&b, "Technical", data.Health.Technical, false, nil)
	writeScoreRow(&b, "Accessibility", data.Health.Accessibility, data.Diff != nil, func() int { return data.Diff.A11yScoreDelta })
	writeScoreRow(&b, "AI / GEO Readiness", data.Health.AIGEO, data.Diff != nil, func() int { return data.Diff.AIGEOScoreDelta })
	b.WriteString("\n")

	if data.Diff != nil {
		b.WriteString(RenderDiffMarkdown(*data.Diff))
		b.WriteString("\n")
	}

	b.WriteString("## Top Priority Fixes\n\n")
	if len(data.PriorityFixes) == 0 {
		b.WriteString("No deterministic issues detected in this run.\n\n")
	} else {
		b.WriteString("| Priority | Control | Category | Affected | Share |\n")
		b.WriteString("|---|---|---|---:|---:|\n")
		for _, fix := range data.PriorityFixes {
			fmt.Fprintf(&b, "| **%s** | %s (`%s`) | %s | %d | %.1f%% |\n",
				fix.Priority, fix.Title, fix.Code, fix.Category, fix.Affected, fix.AffectedPct)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Broken URLs & Fetch Failures\n\n")
	if len(data.BrokenURLs) == 0 {
		b.WriteString("No 4xx/5xx or network-failed URLs recorded.\n\n")
	} else {
		b.WriteString("| URL | Status / Error | Referring Internal Pages |\n")
		b.WriteString("|---|---|---:|\n")
		limit := len(data.BrokenURLs)
		if limit > 15 {
			limit = 15
		}
		for _, entry := range data.BrokenURLs[:limit] {
			status := entry.ErrorType
			if entry.StatusCode != nil {
				status = fmt.Sprintf("HTTP %d", *entry.StatusCode)
			}
			fmt.Fprintf(&b, "| `%s` | %s | %d |\n", entry.URL, status, entry.ReferringCount)
		}
		if len(data.BrokenURLs) > limit {
			fmt.Fprintf(&b, "\n_Showing top %d of %d broken URLs._\n", limit, len(data.BrokenURLs))
		}
		b.WriteString("\n")
	}

	b.WriteString("## AI / GEO Readiness Snapshot\n\n")
	fmt.Fprintf(&b, "- **Valid JSON-LD Coverage:** %d / %d HTML pages (%.1f%%)\n",
		data.AIGEO.PagesWithValidJSONLD, data.Coverage.SavedHTMLPages, data.AIGEO.StructuredDataCoverage)
	fmt.Fprintf(&b, "- **Invalid JSON-LD Pages:** %d\n", data.AIGEO.InvalidJSONLDPages)
	fmt.Fprintf(&b, "- **Unrendered Shortcode / Encoded Markup Pollution:** %d pages\n", data.AIGEO.RawMarkupPollutionPages)
	fmt.Fprintf(&b, "- **Weak Answer-Engine Structure (no H2/H3 & no JSON-LD):** %d pages\n", data.AIGEO.WeakAnswerReadiness)
	if data.AIGEO.SiteCheck != nil {
		sc := data.AIGEO.SiteCheck
		fmt.Fprintf(&b, "- **/llms.txt:** HTTP %d (%d bytes) at `%s`\n", sc.LLMSTxtStatus, sc.LLMSTxtBytes, sc.LLMSTxtURL)
		var blocked []string
		for _, c := range sc.Crawlers {
			if !c.Allowed {
				blocked = append(blocked, fmt.Sprintf("%s (%s)", c.UserAgent, c.Role))
			}
		}
		if len(blocked) == 0 {
			b.WriteString("- **AI Crawlers (`robots.txt`):** All checked AI search & training crawlers allowed on `/`\n")
		} else {
			fmt.Fprintf(&b, "- **Blocked AI Crawlers (`robots.txt`):** %s\n", strings.Join(blocked, ", "))
		}
	}
	b.WriteString("\n")

	b.WriteString("## Accessibility Snapshot\n\n")
	fmt.Fprintf(&b, "- Missing `<h1>`: **%d** | Multiple `<h1>`: **%d** | Missing `<html lang>`: **%d**\n",
		data.Accessibility.MissingH1, data.Accessibility.MultipleH1, data.Accessibility.MissingHTMLLang)
	fmt.Fprintf(&b, "- Images missing `alt`: **%d** | Empty anchor text: **%d** | Unlabelled links: **%d**\n",
		data.Accessibility.MissingImageAlt, data.Accessibility.EmptyAnchorText, data.Accessibility.UnlabelledLinks)
	fmt.Fprintf(&b, "- Missing `<main>`: **%d** | Multiple `<main>`: **%d** | Heading skips: **%d**\n\n",
		data.Accessibility.MissingMainLandmark, data.Accessibility.MultipleMainLandmarks, data.Accessibility.HeadingLevelSkips)

	if len(data.Trend) > 1 {
		b.WriteString("## Longitudinal Crawl Trend\n\n")
		b.WriteString("| Date | Run | Pages | Broken | Issues | Overall | SEO | A11y | AI/GEO |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, pt := range data.Trend {
			fmt.Fprintf(&b, "| %s | #%d | %d | %d | %d | %d | %d | %d | %d |\n",
				pt.Date, pt.RunID, pt.SavedPages, pt.BrokenURLs, pt.TotalIssues,
				pt.Health.Overall, pt.Health.SEO, pt.Health.Accessibility, pt.Health.AIGEO)
		}
		b.WriteString("\n")
	}

	if data.Analytics != nil && data.Analytics.Latest != nil {
		latest := data.Analytics.Latest
		m := latest.Metrics
		b.WriteString("## Search, Web & AI Referral Analytics\n\n")
		fmt.Fprintf(&b, "- **Window:** `%s` to `%s` (source: `%s`, %d snapshots recorded)\n",
			latest.PeriodStart, latest.PeriodEnd, latest.Source, data.Analytics.SnapshotCount)
		if m.Clicks > 0 || m.Impressions > 0 || m.ExternalBacklinks > 0 {
			fmt.Fprintf(&b, "- **Search Console:** %d clicks | %d impressions | %d external backlinks (%d referring domains)\n",
				m.Clicks, m.Impressions, m.ExternalBacklinks, m.ReferringDomains)
		}
		if m.Views > 0 || m.Sessions > 0 || m.KeyEvents > 0 {
			fmt.Fprintf(&b, "- **Web Analytics:** %d views | %d sessions | %d key events\n",
				m.Views, m.Sessions, m.KeyEvents)
		}
		if m.AIReferralSessions > 0 || len(latest.AIEngines) > 0 {
			fmt.Fprintf(&b, "- **AI / LLM Referrals:** %d sessions | %d key events (%.2f%% CVR) across %d landing URLs\n",
				m.AIReferralSessions, m.AIReferralKeyEvents, m.AIReferralConvRate*100.0, m.AIUniqueLandingURLs)
		}
		if data.Analytics.Deltas != nil {
			d := data.Analytics.Deltas
			fmt.Fprintf(&b, "- **Period-over-Period Deltas:** Clicks %s | Views %s | AI Referral Sessions %s\n",
				signedDelta(int(d.Clicks)), signedDelta(int(d.Views)), signedDelta(int(d.AIReferralSessions)))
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
	fmt.Fprintf(&b, "- **Saved Pages:** %s | **Broken URLs:** %s | **Total Issues:** %s\n",
		signedDelta(diff.SavedPagesDelta), signedDelta(diff.BrokenURLsDelta), signedDelta(diff.TotalIssuesDelta))
	fmt.Fprintf(&b, "- **Scores:** Overall %s | SEO %s | Accessibility %s | AI/GEO %s\n",
		signedDelta(diff.OverallScoreDelta), signedDelta(diff.SEOScoreDelta),
		signedDelta(diff.A11yScoreDelta), signedDelta(diff.AIGEOScoreDelta))
	fmt.Fprintf(&b, "- **URL Changes:** +%d added, -%d removed | **Broken:** +%d newly broken, -%d fixed\n",
		len(diff.AddedURLs), len(diff.RemovedURLs), len(diff.NewlyBrokenURLs), len(diff.FixedBrokenURLs))
	if len(diff.IssueCodeDeltas) > 0 {
		b.WriteString("\n| Control | Baseline | Target | Delta |\n|---|---:|---:|---:|\n")
		limit := len(diff.IssueCodeDeltas)
		if limit > 10 {
			limit = 10
		}
		for _, d := range diff.IssueCodeDeltas[:limit] {
			fmt.Fprintf(&b, "| %s (`%s`) | %d | %d | %s |\n", d.Title, d.Code, d.BaseCount, d.TargetCount, signedDelta(d.Delta))
		}
	}
	return b.String()
}

func writeScoreRow(b *strings.Builder, label string, score int, showDelta bool, deltaFn func() int) {
	if showDelta {
		deltaStr := "—"
		if deltaFn != nil {
			deltaStr = signedDelta(deltaFn())
		}
		fmt.Fprintf(b, "| %s | **%d** | %s |\n", label, score, deltaStr)
		return
	}
	fmt.Fprintf(b, "| %s | **%d** |\n", label, score)
}

func signedDelta(v int) string {
	if v > 0 {
		return fmt.Sprintf("+%d", v)
	}
	return fmt.Sprintf("%d", v)
}

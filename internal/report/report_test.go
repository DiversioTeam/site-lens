package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestBuildCompareAndRenderAllFormats(t *testing.T) {
	status200 := 200
	status404 := 404

	baseRun := RunSnapshot{
		ProjectSlug:     "acme",
		ProjectName:     "Acme Corp",
		SiteID:          1,
		BaseURL:         "https://example.com",
		BaseDomain:      "example.com",
		RunID:           1,
		State:           "completed",
		CreatedAt:       "2026-01-15 10:00:00",
		Attempted:       3,
		SavedPagesCount: 2,
		FailedAttempts:  1,
		Pages: []PageFact{
			{ID: 1, URL: "https://example.com/", StatusCode: 200, ContentType: "text/html", WordCount: 600, HasValidJSONLD: true},
			{ID: 2, URL: "https://example.com/old", StatusCode: 200, ContentType: "text/html", WordCount: 150, HasValidJSONLD: false},
		},
		Attempts: []AttemptFact{
			{URL: "https://example.com/", StatusCode: &status200},
			{URL: "https://example.com/old", StatusCode: &status200},
			{URL: "https://example.com/dead", StatusCode: &status404},
		},
		Links: []LinkFact{
			{SourceURL: "https://example.com/", TargetURL: "https://example.com/dead", IsInternal: true, Placement: "body"},
		},
		Issues: []seo.DetectedIssue{
			{RunID: 1, URL: "https://example.com/old", Severity: seo.IssueWarning, Category: seo.IssueCategorySEO, Code: extract.IssueCodeMissingH1, Title: "Missing H1", RuleVersion: extract.DefaultIssueRuleVersion},
			{RunID: 1, URL: "https://example.com/old", Severity: seo.IssueWarning, Category: seo.IssueCategoryAIGEO, Code: extract.IssueCodeRawMarkupPollution, Title: "Unrendered shortcode or encoded markup in visible text", RuleVersion: extract.DefaultIssueRuleVersion},
		},
	}

	targetRun := RunSnapshot{
		ProjectSlug:     "acme",
		ProjectName:     "Acme Corp",
		SiteID:          1,
		BaseURL:         "https://example.com",
		BaseDomain:      "example.com",
		RunID:           2,
		State:           "completed",
		CreatedAt:       "2026-02-15 10:00:00",
		Attempted:       4,
		SavedPagesCount: 3,
		FailedAttempts:  0,
		Pages: []PageFact{
			{ID: 3, URL: "https://example.com/", StatusCode: 200, ContentType: "text/html", WordCount: 650, HasValidJSONLD: true},
			{ID: 4, URL: "https://example.com/old", StatusCode: 200, ContentType: "text/html", WordCount: 520, HasValidJSONLD: true},
			{ID: 5, URL: "https://example.com/new-guide", StatusCode: 200, ContentType: "text/html", WordCount: 900, HasValidJSONLD: true},
		},
		Attempts: []AttemptFact{
			{URL: "https://example.com/", StatusCode: &status200},
			{URL: "https://example.com/old", StatusCode: &status200},
			{URL: "https://example.com/new-guide", StatusCode: &status200},
			{URL: "https://example.com/dead", StatusCode: &status200},
		},
		SiteAIReadiness: &seo.SiteAIReadiness{
			BaseURL:       "https://example.com",
			RobotsURL:     "https://example.com/robots.txt",
			RobotsStatus:  200,
			LLMSTxtURL:    "https://example.com/llms.txt",
			LLMSTxtStatus: 200,
			LLMSTxtBytes:  256,
			Crawlers: []seo.AICrawlerPolicy{
				{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch, Allowed: true},
			},
		},
	}

	analyticsSnaps := []seo.AnalyticsSnapshot{
		{
			SiteID:      1,
			Source:      seo.AnalyticsSourceCombined,
			PeriodStart: "2026-01-01",
			PeriodEnd:   "2026-01-31",
			Metrics:     seo.AnalyticsSnapshotMetrics{Clicks: 500, Impressions: 10000, Views: 1500, AIReferralSessions: 40, AIReferralKeyEvents: 1},
		},
		{
			SiteID:      1,
			Source:      seo.AnalyticsSourceCombined,
			PeriodStart: "2026-02-01",
			PeriodEnd:   "2026-02-28",
			Metrics:     seo.AnalyticsSnapshotMetrics{Clicks: 750, Impressions: 15000, Views: 2200, AIReferralSessions: 85, AIReferralKeyEvents: 2, AIReferralConvRate: 2.0 / 85.0},
		},
	}

	data := Build(targetRun, BuildOptions{
		BaselineRun: &baseRun,
		HistoryRuns: []RunSnapshot{baseRun, targetRun},
		Analytics:   analyticsSnaps,
		GeneratedAt: "2026-02-15T12:00:00Z",
	})

	if data.Health.Overall == nil || *data.Health.Overall != 100 {
		t.Fatalf("clean run Overall score = %s, want 100", FormatScore(data.Health.Overall))
	}
	if data.Diff == nil || len(data.Diff.FixedBrokenURLs) != 1 || data.Diff.FixedBrokenURLs[0] != "https://example.com/dead" {
		t.Fatalf("diff = %+v, want fixed broken URL", data.Diff)
	}
	if data.Diff.OverallScoreDelta != nil || data.Diff.SEOScoreDelta != nil || data.Diff.TechnicalScoreDelta == nil || *data.Diff.TechnicalScoreDelta <= 0 {
		t.Fatal("a new search page prevents an overall comparison", data.Diff)
	}
	if len(data.Trend) != 2 {
		t.Fatalf("len(Trend) = %d, want 2", len(data.Trend))
	}
	if data.Analytics == nil || data.Analytics.Deltas.AIReferralSessions != 45 {
		t.Fatalf("analytics = %+v, want +45 AI referral sessions", data.Analytics)
	}

	// Deterministic JSON round-trip.
	j1, err := RenderJSON(data)
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	j2, err := RenderJSON(data)
	if err != nil {
		t.Fatalf("RenderJSON second: %v", err)
	}
	if string(j1) != string(j2) {
		t.Fatal("RenderJSON is not deterministic across repeated invocations")
	}
	var decoded ReportData
	if err := json.Unmarshal(j1, &decoded); err != nil {
		t.Fatalf("Unmarshal rendered JSON: %v", err)
	}

	md := RenderMarkdown(data)
	for _, want := range []string{"example.com", "Run Comparison (Run #1 -> Run #2)", "Longitudinal Crawl Trend", "AI / LLM Referrals"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q", want)
		}
	}

	// Write package to temp dir and verify files + current symlink.
	baseDir := t.TempDir()
	pkgDir := filepath.Join(baseDir, "2026-02-15")
	manifest, err := WritePackage(data, pkgDir, true)
	if err != nil {
		t.Fatalf("WritePackage: %v", err)
	}
	for _, f := range manifest.Files {
		info, err := os.Stat(filepath.Join(pkgDir, f))
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty package file %s: err=%v", f, err)
		}
	}
	linkTarget, err := os.Readlink(filepath.Join(baseDir, "current"))
	if err != nil || linkTarget != "2026-02-15" {
		t.Fatalf("current symlink = %q (err=%v), want 2026-02-15", linkTarget, err)
	}
}

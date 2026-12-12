package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestShareableUsesFixedFieldsOnly(t *testing.T) {
	const secret = "not-for-disclosure"
	privateURL := "https://" + secret + ".example/path?token=" + secret
	data := ReportData{
		Project:    ProjectSummary{Slug: secret, Name: secret},
		Site:       SiteSummary{BaseDomain: secret, BaseURL: privateURL},
		Run:        RunSummary{ID: 777777, CreatedAt: secret, State: secret, CompletionReason: secret},
		Health:     HealthScores{UnavailableReason: secret},
		Provenance: ReportProvenance{GeneratedAt: secret, RuleVersion: secret},
		Coverage:   CoverageSummary{SavedHTMLPages: 3, ObservedURLs: 6, RedirectURLCount: 1, Dispositions: map[string]string{privateURL: secret}, StatusBuckets: map[string]int{secret: 777777}},
		IssueGroups: []IssueGroupSummary{
			{Scope: "page", Code: extract.IssueCodeMissingTitle, Title: secret, Category: secret, Severity: secret, Count: 2, Examples: []IssueExample{{URL: privateURL, Details: secret}}},
			{Scope: "page", Code: secret, Severity: seo.IssueError, Count: 777777},
			{Scope: "site", Code: extract.IssueCodeAISearchCrawlerBlocked, Count: 777777},
		},
		PriorityFixes:  []PriorityFix{{Title: secret, SampleURLs: []string{privateURL}}},
		BrokenURLs:     []BrokenURLEntry{{URL: privateURL, ErrorMessage: secret}},
		AIGEO:          AIGEOSummary{SiteCheck: &seo.SiteAIReadiness{RobotsURL: privateURL, Crawlers: []seo.AICrawlerPolicy{{UserAgent: secret}}}},
		Indexing:       []seo.IndexingDecision{{URL: privateURL, Directives: []seo.DirectiveSource{{Source: "X-Robots-Tag", Value: secret}}}},
		ProviderPolicy: &seo.ProviderPolicySnapshot{RegistryVersion: secret, Decisions: []seo.ProviderDecision{{Product: secret, Token: secret, URL: privateURL}}},
		Discovery:      &DiscoveryAudit{Rows: []RouteCheck{{URL: privateURL}}},
		Diff:           &RunDiff{AddedURLs: []string{privateURL}},
		Trend:          []TrendPoint{{Date: secret}},
		Analytics:      &analytics.LongitudinalSummary{Latest: &seo.AnalyticsSnapshot{PropertyID: secret, Metrics: seo.AnalyticsSnapshotMetrics{Clicks: 777777}}},
	}
	dir := filepath.Join(t.TempDir(), secret)
	if err := WriteShareable(data, dir); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatalf("shareable files: %v %v", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{secret, "777777", "http:", "https:", "X-Robots-Tag", "<script", "src=", "href=", "url(", "token=", "<iframe", "<img", "@import", "analytics", "robots.txt", "provider"} {
			if bytes.Contains(b, []byte(bad)) {
				t.Errorf("%s includes %q", f.Name(), bad)
			}
		}
		if f.Name() == "summary.json" {
			var summary shareSummary
			if err := json.Unmarshal(b, &summary); err != nil || summary.Version != "site-lens-share-v1" || !summary.Limited || summary.Coverage[1].Count != 3 || summary.Findings[1].Count != 2 {
				t.Fatalf("incorrect summary %v %s", err, b)
			}
		} else if !bytes.Contains(b, []byte("Limited evidence")) || !bytes.Contains(b, []byte("Saved HTML pages")) {
			t.Fatalf("missing coverage in %s", f.Name())
		}
	}
	if data.Project.Slug != secret || data.IssueGroups[0].Examples[0].Details != secret {
		t.Fatal("private input was altered")
	}
	requirePrivateModes(t, dir)
	if err := WriteShareable(data, dir); err == nil {
		t.Fatal("overwrote an existing shareable bundle")
	}
	if _, err := WritePackage(data, dir, false); err == nil {
		t.Fatal("mixed a private package into a public directory")
	}
}

func TestShareableEscapesText(t *testing.T) {
	var buf bytes.Buffer
	if err := shareTemplate.Execute(&buf, shareSummary{Coverage: []shareMetric{{Label: "<script>alert(1)</script>"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "&lt;script&gt;") || strings.Contains(buf.String(), "<script>") {
		t.Fatal("unescaped HTML label")
	}
}

func requirePrivateModes(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	if err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Errorf("non-private mode %v %s", info.Mode(), path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReportOutputRefusesUnrelatedFilesAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix link checks")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "private")
	current := filepath.Join(base, "current")
	if err := os.WriteFile(current, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	data := Build(sampledRun(1, "/guide"), BuildOptions{})
	if _, err := WritePackage(data, dir, true); err == nil {
		t.Fatal("overwrote non-link current")
	}
	if v, err := os.ReadFile(current); err != nil || string(v) != "preserve" {
		t.Fatalf("changed current: %v %s", err, v)
	}
	if err := os.Symlink(current, filepath.Join(dir, FileReportJSON)); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePackage(data, dir, false); err == nil {
		t.Fatal("wrote to a symlink")
	}
	if v, err := os.ReadFile(current); err != nil || string(v) != "preserve" {
		t.Fatalf("changed symlink destination: %v %s", err, v)
	}
	if err := os.Symlink(dir, filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"alias", "alias/share", "current", "private"} {
		if err := WriteShareable(data, filepath.Join(base, p)); err == nil {
			t.Errorf("unsafe export path %s", p)
		}
	}
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, FileReportJSON)); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "unrelated")
	if err := os.WriteFile(outside, []byte("preserve"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, FileReportJSON)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"private", "private", "next"} {
		path := filepath.Join(base, name)
		if _, err := WritePackage(data, path, true); err != nil {
			t.Fatal(err)
		}
		requirePrivateModes(t, path)
		if v, err := os.Readlink(current); err != nil || v != name {
			t.Fatalf("bad current: %v %s", err, v)
		}
	}
	if v, err := os.ReadFile(outside); err != nil || string(v) != "preserve" {
		t.Fatalf("changed hardlink destination: %v %s", err, v)
	}
}

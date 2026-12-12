package storage

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestAnalyticsSnapshotsAndSiteAIChecksRoundTrip(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatalf("OpenTemp: %v", err)
	}
	defer db.Close()

	proj, err := db.CreateProject("demo", "Demo Site", "")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	site, err := db.CreateSite(proj.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	run, err := db.CreateRun(site.ID, `{}`)
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	savedCheck, err := db.SaveSiteAIReadiness(seo.SiteAIReadiness{
		SiteID:        site.ID,
		RunID:         &run.ID,
		BaseURL:       "https://example.com",
		RobotsURL:     "https://example.com/robots.txt",
		RobotsStatus:  200,
		LLMSTxtURL:    "https://example.com/llms.txt",
		LLMSTxtStatus: 200,
		LLMSTxtBytes:  142,
		LLMSTxtKind:   "html",
		RobotsHasHTML: true,
		Crawlers: []seo.AICrawlerPolicy{
			{UserAgent: "OAI-SearchBot", Role: seo.AICrawlerRoleSearch, Allowed: true},
			{UserAgent: "GPTBot", Role: seo.AICrawlerRoleTraining, Allowed: false},
		},
	})
	if err != nil {
		t.Fatalf("SaveSiteAIReadiness: %v", err)
	}
	if savedCheck.ID <= 0 {
		t.Fatalf("expected positive check ID, got %+v", savedCheck)
	}

	gotCheck, err := db.GetLatestSiteAIReadiness(site.ID, &run.ID)
	if err != nil {
		t.Fatalf("GetLatestSiteAIReadiness: %v", err)
	}
	if gotCheck == nil || len(gotCheck.Crawlers) != 2 || gotCheck.LLMSTxtBytes != 142 || gotCheck.LLMSTxtKind != "html" || !gotCheck.RobotsHasHTML {
		t.Fatalf("gotCheck = %+v, want 2 crawlers and 142 bytes", gotCheck)
	}

	invalid := *savedCheck
	invalid.LLMSTxtKind = "unexpected"
	if _, err := db.SaveSiteAIReadiness(invalid); err == nil {
		t.Fatal("invalid document kind was accepted")
	}
	if _, err := db.Conn().Exec("DROP TABLE site_ai_document_checks"); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.GetLatestSiteAIReadiness(site.ID, &run.ID)
	if err != nil || legacy == nil || legacy.ID != savedCheck.ID || legacy.LLMSTxtKind != "" || legacy.RobotsHasHTML {
		t.Fatalf("legacy checks must have unknown content and the failed write must roll back: %+v, %v", legacy, err)
	}

	_, err = db.SaveAnalyticsSnapshot(seo.AnalyticsSnapshot{
		SiteID:      site.ID,
		Source:      seo.AnalyticsSourceCombined,
		PropertyID:  "sc-domain:example.com",
		PeriodStart: "2026-01-01",
		PeriodEnd:   "2026-01-31",
		Metrics: seo.AnalyticsSnapshotMetrics{
			Clicks:              1200,
			Impressions:         45000,
			ExternalBacklinks:   98,
			Views:               6400,
			KeyEvents:           22,
			AIReferralSessions:  150,
			AIReferralKeyEvents: 3,
		},
		TopPages: []seo.AnalyticsPageMetric{
			{URL: "/pricing/", Views: 900, AIReferralSessions: 45, TopAIEngines: []string{"ChatGPT", "Perplexity"}},
		},
		AIEngines: []seo.AIEngineMetric{
			{Engine: "ChatGPT", Sessions: 110, KeyEvents: 2},
			{Engine: "Perplexity", Sessions: 40, KeyEvents: 1},
		},
	})
	if err != nil {
		t.Fatalf("SaveAnalyticsSnapshot: %v", err)
	}

	snaps, err := db.ListAnalyticsSnapshots(site.ID)
	if err != nil {
		t.Fatalf("ListAnalyticsSnapshots: %v", err)
	}
	if len(snaps) != 1 || snaps[0].Metrics.AIReferralSessions != 150 || len(snaps[0].AIEngines) != 2 {
		t.Fatalf("snaps = %+v, unexpected result", snaps)
	}
}

package storage

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestObservationRevisionsPreserveSeparateWindowsAndScopes(t *testing.T) {
	db, err := OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject("sample", "Sample", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(p.ID, "https://example.com", "example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	template := seo.ObservationSet{ObservationWindow: seo.ObservationWindow{
		ObservationSeries: seo.ObservationSeries{Version: 1, Source: "gsc", PropertyID: "sc-domain:example.com", Scope: "overall", Type: "web", Grain: "property", Timezone: "America/Los_Angeles"},
		PeriodStart:       "2026-10-01", PeriodEnd: "2026-10-07"},
		Revision: 1, RetrievedAt: "2026-10-12T12:00:00Z", Completeness: "complete", Rows: []seo.Observation{{ObservationMetrics: seo.ObservationMetrics{Clicks: new(int64(4)), Impressions: new(int64(8))}}},
	}
	revised := template
	revised.Revision = 2
	revised.Rows = []seo.Observation{{ObservationMetrics: seo.ObservationMetrics{Clicks: new(int64(5)), Impressions: new(int64(8))}}}
	ai := template
	ai.Scope = "generativeAi"
	ai.Completeness = "suppressed"
	ai.Rows = []seo.Observation{{}}
	overlap := template
	overlap.PeriodStart = "2026-10-04"
	overlap.PeriodEnd = "2026-10-10"
	filtered := template
	filtered.Filters = map[string]string{"device": "MOBILE"}
	ids := map[int64]bool{}
	for _, input := range []seo.ObservationSet{revised, template, ai, overlap, filtered} {
		a, err := db.SaveObservations(site.ID, input)
		if err != nil {
			t.Fatal(err)
		}
		if ids[a.ID] {
			t.Fatal("collapsed distinct revisions or series")
		}
		ids[a.ID] = true
		input.RetrievedAt = "2026-10-13T12:00:00Z"
		b, err := db.SaveObservations(site.ID, input)
		if err != nil || b.ID != a.ID || a.RetrievedAt != b.RetrievedAt {
			t.Fatalf("reimport: %v %+v", err, b)
		}
		if _, err := db.GetObservations(site.ID+1, a.ID); err == nil {
			t.Fatal("observation visible on another site")
		}
	}
	revised.Rows[0].Clicks = new(int64(9))
	if _, err := db.SaveObservations(site.ID, revised); err == nil {
		t.Fatal("conflicting revision overwritten")
	}
	all, err := db.ListObservations(site.ID, "", "", true)
	if err != nil || len(all) != 5 {
		t.Fatalf("revision history: %v %d", err, len(all))
	}
	latest, err := db.ListObservations(site.ID, "gsc", "overall", false)
	if err != nil || len(latest) != 3 || latest[0].Revision != 2 || *latest[0].Rows[0].Clicks != 5 {
		t.Fatalf("latest series: %v %+v", err, latest)
	}
	subset, err := db.ListObservations(site.ID, "", "generativeAi", false)
	if err != nil || len(subset) != 1 || subset[0].Rows[0].Clicks != nil || subset[0].Rows[0].Position != nil {
		t.Fatalf("suppressed data lost: %v %+v", err, subset)
	}
	if _, err := db.SaveObservations(site.ID+1, template); err == nil {
		t.Fatal("unknown site accepted")
	}
}

package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIntentSavedDemandGraphAndGoals(t *testing.T) {
	const home = "https://example.org/"
	path := filepath.Join(t.TempDir(), "intent.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("intent", "Synthetic intent", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, home, "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: home, SourceRevision: "r2", NormalizationVersion: normalize.Version})
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"", "setup/", "install/"} {
		content := overlapWords("word", 64)
		if slug == "" {
			content = overlapWords("root", 64)
		}
		page := storage.SavedPage{RunID: run.ID, RawURL: home + slug, NormalizedURL: home + slug, Lang: "en", MainText: content, Title: "Install the application", H1: "Install", Indexing: &seo.HTMLIndexing{}, StatusCode: 200, ContentType: "text/html"}
		if _, err := db.InsertPages([]storage.SavedPage{page}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.InsertLinks([]storage.Link{
		{RunID: run.ID, IsInternal: true, SourceURL: home, TargetURL: home + "setup/", Placement: "navigation"},
		{RunID: run.ID, IsInternal: true, SourceURL: home, TargetURL: home + "install/", Placement: "navigation"},
		{RunID: run.ID, IsInternal: true, SourceURL: home, TargetURL: home + "setup/", Placement: "footer"},
	}); err != nil {
		t.Fatal(err)
	}
	load := func(file string) []byte {
		b, err := os.ReadFile("../../testdata/review/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	raw := load("intent")
	input, err := analytics.ParseObservations(site.BaseDomain, load("intent-observations"), nil)
	if err != nil {
		t.Fatal(err)
	}
	set, err := db.SaveObservations(site.ID, input)
	if err != nil || set.ID != 1 {
		t.Fatalf("stored observations %+v, %v", set, err)
	}
	// A newer revision must not silently replace the named dataset.
	input.Revision++
	input.Rows[0].Impressions = new(int64(0))
	input.Rows[0].Clicks = new(int64(0))
	if _, err = db.SaveObservations(site.ID, input); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := storage.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	snap, err := LoadRunSnapshot(ro, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	snap.CompletionReason = "exhausted"
	snap.State = "completed"
	for i := range snap.Indexing {
		snap.Indexing[i].Index = "unrestricted"
		snap.Indexing[i].Products = nil
	}
	got, err := AuditIntent(ro, snap, raw)
	if err != nil || got.Incomplete || got.Counts["consider_merge"] != 1 || got.SourceRevision != "r2" || len(got.ContractHash) != 64 {
		t.Fatalf("unexpected audit %+v, %v", got, err)
	}
	r := got.Reviews[0]
	for _, out := range []string{report.IntentMarkdown(got), string(report.IntentHTML(got))} {
		if !strings.Contains(out, "consider_merge") || !strings.Contains(out, "2026-10-31") || !strings.Contains(out, "240") {
			t.Fatalf("lost attribution %s", out)
		}
	}
	if r.Content != "exact" || r.Status != "shared_query" || r.Match.Left.URL != home+"setup/" || *r.SharedReferrers != 1 || *r.Left.Referrers != 1 || *r.Right.Distance != 1 || *r.Demand.Left.Impressions != 240 || r.Demand.Revision != 1 {
		t.Fatalf("lost evidence %+v", r)
	}
	if again, err := AuditIntent(ro, snap, raw); err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("replay changed %v", err)
	}
	var p seo.IntentPlan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	original := p.Reviews[0]
	review := func(modify func(*seo.IntentRequest)) seo.IntentReview {
		t.Helper()
		req := original
		modify(&req)
		data, err := json.Marshal(seo.IntentPlan{Version: 1, Reviews: []seo.IntentRequest{req}})
		if err != nil {
			t.Fatal(err)
		}
		a, err := AuditIntent(ro, snap, data)
		if err != nil {
			t.Fatal(err)
		}
		return a.Reviews[0]
	}
	approved := review(func(req *seo.IntentRequest) {
		req.ApprovedVariant = true
		req.VariantReason = "Separate support contracts"
	})
	if approved.Recommendation != "keep" || !slices.Contains(approved.Basis, "owner_approved_variant") {
		t.Fatal(approved)
	}
	different := review(func(req *seo.IntentRequest) {
		req.Left.Audience = "instructors"
		req.Left.Intent = "teach installation"
	})
	if different.Recommendation != "clarify" || !slices.Contains(different.Counterexamples, "different_audiences") {
		t.Fatal(different)
	}
	absent := review(func(req *seo.IntentRequest) { req.ObservationID = nil })
	if absent.Recommendation != "investigate" || absent.Status != "related_demand_unknown" || absent.Demand.Left.Impressions != nil {
		t.Fatal(absent)
	}
	zero := review(func(req *seo.IntentRequest) { req.ObservationID = new(int64(2)) })
	if zero.Recommendation != "investigate" || zero.Status != "related_without_shared_impressions" || *zero.Demand.Right.Impressions != 0 {
		t.Fatal(zero)
	}
	missing := review(func(req *seo.IntentRequest) { req.Right.URL = "/missing/" })
	if missing.Recommendation != "investigate" || missing.Right.State != "unobserved" || missing.SharedReferrers != nil || missing.Demand.State != "page_missing" {
		t.Fatal(missing)
	}
	snap.CompletionReason = "budget"
	partial := review(func(req *seo.IntentRequest) {})
	if partial.Recommendation == "consider_merge" || !slices.Contains(partial.Counterexamples, "limited_graph") {
		t.Fatal(partial)
	}
	if _, err := AuditIntent(ro, snap, []byte(strings.Replace(string(raw), `"observation_id": 1`, `"observation_id": 99`, 1))); err == nil {
		t.Fatal("missing set accepted")
	}
	snap.SiteID++
	if _, err := AuditIntent(ro, snap, raw); err == nil {
		t.Fatal("cross-site evidence accepted")
	}
}

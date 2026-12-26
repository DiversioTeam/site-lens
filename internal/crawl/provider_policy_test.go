package crawl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func providerFixture(text string) *Scheduler {
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: true}, nil)
	r := parseRobotsTxt([]byte(text), time.Unix(1796947200, 0))
	r.status = 200
	s.robots.rules["https://example.test"] = r
	return s
}

func policyRow(t *testing.T, s seo.ProviderPolicySnapshot, product, purpose, prefix string) seo.ProviderDecision {
	t.Helper()
	for _, d := range s.Decisions {
		if d.Product == product && d.Purpose == purpose && strings.HasPrefix(d.URL, prefix) {
			return d
		}
	}
	t.Fatalf("missing decision for %s/%s %s", product, purpose, prefix)
	return seo.ProviderDecision{}
}

func TestProviderPriorityScopesAndRedaction(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/robots.txt" || r.UserAgent() != "SiteLens/1.0 (Site Lens)" {
			t.Errorf("unexpected request %s %s", r.URL.Path, r.UserAgent())
		}
		_, _ = w.Write([]byte("Sitemap: https://example.test/sitemap.xml\nUser-agent: OAI-SearchBot\nDisallow: /guide/a%2Fb?plan=confidential$\nSitemap: https://example.test/map2.xml\nUser-agent: GPTBot\nDisallow: /\n"))
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{RespectRobots: true}, nil)
	sitemaps, err := s.RobotsSitemaps(context.Background(), srv.URL)
	if err != nil || !reflect.DeepEqual(sitemaps, []string{"https://example.test/sitemap.xml", "https://example.test/map2.xml"}) {
		t.Fatalf("sitemaps %v %v", sitemaps, err)
	}
	cfg := seo.ProviderPolicyConfig{
		PriorityURLs: []string{srv.URL + "/guide/a%2Fb?plan=confidential", srv.URL + "/guide/a%2Fb?plan=public", srv.URL + "/guidebook", "https://unobserved.test/"},
		Intents: []seo.ProviderIntent{
			{Prefix: srv.URL + "/", Product: "chatgpt", Purpose: "search", Intent: "excluded"},
			{Prefix: srv.URL + "/guide/", Product: "chatgpt", Purpose: "search", Intent: "wanted"},
			{Prefix: srv.URL + "/", Product: "chatgpt", Purpose: "training", Intent: "excluded"},
		},
	}
	snap, err := s.ProviderPolicy([]string{srv.URL, srv.URL + "/"}, nil, cfg, "2026-12-11")
	if err != nil {
		t.Fatal(err)
	}
	if snap.RegistryVersion == "" || snap.RegistryHash != seo.ProviderRegistryHash(snap.Registry) || snap.ReviewRecommended {
		t.Fatal("missing registry provenance")
	}
	for _, d := range snap.Decisions {
		if d.URL == "" || d.Source == "" || d.Token == "" || d.RegistryType == "" || d.Purpose == "" || d.Reason == "" || d.Verdict == "" || d.State == "" {
			t.Errorf("incomplete evidence %+v", d)
		}
	}
	root := policyRow(t, snap, "chatgpt", "search", srv.URL+"/")
	if root.URL != srv.URL+"/" || root.State != "allowed" || root.Verdict != "unexpected_permission" {
		t.Errorf("root %+v", root)
	}
	if got := policyRow(t, snap, "chatgpt", "training", srv.URL+"/"); got.State != "restricted" || got.Verdict != "matches" {
		t.Errorf("training %+v", got)
	}
	if got := policyRow(t, snap, "chatgpt", "user", srv.URL); got.State != "unknown" {
		t.Errorf("user %+v", got)
	}
	if got := policyRow(t, snap, "chatgpt", "search", srv.URL+"/guidebook"); got.Intent != "excluded" {
		t.Errorf("route boundary %+v", got)
	}
	if got := policyRow(t, snap, "claude", "search", "https://unobserved.test"); got.State != "unknown" {
		t.Errorf("unfetched policy %+v", got)
	}
	var paths []seo.ProviderDecision
	for _, d := range snap.Decisions {
		if d.Product == "chatgpt" && d.Purpose == "search" && strings.HasPrefix(d.URL, srv.URL+"/guide/") {
			paths = append(paths, d)
		}
	}
	if len(paths) != 2 || paths[0].URL == paths[1].URL || paths[0].Verdict != "unexpected_denial" || paths[1].Verdict != "matches" || paths[0].MatchedRule != "disallow /guide/a%2Fb?[redacted]" {
		t.Errorf("queries %+v", paths)
	}
	data, _ := json.Marshal(snap)
	if strings.Contains(string(data), "confidential") || strings.Contains(string(data), "plan=") || hits.Load() != 1 {
		t.Fatalf("sensitive query leaked or additional requests made: %d", hits.Load())
	}
}

func TestProviderOwnerControlsAndPreview(t *testing.T) {
	const route = "https://example.test/guide/article"
	s := providerFixture("User-agent: __usage_ai-training\nDisallow: /guide\n")
	pages := []seo.IndexingDecision{{URL: route, Products: []seo.ProductDecision{{Product: "googlebot", Index: "unrestricted", Preview: "unrestricted"}}}}
	snap, err := s.ProviderPolicy([]string{route}, pages, seo.ProviderPolicyConfig{PreviewDate: "2027-01-30"}, "2026-12-11")
	if err != nil {
		t.Fatal(err)
	}
	if got := policyRow(t, snap, "google_search", "grounding", route); got.State != "unknown" || got.OwnerFreshness != "missing" {
		t.Errorf("missing owner %+v", got)
	}
	if got := policyRow(t, snap, "google_extended", "training", route); got.State != "allowed" || got.PreviewState != "restricted" || got.RegistryType != "policy_token" {
		t.Errorf("proposed signal %+v", got)
	}
	for _, tc := range []struct{ value, date, state, fresh string }{
		{"include", "2026-12-10", "allowed", "fresh"}, {"exclude", "2026-12-10", "restricted", "fresh"},
		{"exclude", "2026-08-12", "unknown", "stale"}, {"include", "2026-12-14", "unknown", "future"},
	} {
		cfg := seo.ProviderPolicyConfig{Controls: []seo.OwnerControl{
			{Prefix: "https://example.test/", Source: "google_search_console", Value: tc.value, ObservedAt: tc.date},
			{Prefix: "https://example.test/guide", Source: "google_search_console", Value: "inherit", ObservedAt: "2026-12-11"},
		}}
		result, err := s.ProviderPolicy([]string{route}, pages, cfg, "2026-12-11")
		if err != nil {
			t.Fatal(err)
		}
		if got := policyRow(t, result, "google_search", "grounding", route); !got.OwnerInherited || got.State != tc.state || got.OwnerFreshness != tc.fresh {
			t.Errorf("inheritance %+v", got)
		}
	}
	s = providerFixture("User-agent: __usage_ai-training\nDisallow: /\nUser-agent: Google-Extended\nAllow: /\n")
	snap, err = s.ProviderPolicy([]string{route}, pages, seo.ProviderPolicyConfig{PreviewDate: "2027-03-01"}, "2027-01-12")
	if err != nil {
		t.Fatal(err)
	}
	if got := policyRow(t, snap, "google_extended", "training", route); got.PreviewState != "allowed" || !snap.ReviewRecommended {
		t.Errorf("explicit override %+v", got)
	}
}

func TestProviderBingTransitions(t *testing.T) {
	const route = "https://example.test/"
	for _, tc := range []struct {
		date, preview                                     string
		page                                              seo.ProductDecision
		robots, owner, training, grounding, previewGround string
	}{
		{"2026-12-11", "2027-03-01", seo.ProductDecision{NoArchive: true}, "", "", "restricted", "restricted", "unknown"},
		{"2026-12-11", "", seo.ProductDecision{NoCache: true, NoArchive: true}, "", "", "limited", "limited", ""},
		{"2027-02-01", "2027-09-30", seo.ProductDecision{NoArchive: true, AITraining: "allow", AIGrounding: "disallowextended"}, "User-agent: __usage_ai-training\nDisallow: /", "disallow", "allowed", "restricted", "limited"},
		{"2027-02-10", "", seo.ProductDecision{NoArchive: true, AIGrounding: "allow"}, "User-agent: __usage_ai-training\nDisallow: /", "recrawled", "restricted", "allowed", ""},
		{"2027-09-30", "", seo.ProductDecision{NoArchive: true}, "", "", "allowed", "allowed", ""},
		{"2027-02-01", "", seo.ProductDecision{AITraining: "disallow", AIGrounding: "disallowextended"}, "", "", "restricted", "limited", ""},
		{"2027-03-02", "", seo.ProductDecision{}, "User-agent: *\nDisallow: /\nUser-agent: Bingbot\nAllow: /", "", "allowed", "allowed", ""},
	} {
		s := providerFixture(tc.robots)
		page := tc.page
		page.Product = "bingbot"
		page.Index = "unrestricted"
		cfg := seo.ProviderPolicyConfig{PreviewDate: tc.preview}
		if tc.owner != "" {
			cfg.Controls = []seo.OwnerControl{{Prefix: route, Source: "bing_webmaster_tools", Value: tc.owner, ObservedAt: tc.date}}
		}
		snap, err := s.ProviderPolicy([]string{route}, []seo.IndexingDecision{{URL: route, Products: []seo.ProductDecision{page}}}, cfg, tc.date)
		if err != nil {
			t.Fatal(err)
		}
		if d := policyRow(t, snap, "bing", "training", route); d.State != tc.training {
			t.Errorf("%s training %+v", tc.date, d)
		}
		if d := policyRow(t, snap, "bing", "grounding", route); d.State != tc.grounding || d.PreviewState != tc.previewGround {
			t.Errorf("%s grounding %+v", tc.date, d)
		}
		if d := policyRow(t, snap, "bing", "search", route); d.State != "allowed" {
			t.Errorf("search affected %+v", d)
		}
	}
}

func TestProviderWildcardEvidenceDoesNotExposeQuery(t *testing.T) {
	const route = "https://example.test/guide?token=sensitive"
	s := providerFixture("User-agent: __usage_ai-training\nDisallow: /*token=sensitive\nUser-agent: GPTBot\nDisallow: /guide*token=sensitive\n")
	snap, err := s.ProviderPolicy([]string{route}, nil, seo.ProviderPolicyConfig{PreviewDate: "2027-03-01"}, "2026-12-11")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), "sensitive") || strings.Contains(string(raw), "token=") {
		t.Fatal("policy snapshot leaked query")
	}
	got := policyRow(t, snap, "chatgpt", "training", "https://example.test/")
	if got.MatchedRule != "disallow /guide*[redacted]" || got.SharedRule != "disallow /*[redacted]" {
		t.Fatalf("unexpected evidence %+v", got)
	}
}

func TestRefusedRobotsEvidence(t *testing.T) {
	for _, status := range []int{401, 403, 451} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		defer srv.Close()
		s := NewScheduler(seo.RuntimeConfig{SeedURL: srv.URL, RespectRobots: true}, nil)
		if err := s.robots.authorize(t.Context(), srv.URL, false); err != nil {
			t.Fatal(err)
		}
		a, err := s.CheckSiteAIReadiness(t.Context(), srv.URL)
		if err != nil || !a.Crawlers[0].Unknown {
			t.Error(status, err)
		}
		p, err := s.ProviderPolicy([]string{srv.URL}, nil, seo.ProviderPolicyConfig{}, "2026-12-01")
		if err != nil {
			t.Fatal(err)
		}
		if d := policyRow(t, p, "chatgpt", "training", srv.URL); d.State != "unknown" || d.Reason == "" {
			t.Error(d)
		}
	}
}

func TestProviderRedactedPriority(t *testing.T) {
	s := providerFixture("User-agent: GPTBot\nDisallow: /guide?token=private-answer\n")
	raw := normalize.Redact("https://example.test/guide?token=private-answer")
	snap, err := s.ProviderPolicy([]string{raw}, nil, seo.ProviderPolicyConfig{}, "2026-12-11")
	if err != nil {
		t.Fatal(err)
	}
	got := policyRow(t, snap, "chatgpt", "training", "https://example.test/")
	if got.RobotsState != "unknown" || got.State != "unknown" || got.MatchedRule != "" {
		t.Error(got.RobotsState, got.State, got.MatchedRule)
	}
}

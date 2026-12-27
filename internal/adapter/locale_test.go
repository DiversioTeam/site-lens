package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLocaleThresholdPreservesEscapedSlashes(t *testing.T) {
	rules := []seo.LocaleThreshold{{Template: "mixed", PathPrefix: "/café/a%2fb"}}
	if templateThreshold(rules, "https://example.test/caf%C3%A9/a%2Fb/more", "fr") == nil ||
		templateThreshold(rules, "https://example.test/caf%C3%A9/a/b/more", "fr") != nil {
		t.Fatal("threshold matched the wrong path")
	}
}

func TestLocaleAlternateGraph(t *testing.T) {
	const a = "https://example.test/uk/"
	const b = "https://ca.example.test/guide/"
	const c = "https://example.test/fr/"
	const d = "https://example.test/de/"
	const redirect = "https://example.test/old/"
	const remote = "https://unseen.example.test/"
	pages := []storage.SavedPage{}
	attempts := []storage.URLAttempt{}
	var index []seo.IndexingDecision
	for i, item := range []struct {
		url, lang string
		links     []seo.HreflangReference
	}{
		{a, "en-GB", []seo.HreflangReference{{Lang: "en-GB", URL: a}, {Lang: "en-CA", URL: b}, {Lang: "x-default", URL: a}}},
		{b, "en-CA", []seo.HreflangReference{{Lang: "en-CA", URL: b}}},
		{c, "fr", []seo.HreflangReference{{Lang: "fr", URL: c}, {Lang: "en-GB", URL: a}}},
		{d, "de", []seo.HreflangReference{{Lang: "fr", URL: c}, {Lang: "de-AT", URL: redirect}, {Lang: "es-419", URL: remote}}},
	} {
		refs, _ := json.Marshal(item.links)
		pages = append(pages, storage.SavedPage{ID: int64(i + 1), Lang: item.lang, NormalizedURL: item.url, Indexing: &seo.HTMLIndexing{Locale: &seo.LocaleEvidence{Segmentation: "whitespace"}}, HreflangJSON: string(refs)})
		attempts = append(attempts, storage.URLAttempt{NormalizedURL: item.url, StatusCode: new(200), Hops: []seo.ResponseHop{{StatusCode: 200, RequestURL: item.url}}})
		index = append(index, seo.IndexingDecision{URL: item.url, Crawl: "fetched", Index: "unrestricted"})
	}
	attempts[0].Hops[0].Links = []string{"<" + c + ">; rel=\"alternate\"; hreflang=fr"}
	attempts[1].Hops[0].ContentLanguage = []string{"en-CA", "fr-CA"}
	attempts = append(attempts, storage.URLAttempt{NormalizedURL: redirect, StatusCode: new(301)})
	index[2].Canonicals = []seo.CanonicalDeclaration{{URL: a}}
	discovery := &seo.Discovery{Memberships: []seo.Membership{{URL: b, Alternates: []seo.HreflangReference{{Lang: "en-GB", URL: a}}}}}
	run := func() map[string]seo.LocaleRow {
		audit, err := LocaleAudit("{}", pages, attempts, index, discovery)
		if err != nil {
			t.Fatal(err)
		}
		rows := map[string]seo.LocaleRow{}
		for _, row := range audit.Rows {
			rows[row.URL] = row
		}
		return rows
	}
	rows := run()
	if rows[b].Disposition != "consistent" || len(rows[b].Alternates) != 2 || rows[b].Alternates[1].Source != "sitemap" || rows[b].Alternates[1].Reciprocal != "present" {
		t.Errorf("sitemap reciprocal %+v", rows[b])
	}
	if !slices.Contains(rows[a].Reasons, "alternate_canonical_conflict") || !slices.Contains(rows[a].Reasons, "missing_cluster_variant") || rows[a].Alternates[3].Source != "http" {
		t.Errorf("cross-source cluster %+v", rows[a])
	}
	for _, reason := range []string{"missing_self", "missing_return", "alternate_redirect", "unsupported_google_hreflang", "alternate_unverified"} {
		if !slices.Contains(rows[d].Reasons, reason) {
			t.Errorf("missing %s: %+v", reason, rows[d])
		}
	}
	discovery.Memberships = nil
	if !slices.Contains(run()[a].Reasons, "missing_return") {
		t.Error("cross-host missing return undetected")
	}
	discovery.Partial = true
	if slices.Contains(run()[a].Reasons, "missing_return") {
		t.Error("partial manifest proves absence")
	}
}

func TestLocaleProfileStoredVsReplayAndComparison(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("cookie carried across requests")
		}
		lang := r.Header.Get("Accept-Language")
		if lang != "fr-CA" && lang != "en-CA" {
			t.Errorf("unexpected header %s", lang)
		}
		http.SetCookie(w, &http.Cookie{Name: "locale", Value: "other"})
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Language", lang)
		fmt.Fprintf(w, `<html lang="%s"><head><title>Local guide %s</title></head><body><h1>%s</h1><p>One two three</p></body></html>`, lang, lang, lang)
	}))
	defer server.Close()
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("demo", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, server.URL, server.Listener.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	const urlPath = "/guide/start"
	var runs []report.RunSnapshot
	for _, profile := range []string{"fr-CA", "en-CA"} {
		cfg := config.Default()
		cfg.LocaleProfiles = map[string]seo.LocaleProfile{profile: {AcceptLanguage: profile}}
		cfg.LocaleThresholds = []seo.LocaleThreshold{{Template: "guides", PathPrefix: "/guide", Language: "fr", MinWords: 2}}
		runtime := seo.RuntimeConfig{MaxURLs: 1, NormalizationVersion: normalize.Version}
		if err := cfg.ApplyLocaleProfile(&runtime, profile); err != nil {
			t.Fatal(err)
		}
		raw, err := storage.MarshalConfig(&runtime)
		if err != nil {
			t.Fatal(err)
		}
		run, err := db.CreateRun(site.ID, raw)
		if err != nil {
			t.Fatal(err)
		}
		sched := crawl.NewScheduler(runtime, nil)
		if err := sched.AddSeed(server.URL+urlPath, 0); err != nil {
			t.Fatal(err)
		}
		fc := crawl.DefaultFetcherConfig()
		fc.AcceptLanguage = runtime.AcceptLanguage
		o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: runtime, Scheduler: sched, Fetcher: crawl.NewFetcher(fc), Store: NewCrawlStore(db), Extractor: extract.NewHTMLExtractor()})
		if _, err = o.Run(context.Background(), run.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := NewIssueRunner(db).Run(context.Background(), run.ID); err != nil {
			t.Fatal(err)
		}
		first, err := LoadRunSnapshot(db, run.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		second, err := LoadRunSnapshot(db, run.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first.Locale, second.Locale) || !reflect.DeepEqual(findingKeys(first.Issues), findingKeys(second.Issues)) {
			t.Fatal("replay lost locale evidence")
		}
		if first.Locale == nil || len(first.Locale.Rows) != 1 || first.Locale.Rows[0].Declared != profile || first.Locale.Rows[0].ContentLanguage[0] != profile {
			t.Fatalf("profile evidence %+v", first.Locale)
		}
		thin := false
		for _, issue := range second.Issues {
			thin = thin || issue.Code == extract.IssueCodeThinContent
		}
		if thin != (profile == "en-CA") {
			t.Errorf("wrong template threshold for %s", profile)
		}
		runs = append(runs, first)
	}
	if report.Compare(runs[0], runs[1]).IncompatibleReason == "" {
		t.Error("ordinary diff silently compared profiles")
	}
	diff, err := report.CompareLocales(runs[0], runs[1])
	if err != nil || len(diff.Rows) != 1 || !slices.Contains(diff.Rows[0].Changes, "content_language") || !slices.Contains(diff.Rows[0].Changes, "text") || !strings.Contains(report.LocaleComparisonMarkdown(diff), "en-CA") {
		t.Fatalf("locale diff %+v %v", diff, err)
	}
	if !strings.Contains(string(report.LocaleHTML(runs[0].Locale)), "fr-CA") || !strings.Contains(report.LocaleMarkdown(runs[1].Locale), "en-CA") {
		t.Fatal("locale report missing")
	}
	runs[0].NormalizationVersion = "url-v2"
	if _, err := report.CompareLocales(runs[0], runs[1]); err == nil {
		t.Fatal("incompatible normalization compared")
	}
}

func TestSelectorSelf(t *testing.T) {
	const key = "https://a.test/"
	refs, _ := json.Marshal([]seo.HreflangReference{{Lang: "x-default", URL: key}, {Lang: "fr", URL: key + "fr"}})
	audit, err := LocaleAudit("{}", []storage.SavedPage{{NormalizedURL: key, HreflangJSON: string(refs)}}, []storage.URLAttempt{{NormalizedURL: key, StatusCode: new(200), Hops: []seo.ResponseHop{{StatusCode: 200, RequestURL: key}}}}, []seo.IndexingDecision{{URL: key, Crawl: "fetched"}}, nil)
	if err != nil || len(audit.Rows) == 0 || slices.Contains(audit.Rows[0].Reasons, "missing_self") {
		t.Fatal(audit, err)
	}
}

// The language entries of an old HTTP sitemap entry belong to the HTTPS page.
func TestLocaleOldSitemapEntries(t *testing.T) {
	const plain, secure = "http://example.test/", "https://example.test/"
	d := &seo.Discovery{Version: 1}
	var pages []storage.SavedPage
	var indexing []seo.IndexingDecision
	for _, lang := range []string{"en", "de"} {
		d.Memberships = append(d.Memberships, seo.Membership{URL: plain + lang, ReadURL: secure + lang, Position: 1, Alternates: []seo.HreflangReference{{Lang: "en", URL: plain + "en"}, {Lang: "de", URL: plain + "de"}}})
		pages = append(pages, storage.SavedPage{NormalizedURL: secure + lang, Lang: lang})
		indexing = append(indexing, seo.IndexingDecision{URL: secure + lang, Crawl: "fetched", Index: "allowed"})
	}
	a, err := LocaleAudit("", pages, nil, indexing, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Rows) != 2 {
		t.Fatalf("%d rows", len(a.Rows))
	}
	for _, row := range a.Rows {
		for _, alt := range row.Alternates {
			if want := map[bool]string{true: "self", false: "present"}[alt.URL == row.URL]; alt.Reciprocal != want {
				t.Errorf("%s to %s: %s", row.URL, alt.URL, alt.Reciprocal)
			}
		}
	}
}

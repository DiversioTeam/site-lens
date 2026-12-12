package adapter

import (
	"fmt"
	"html"
	"path/filepath"
	"reflect"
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

// Recreate a local preview entirely from synthetic HTML. No listener or live
// public site exists. The ordinary report must recover the original profile
// and the local variant destination solely from the closed crawl database.
func TestProfileCanonicalOriginStoredReplay(t *testing.T) {
	const host = "127.0.0.1:9191"
	const local = "http://" + host
	const public = "https://example.org"
	const path = "/docs/caf%C3%A9%2Ftea/"
	const variant = path + "?print=1"
	const plan = `{"version":1,"id":"guide","revision":"1","owner":"Editors","effective":"2025-01-01","expires":"2028-01-01",
		"templates":[{"id":"pages","path_prefix":"/docs/","intent":"public","checks":["canonical","link_targets"],"evidence":{"link_targets":["/support/"]}}],
		"variants":[{"path":"/docs/café%2ftea/?print=1","canonical":"/docs/café%2ftea/","reason":"Print layout"}]}`
	cases := []struct{ name, override, href, want, expected, observed string }{
		{"public", public, public + path, "pass", public + path, public + path},
		{"normalized declaration", public, "https://EXAMPLE.ORG:443/docs/caf%c3%a9%2ftea/", "pass", public + path, public + path},
		{"nondefault port", public + ":8443", public + ":8443" + path, "pass", public + ":8443" + path, public + ":8443" + path},
		{"wrong origin", public, "https://other.example" + path, "fail", public + path, "https://other.example" + path},
		{"wrong path", public, public + "/docs/caf%C3%A9/tea/", "fail", public + path, public + "/docs/caf%C3%A9/tea/"},
		{"relative declaration", public, path, "fail", public + path, local + path},
		{"unapproved query", public, public + variant, "fail", public + path, public + variant},
		{"default local", "", path, "pass", path, path},
		{"default rejects remote", "", public + path, "fail", path, public + path},
	}
	file := filepath.Join(t.TempDir(), "preview.db")
	db, err := storage.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	project, err := db.CreateProject("profile", "Profile", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, local+"/", host, "")
	if err != nil {
		t.Fatal(err)
	}
	store := NewCrawlStore(db)
	for _, tc := range cases {
		p, err := config.ParseProfile([]byte(plan))
		if err != nil {
			t.Fatal(err)
		}
		p.CanonicalOrigin = tc.override
		cfg, err := storage.MarshalConfig(&seo.RuntimeConfig{SeedURL: local + path, SiteProfile: p, NormalizationVersion: normalize.Version})
		if err != nil {
			t.Fatal(err)
		}
		run, err := db.CreateRun(site.ID, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Conn().Exec("UPDATE runs SET state='completed',created_at='2026-01-02 01:00:00' WHERE id=?", run.ID); err != nil {
			t.Fatal(err)
		}
		coverage := seo.CrawlCoverage{CompletionReason: "exhausted", NormalizationVersion: normalize.Version, Dispositions: map[string]string{}}
		for _, suffix := range []string{path, variant} {
			key := local + suffix
			body := fmt.Sprintf(`<html lang="en"><head><title>Detailed tea guide</title><link rel="canonical" href="%s"></head><body><main><a href="/support/">Help</a></main></body></html>`, html.EscapeString(tc.href))
			doc, err := extract.NewHTMLExtractor().Extract(t.Context(), key, []byte(body))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.SavePage(t.Context(), crawl.PageRecord{RunID: run.ID, RawURL: key, NormalizedURL: key, StatusCode: 200, ContentType: "text/html", Title: doc.Title, Lang: doc.Lang, Indexing: doc.Indexing, Passages: doc.Passages, CanonicalURL: doc.CanonicalURL}); err != nil {
				t.Fatal(err)
			}
			if err = store.SaveLinks(t.Context(), []crawl.LinkRecord{{RunID: run.ID, SourceURL: key, TargetURL: doc.Links[0].URL, AnchorText: "Help", Placement: seo.LinkBody, IsInternal: true}}); err != nil {
				t.Fatal(err)
			}
			if err = store.SaveAttempt(t.Context(), crawl.AttemptRecord{RunID: run.ID, RawURL: key, NormalizedURL: key, FinalURL: key, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: key, StatusCode: 200, ContentType: "text/html", Termination: "success"}}}); err != nil {
				t.Fatal(err)
			}
			coverage.Dispositions[key] = "evaluated"
		}
		if err := db.SaveCoverage(run.ID, coverage); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := storage.OpenReadOnly(file)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := int64(i + 1)
			snap, err := LoadRunSnapshot(ro, id, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.Attempts) != 2 || len(snap.Links) != 2 || snap.Links[0].TargetURL != local+"/support/" {
				t.Fatal("profile affected capture scope")
			}
			replayed, err := LoadReportData(ro, id, ReportLoadOptions{EvaluateInMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := LoadReportData(ro, id, ReportLoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			a := stored.Profile
			if a == nil || a.Status != tc.want || a.CanonicalOrigin != tc.override || a.Paths != 2 || !reflect.DeepEqual(a, replayed.Profile) {
				t.Fatalf("unexpected replay %+v versus %+v", a, replayed.Profile)
			}
			if !reflect.DeepEqual(stored.Health, report.Build(snap, report.BuildOptions{}).Health) {
				t.Fatal("profile changed the source score")
			}
			canonicals := 0
			for _, r := range a.Rows {
				if r.Check != "canonical" {
					if r.State != "pass" {
						t.Fatal("noncanonical check changed", r)
					}
					continue
				}
				canonicals++
				want := tc.observed
				if r.Path == variant && tc.override == "" && tc.want == "pass" {
					want += " · target unrestricted"
				}
				if r.State != tc.want || r.Expected != tc.expected || r.Observed != want {
					t.Fatalf("wrong canonical evidence %+v", r)
				}
				if tc.override != "" && !strings.Contains(r.Reason, "No remote verification") {
					t.Fatal("missing evidence boundary")
				}
				if r.Path == variant && !strings.Contains(r.Reason, "Print layout") {
					t.Fatal("lost owner reason")
				}
			}
			if canonicals != 2 {
				t.Fatal("missing canonical checks")
			}
			if tc.override != "" {
				for _, out := range []string{report.ProfileMarkdown(a), string(report.ProfileHTML(a))} {
					if !strings.Contains(out, tc.expected) || !strings.Contains(out, tc.observed) || !strings.Contains(out, "No remote verification") {
						t.Fatalf("missing expected or observed target in %s", out)
					}
				}
			}
		})
	}
	// A cached production page cannot fill a gap in the local variant's
	// target. Reject restricted destinations and keep a missing route unknown.
	snap, err := LoadRunSnapshot(ro, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := storage.UnmarshalConfig(snap.ConfigJSON)
	if err != nil {
		t.Fatal(err)
	}
	snap.Pages = append(snap.Pages, report.PageFact{URL: public + path, StatusCode: 200, ContentType: "text/html", CanonicalURL: public + path})
	snap.Indexing = append(snap.Indexing, seo.IndexingDecision{URL: public + path, Index: "unrestricted"})
	for _, state := range []string{"fail", "unknown"} {
		for i := range snap.Indexing {
			if snap.Indexing[i].URL == local+path {
				snap.Indexing[i].Index = "restricted"
			}
		}
		if state == "unknown" {
			snap.Dispositions[local+path] = "budget"
		}
		result, err := AuditProfile(snap, cfg.SiteProfile)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range result.Rows {
			if r.Path == variant && r.Check == "canonical" {
				found = true
				if r.State != state || r.Observed != public+path || !strings.Contains(r.Reason, "Local target") {
					t.Fatalf("local variant check %+v", r)
				}
			}
		}
		if !found {
			t.Fatal("missing variant check")
		}
	}
}

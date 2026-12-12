package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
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

type profileCase struct {
	Name, Status, Check string
	Pages               []struct {
		Path, HTML, Redirect string
		Status               int
	}
}

func readProfileFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The corpus is plain data. Exercise the production extractor, storage and
// replay adapters rather than accepting expected facts supplied by a profile.
func profileSnapshot(t *testing.T, fixture profileCase) report.RunSnapshot {
	t.Helper()
	const origin = "https://example.org"
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("profile", "Profile", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, origin+"/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{"seed_url":"https://example.org/"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn().Exec("UPDATE runs SET state='completed',created_at='2026-12-01 00:00:00' WHERE id=?", run.ID); err != nil {
		t.Fatal(err)
	}
	store := NewCrawlStore(db)
	coverage := seo.CrawlCoverage{CompletionReason: "exhausted", NormalizationVersion: normalize.Version, Dispositions: map[string]string{}}
	for _, f := range fixture.Pages {
		url := origin + f.Path
		final := url
		var hops []seo.ResponseHop
		if f.Redirect != "" {
			final = origin + f.Redirect
			hops = append(hops, seo.ResponseHop{Sequence: 1, Try: 1, RequestURL: url, StatusCode: f.Status, Termination: "redirect", ResolvedURL: final})
			coverage.Dispositions[url] = "moved"
		} else {
			doc, err := extract.NewHTMLExtractor().Extract(t.Context(), url, []byte(f.HTML))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.SavePage(t.Context(), crawl.PageRecord{
				RunID: run.ID, RawURL: url, NormalizedURL: url, StatusCode: 200, ContentType: "text/html", Lang: doc.Lang,
				H1: doc.H1, H1Count: doc.H1Count, Title: doc.Title, MetaDescription: doc.MetaDescription, CanonicalURL: doc.CanonicalURL,
				MetaTags: doc.MetaTags, RobotsMeta: doc.RobotsMeta, Passages: doc.Passages, Indexing: doc.Indexing, JSONLD: doc.JSONLD, Hreflang: doc.Hreflang,
			}); err != nil {
				t.Fatal(err)
			}
			var links []crawl.LinkRecord
			for _, l := range doc.Links {
				links = append(links, crawl.LinkRecord{RunID: run.ID, SourceURL: url, TargetURL: l.URL, IsInternal: l.IsInternal, Placement: l.Placement, AnchorText: l.AnchorText})
			}
			if err := store.SaveLinks(t.Context(), links); err != nil {
				t.Fatal(err)
			}
		}
		hops = append(hops, seo.ResponseHop{Sequence: len(hops) + 1, Parent: len(hops), Try: 1, RequestURL: final, StatusCode: 200, ContentType: "text/html", Termination: "success"})
		if err := store.SaveAttempt(t.Context(), crawl.AttemptRecord{RunID: run.ID, RawURL: url, NormalizedURL: url, FinalURL: final, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: hops}); err != nil {
			t.Fatal(err)
		}
		coverage.Dispositions[final] = "evaluated"
	}
	if err := db.SaveCoverage(run.ID, coverage); err != nil {
		t.Fatal(err)
	}
	snap, err := LoadRunSnapshot(db, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestProfileReferenceCorpus(t *testing.T) {
	ids := func(dir string) []string {
		files, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		for i, f := range files {
			files[i] = strings.TrimSuffix(filepath.Base(f), ".json")
		}
		return files
	}
	profiles, fixtures := ids("../../profiles"), ids("../../testdata/profiles")
	if !slices.Equal(profiles, fixtures) {
		t.Fatalf("each profile needs a corresponding corpus: profiles %v, fixtures %v", profiles, fixtures)
	}
	for _, required := range []string{"commerce", "documentation", "local", "marketplace", "public-service", "publishing", "site-move"} {
		if !slices.Contains(profiles, required) {
			t.Errorf("missing reference profile %s", required)
		}
	}
	for _, id := range profiles {
		t.Run(id, func(t *testing.T) {
			p, err := config.ParseProfile(readProfileFixture(t, "../../profiles/"+id+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var corpus struct {
				Profile string
				Cases   []profileCase
			}
			if err := json.Unmarshal(readProfileFixture(t, "../../testdata/profiles/"+id+".json"), &corpus); err != nil || corpus.Profile != p.ID || p.ID != id {
				t.Fatalf("invalid corpus %v", err)
			}
			seen := map[string]bool{}
			for _, fixture := range corpus.Cases {
				if fixture.Name == "" || seen[fixture.Name] || len(fixture.Pages) == 0 {
					t.Fatal("each case requires a unique name and pages")
				}
				seen[fixture.Name] = true
				t.Run(fixture.Name, func(t *testing.T) {
					run := profileSnapshot(t, fixture)
					a, err := AuditProfile(run, p)
					if err != nil || a == nil || a.Status != fixture.Status || a.Incomplete {
						t.Fatalf("unexpected result %+v, %v", a, err)
					}
					state := fixture.Status
					if fixture.Name == "exception" {
						state = "excepted"
					}
					if fixture.Name == "negative" && fixture.Status != "fail" || (fixture.Name == "positive" || fixture.Name == "exception") && fixture.Status != "pass" {
						t.Fatal("unexpected outcome in named case")
					}
					match := slices.IndexFunc(a.Rows, func(r seo.ProfileCheck) bool {
						return r.State == state && (fixture.Check == "" || r.Check == fixture.Check)
					})
					if match < 0 {
						t.Fatalf("missing %s %s", state, fixture.Check)
					}
					if again, err := AuditProfile(run, p); err != nil || !reflect.DeepEqual(a, again) {
						t.Fatal("unstable replay")
					}
					if fixture.Name == "exception" {
						active := a.Rows[match].Exception
						if active == nil {
							t.Fatal("missing exception record")
						}
						run.CreatedAt = active.Expires + " 00:00:00"
						expired, err := AuditProfile(run, p)
						if err != nil || active.Expires == p.Expires && expired.Status != "expired" || active.Expires != p.Expires && (!slices.Contains(expired.Expired, *active) || expired.Status != "fail" || expired.Rows[match].State != "fail") {
							t.Fatalf("expired exception still applies %+v, %v", expired, err)
						}
					}
				})
			}
			if !seen["positive"] || !seen["negative"] || !seen["exception"] {
				t.Fatal("missing required cases")
			}
		})
	}
}

func TestProfileCoverageAndIndependentMeasurements(t *testing.T) {
	const key = "https://example.org/demo"
	p, err := config.ParseProfile([]byte(`{"version":1,"id":"custom","revision":"test","owner":"Editors","effective":"2026-01-01","expires":"2027-01-01","templates":[{"id":"one","path":"/demo","intent":"public","checks":["initial_axe","mobile_vitals","rendered_content"]}],"exceptions":[{"path":"/demo","check":"mobile_vitals","owner":"Editors","reason":"Pending launch","expires":"2026-12-31"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	run := report.RunSnapshot{RunID: 1, BaseURL: key, CreatedAt: "2026-05-01 00:00:00", CompletionReason: "exhausted", State: "completed", NormalizationVersion: normalize.Version}
	audit := func() *seo.ProfileAudit {
		a, err := AuditProfile(run, p)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := audit(); a.Status != "unknown" || a.Counts["unknown"] != 4 || a.Counts["excepted"] != 0 {
		t.Fatal(a)
	}
	run.Pages = []report.PageFact{{URL: key, ContentType: "text/html", StatusCode: 200}}
	run.Indexing = []seo.IndexingDecision{{URL: key, Index: "unrestricted"}}
	run.Experience = &report.ExperienceSummary{Scans: []report.ScannedState{{URL: key, State: "initial", PassedRules: 1}}, Field: []report.FieldAssessment{{FieldObservation: seo.FieldObservation{URL: key, Scope: "origin", FormFactor: "mobile"}, Result: "good"}}}
	run.Rendering = &report.RenderAudit{Pages: []seo.RenderObservation{{URL: key, Status: "unknown", Reason: "timeout"}}}
	if a := audit(); a.Counts["unknown"] != 2 || a.Counts["excepted"] != 0 {
		t.Fatal(a)
	}
	run.Experience.Field[0].Scope = "url"
	run.Rendering.Pages[0] = seo.RenderObservation{URL: key, Status: "observed", Reason: "unchanged", After: &seo.RenderSignals{TextBytes: 20}}
	if a := audit(); a.Status != "pass" || a.Counts["pass"] != 4 {
		t.Fatal(a)
	}
	run.Experience.Scans[0].Violations = 1
	if a := audit(); a.Status != "fail" {
		t.Fatal(a)
	}
	run.CreatedAt = "2027-01-01 00:00:00"
	if a := audit(); a.Status != "expired" || len(a.Rows) != 0 {
		t.Fatal(a)
	}
	run.CreatedAt = "2025-12-31 00:00:00"
	if a := audit(); a.Status != "not_yet_effective" {
		t.Fatal(a)
	}
	run.CreatedAt = "2026-01-01 00:00:00"
	run.Experience.Scans[0].Violations = 0
	run.CompletionReason = "budget"
	if a := audit(); a.Status != "unknown" || !strings.Contains(strings.Join(a.Limitations, ","), "incomplete_crawl") {
		t.Fatal(a)
	}
}

func TestProfileInitialAxeEvidence(t *testing.T) {
	const key = "https://example.org/docs/"
	p, err := config.ParseProfile([]byte(`{"version":1,"id":"docs","revision":"1","owner":"Editors","effective":"2026-01-01","expires":"2028-01-01","templates":[{"id":"guide","path":"/docs/","intent":"public","checks":["initial_axe"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	run := report.RunSnapshot{RunID: 1, BaseURL: key, CreatedAt: "2026-12-01 00:00:00", State: "completed", CompletionReason: "exhausted", NormalizationVersion: normalize.Version, Pages: []report.PageFact{{URL: key, ContentType: "text/html", StatusCode: 200}}, Indexing: []seo.IndexingDecision{{URL: key, Index: "unrestricted"}}}
	first := report.ScannedState{URL: key, State: "initial", PassedRules: 8, Violations: 2, NeedsReview: 3}
	second := report.ScannedState{URL: key, State: "initial", PassedRules: 9, Violations: 7, NeedsReview: 2}
	const both = "Initial scans 2 · violating node observations 9 · node observations needing human review 5"
	for _, tc := range []struct {
		scans           []report.ScannedState
		state, observed string
	}{
		{nil, "unknown", "no initial scan recorded"},
		{[]report.ScannedState{{URL: key, State: "modal", NeedsReview: 4}}, "unknown", "no initial scan recorded"},
		{[]report.ScannedState{first, second}, "fail", both},
		{[]report.ScannedState{second, first}, "fail", both},
		{[]report.ScannedState{first, {URL: key, State: "initial"}}, "fail", "Initial scans 2 · violating node observations 2 · node observations needing human review 3 · scans with no passed rules 1"},
		{[]report.ScannedState{{URL: key, State: "initial", PassedRules: 8, NeedsReview: 3}, {URL: key, State: "initial", PassedRules: 9, NeedsReview: 2}}, "unknown", "Initial scans 2 · node observations needing human review 5"},
		{[]report.ScannedState{{URL: key, State: "initial"}}, "unknown", "Initial scans 1 · scans with no passed rules 1"},
		{[]report.ScannedState{{URL: key, State: "initial", NeedsReview: 2}}, "unknown", "Initial scans 1 · nodes needing human review 2 · scans with no passed rules 1"},
		{[]report.ScannedState{{URL: key, State: "initial", NeedsReview: 1, Violations: 3}}, "fail", "3 violating nodes"},
		{[]report.ScannedState{{URL: key, State: "initial", PassedRules: 4}}, "pass", "Initial scans 1"},
	} {
		run.Experience = &report.ExperienceSummary{Scans: tc.scans}
		a, err := AuditProfile(run, p)
		if err != nil || len(a.Rows) != 2 || a.Rows[1].State != tc.state || a.Rows[1].Observed != tc.observed {
			t.Fatalf("wrong initial scan evidence %+v %v", a, err)
		}
	}
}

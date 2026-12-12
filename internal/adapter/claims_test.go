package adapter

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestClaimHistoryAndStoredWitnesses(t *testing.T) {
	const base = "https://example.org"
	db, err := storage.Open(filepath.Join(t.TempDir(), "claims.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("claim", "Claims", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, base+"/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	for i, date := range []string{"2025-12-31", "2026-01-01"} {
		cfg, _ := storage.MarshalConfig(&seo.RuntimeConfig{SourceRevision: fmt.Sprintf("release-%d", i), AcceptLanguage: []string{"fr-CA", "en-CA"}[i], SeedURL: base + "/", NormalizationVersion: normalize.Version})
		run, err := db.CreateRun(site.ID, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Conn().Exec("UPDATE runs SET state='completed',started_at=? WHERE id=?", date+" 09:00:00", run.ID); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/plans/", "/copy/"} {
			u := base + path
			price := "8"
			method := "annual survey"
			if path == "/plans/" && i == 1 {
				price = "18"
				method = "quarterly survey"
			}
			text := fmt.Sprintf(`<html lang=en><head><meta name="date" content="2025-08-01"><script type="application/ld+json">{"@context":"https://schema.org","@type":"Offer","@id":"#basic","name":"Basic","price":%s,"priceCurrency":"CAD"}</script></head><body><main><h1>Basic</h1><p>Starts at CAD %s per month with the <a href="/method/">%s</a>.</p><a href="/copy/">Other</a></main></body></html>`, price, price, method)
			doc, err := extract.NewHTMLExtractor().Extract(t.Context(), u, []byte(text))
			if err != nil {
				t.Fatal(err)
			}
			if err := db.InsertAttempts([]storage.URLAttempt{{RunID: run.ID, RawURL: u, NormalizedURL: u, FinalURL: u, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: u, ContentType: "text/html", StatusCode: 200, Termination: "success"}}}}); err != nil {
				t.Fatal(err)
			}
			blocks, _ := json.Marshal(doc.JSONLD)
			if _, err := db.InsertPages([]storage.SavedPage{{RunID: run.ID, RawURL: u, NormalizedURL: u, ContentType: "text/html", StatusCode: 200, Lang: "en", Indexing: &doc.Indexing, JSONLDJSON: string(blocks), Passages: doc.Passages}}); err != nil {
				t.Fatal(err)
			}
			for _, link := range doc.Links {
				if _, err := db.InsertLinks([]storage.Link{{RunID: run.ID, SourceURL: u, TargetURL: link.URL, AnchorText: link.AnchorText, IsInternal: true}}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	ro, err := storage.OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	snap, err := LoadRunSnapshot(ro, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	plan := `{"version":1,"history":[1],"claims":[{"id":"price","owner":"Pricing editor","retest":"Re-crawl both pages","subject":"Basic","locale":"en","urls":["/plans/","/copy/","/missing/"],"revisions":[
	{"from":"2025-01-01","value":"CAD 8","unit":"per month","qualifier":"starts at","method":"annual survey","source":"/method/","entity":{"type":"Offer","id":"#basic","fields":{"price":"8","priceCurrency":"CAD"}}},
	{"from":"2026-01-01","value":"CAD 18","unit":"per month","qualifier":"starts at","method":"quarterly survey","source":"/method/","entity":{"type":"Offer","id":"#basic","fields":{"price":"18","priceCurrency":"CAD"}}}]}]}`
	a, err := AuditClaims(ro, snap, []byte(plan))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := AuditClaims(ro, snap, []byte(plan)); err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("claim audit changed on replay")
	}
	if len(a.Runs) != 2 || a.Runs[0].RequestedLanguage != "fr-CA" || a.Runs[1].SourceRevision != "release-1" || !reflect.DeepEqual(a.CurrentCounts, map[string]int{"matched": 1, "stale": 1, "unknown": 1}) {
		t.Fatalf("unexpected history %+v", a)
	}
	rows := a.Claims[0].Observations
	if len(rows) != 6 || rows[0].State != "matched" || rows[0].HTMLLanguage != "en" || rows[1].State != "matched" || rows[2].State != "unknown" {
		t.Fatalf("unexpected initial assessments %+v", rows)
	}
	current, stale := rows[3], rows[4]
	if current.Entity == nil || current.Entity.State != "matched" || current.SourceLink != "passage" || current.Witness.SourceDate != "2025-08-01" || !slices.Equal(current.VariantLinks, []string{base + "/copy/"}) || !slices.Contains(current.Changes, "approval") || !slices.Contains(current.Changes, "entity_evidence") {
		t.Fatalf("bad claim context %+v", current)
	}
	if stale.Entity.State != "earlier_revision" || stale.Entity.OlderFrom != "2025-01-01" || stale.Older == nil || stale.Older.Hash == "" || !strings.Contains(stale.Older.Text, "CAD 8") || !slices.Contains(stale.Reasons, "missing_method") || !slices.Contains(stale.Changes, "assessment") {
		t.Fatalf("lost stale evidence %+v", stale)
	}
	for _, v := range []string{report.ClaimsMarkdown(a), string(report.ClaimsHTML(a))} {
		for _, term := range []string{"Pricing editor", "Re-crawl both pages", "quarterly survey", "annual survey", "CAD 8", stale.Older.Hash, "missing_method", "earlier_revision", "release-1"} {
			if !strings.Contains(v, term) {
				t.Fatalf("missing evidence %s", term)
			}
		}
	}
	for _, h := range []string{"[2]", "[99]", "[2,1]"} {
		if _, err := AuditClaims(ro, snap, []byte(strings.Replace(plan, "[1]", h, 1))); err == nil {
			t.Fatal("accepted invalid history")
		}
	}
	bad := snap
	bad.SiteID++
	if _, err := AuditClaims(ro, bad, []byte(plan)); err == nil {
		t.Fatal("accepted a different site")
	}
	bad = snap
	bad.NormalizationVersion = "legacy"
	if _, err := AuditClaims(ro, bad, []byte(plan)); err == nil {
		t.Fatal("accepted incompatible identities")
	}
	if _, err := db.Conn().Exec("DROP TABLE page_passages"); err != nil {
		t.Fatal(err)
	}
	a, err = AuditClaims(ro, snap, []byte(plan))
	if err != nil || a.CurrentCounts["unknown"] != 3 {
		t.Fatalf("legacy missing facts: %+v %v", a, err)
	}
}

func TestClaimPhrasesRequireSingleScopedPassage(t *testing.T) {
	claim := seo.ApprovedClaim{Subject: "Survey", Locale: "en", Revisions: []seo.ClaimRevision{
		{From: "2025-01-01", Until: "2026-01-01", Value: "8", Unit: "people", Method: "phone", Version: "v1", Qualifier: "at least"},
		{From: "2026-01-01", Until: "2026-06-01", Value: "8", Unit: "people", Method: "online", Version: "v2", Qualifier: "at least"},
	}}
	if activeRevision(claim, "2026-06-01") != -1 || activeRevision(claim, "2026-01-01") != 1 {
		t.Fatal("date window boundary")
	}
	p := func(text string) seo.Passage { return seo.Passage{Order: 1, Locale: "en", Text: text} }
	fresh := p("Survey online v2, at least 8 people.")
	old := p("Survey phone v1, at least 8 people.")
	hidden := fresh
	hidden.Excluded = true
	translated := fresh
	translated.Locale = "fr"
	for _, tc := range []struct {
		state, reason string
		items         []seo.Passage
		truncated     bool
		limit         *int
	}{
		{"matched", "", []seo.Passage{fresh}, false, nil},
		{"stale", "earlier_revision_observed", []seo.Passage{old}, false, nil},
		{"mixed", "both_revisions_observed", []seo.Passage{fresh, old}, false, nil},
		{"review", "missing_unit", []seo.Passage{p("Survey at least 8 online v2"), p("Survey people")}, false, nil},
		{"review", "missing_qualifier", []seo.Passage{p("Survey online v2, 8 people.")}, false, nil},
		{"review", "missing_value", []seo.Passage{p("Survey online v2, at least 18 people.")}, false, nil},
		{"review", "missing_value", []seo.Passage{p("Survey online v2, at least 8.5 people.")}, false, nil},
		{"review", "missing_version", []seo.Passage{p("Survey online v21, at least 8 people.")}, false, nil},
		{"unknown", "truncated_passages", []seo.Passage{old}, true, nil},
		{"unknown", "subject_unobserved", []seo.Passage{p("Poll online v2, at least 8 people.")}, false, nil},
		{"unknown", "no_eligible_passage", []seo.Passage{hidden}, false, nil},
		{"unknown", "no_eligible_passage", []seo.Passage{fresh}, false, new(5)},
		{"unknown", "locale_unobserved", []seo.Passage{translated}, false, nil},
	} {
		row := seo.ClaimObservation{State: "unknown"}
		claimPassageMatches(&row, claim, 1, &seo.PassageSet{Items: tc.items, Truncated: tc.truncated}, tc.limit)
		if row.State != tc.state || tc.reason != "" && !slices.Contains(row.Reasons, tc.reason) {
			t.Fatalf("%s/%s: got %+v", tc.state, tc.reason, row)
		}
	}
}

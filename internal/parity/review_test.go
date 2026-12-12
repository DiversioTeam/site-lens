package parity

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const fixtureOrigin = "https://example.org"

func fixture(t *testing.T) (*storage.DB, report.RunSnapshot, []byte) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := db.CreateProject("audit", "Audit", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(p.ID, fixtureOrigin+"/", "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/product/", "/pricing/", "/calculator/", "/evidence/"} {
		body, err := os.ReadFile("../../testdata/retrieval/site" + path + "index.html")
		if err != nil {
			t.Fatal(err)
		}
		u := fixtureOrigin + path
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), u, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.InsertPages([]storage.SavedPage{{RunID: run.ID, RawURL: u, NormalizedURL: u, StatusCode: 200, ContentType: "text/html", Lang: doc.Lang, CanonicalURL: doc.CanonicalURL, Title: doc.Title, Indexing: &doc.Indexing, Passages: doc.Passages}}); err != nil {
			t.Fatal(err)
		}
		if err = db.InsertAttempts([]storage.URLAttempt{{RunID: run.ID, RawURL: u, NormalizedURL: u, FinalURL: u, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: []seo.ResponseHop{{StatusCode: 200, RequestURL: u, ContentType: "text/html", Sequence: 1, Try: 1, Termination: "success"}}}}); err != nil {
			t.Fatal(err)
		}
		for _, l := range doc.Links {
			if _, err = db.InsertLinks([]storage.Link{{RunID: run.ID, SourceURL: u, TargetURL: l.URL, AnchorText: l.AnchorText, IsInternal: true}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = db.SetRunState(run.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	ro, err := storage.OpenReadOnly(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ro.Close() })
	snap, err := adapter.LoadRunSnapshot(ro, run.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := os.ReadFile("../../testdata/parity/recording.json")
	if err != nil {
		t.Fatal(err)
	}
	return ro, snap, plan
}

func TestParityRecordedChannels(t *testing.T) {
	db, snap, raw := fixture(t)
	a, err := Review(db, snap, raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"match", "mismatch", "match", "unknown", "unknown", "unsupported"}
	if len(a.Rows) != len(want) {
		t.Fatalf("wrong record count %+v", a)
	}
	for i, state := range want {
		if a.Rows[i].State != state {
			t.Fatalf("record %d, want %s, got %+v", i, state, a.Rows[i])
		}
	}
	md := a.Rows[0]
	if md.Source != fixtureOrigin+"/product/" || md.RecordedAt != "2026-12-11T12:00:00Z" || md.MatchedLinks != 1 || md.Matched != 3 || len(md.Witnesses) != 3 || md.Witnesses[0].PassageHash == "" {
		t.Fatalf("lost evidence %+v", md)
	}
	if a.Counts["search"]["mismatch"] != 1 || a.Counts["search"]["unknown"] != 1 || a.Rows[1].Rank != 1 || !slices.Contains(a.Rows[4].Reasons, "insufficient_passage_coverage") {
		t.Fatal("lost uncertainty")
	}
	again, err := Review(db, snap, raw)
	if err != nil || !reflect.DeepEqual(a, again) {
		t.Fatal("unstable offline review")
	}
	encoded, _ := json.Marshal(a)
	for _, s := range []string{Markdown(a), string(HTML(a)), string(encoded)} {
		if strings.Contains(s, "Confidential example") || strings.Contains(s, "per year") || !strings.Contains(s, "Pulse check-ins") || !strings.Contains(s, "2026-12-11") || !strings.Contains(s, "unsupported") || !strings.Contains(s, "unavailable") {
			t.Fatal("unverified or excluded text escaped, or source evidence missing")
		}
	}
}

func TestParityNoImpliedSupportOrURLMining(t *testing.T) {
	db, snap, raw := fixture(t)
	var in plan
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	start := in.Records[0]
	for name, tc := range map[string]struct {
		change func(*record)
		state  string
	}{
		"no variation":      {func(r *record) { r.Vary = "Accept-Encoding" }, "unknown"},
		"canonical":         {func(r *record) { r.Canonical = "/pricing/" }, "mismatch"},
		"wrong language":    {func(r *record) { r.Locale = "fr-CA" }, "unknown"},
		"unvisited":         {func(r *record) { r.URL = "/unseen/" }, "unknown"},
		"dead":              {func(r *record) { r.Text = ""; r.Status = 410 }, "mismatch"},
		"outage":            {func(r *record) { r.Text = ""; r.Status = 503 }, "unknown"},
		"challenge":         {func(r *record) { r.Text = "# Verify you are human" }, "unknown"},
		"wrong type":        {func(r *record) { r.ContentType = "text/html" }, "mismatch"},
		"unknown link":      {func(r *record) { r.Text = "[Review plan details.](/missing/)" }, "unknown"},
		"prose":             {func(r *record) { r.Text = "Review plan details. https://example.org/pricing/" }, "unsupported"},
		"metadata":          {func(r *record) { r.Text = "url: https://example.org/pricing/" }, "unsupported"},
		"front matter":      {func(r *record) { r.Text = "---\ntitle: Pulse check-ins\n---" }, "unsupported"},
		"html":              {func(r *record) { r.Text = "<script>unsafe</script>" }, "unsupported"},
		"code":              {func(r *record) { r.Text = "    [Review plan details.](/pricing/)" }, "unsupported"},
		"relative":          {func(r *record) { r.Text = "[Review plan details.](../../pricing/)" }, "unsupported"},
		"other origin":      {func(r *record) { r.Text = "[Review plan details.](https://outside.example/pricing/)" }, "unsupported"},
		"numeric substring": {func(r *record) { r.Text = "CAD 80 per employee per month" }, "mismatch"},
	} {
		t.Run(name, func(t *testing.T) {
			r := start
			tc.change(&r)
			data, _ := json.Marshal(plan{Version: 1, RunID: 1, Records: []record{r}})
			got, err := Review(db, snap, data)
			if err != nil || got.Rows[0].State != tc.state {
				t.Fatalf("want %s: %+v, %v", tc.state, got, err)
			}
			if tc.state == "unsupported" && got.Rows[0].MatchedLinks != 0 {
				t.Fatal("inferred links from unsupported markup")
			}
		})
	}
	snap.Pages = slices.Clone(snap.Pages)
	for i := range snap.Pages {
		snap.Pages[i].NoSnippet = true
	}
	got, err := Review(db, snap, raw)
	if err != nil || got.Rows[0].State != "unknown" || len(got.Rows[0].Witnesses) > 0 || got.Rows[0].Reasons[0] != "target_restricted" {
		t.Fatal("restricted evidence counted")
	}
}

func TestParityStrictBinding(t *testing.T) {
	base, _ := url.Parse(fixtureOrigin + "/")
	raw, err := os.ReadFile("../../testdata/parity/recording.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range [][2]string{
		{`"version": 1`, `"version": 2`}, {`"version": 1`, `"version": 1, "version": 1`}, {`"run_id": 1`, `"run_id": 2`}, {`"rank": 1`, `"rank": 0`},
		{`"locale": "en"`, `"locale": null`}, {`"source": "/search/"`, `"source": "//outside.example/path"`},
		{`"/product/"`, `"https://outside.example/product/"`}, {`"/product/"`, `"/product/?token=sensitive"`},
		{`"channel": "markdown"`, `"channel":"markdown","command":"run"`}, {`"unavailable": true`, `"unavailable":true,"text":"invented"`},
		{`2026-12-11T12:00:00Z`, `2026-12-11`},
	} {
		testRaw := bytes.Replace(raw, []byte(test[0]), []byte(test[1]), 1)
		if _, err := parse(testRaw, 1, base); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("accepted unsafe record %s", test[0])
		}
	}
	if _, err := parse(append(raw, '{', '}'), 1, base); err == nil {
		t.Fatal("accepted trailing data")
	}
	if _, err := parse(bytes.Repeat([]byte(" "), 4<<20+1), 1, base); err == nil {
		t.Fatal("accepted oversized input")
	}
	for _, amount := range []string{"18 CAD", "8.50 CAD", "8,000 CAD"} {
		if wholePhrase(amount, "8") {
			t.Fatal("partial amount matched")
		}
	}
}

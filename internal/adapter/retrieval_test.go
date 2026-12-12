package adapter

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const pricePanel = `{"version":1,"questions":[
 {"id":"price","split":"holdout","locale":"en","query":"employee price","paraphrases":["monthly rate","annual quote","missing entry"],"primary":"https://example.com/pricing","acceptable":["https://example.com/product"],"evidence":["CAD 8","per employee per month"],"unacceptable":["CAD 18"],"fresh_after":"2026-09-01"},
 {"id":"unsupported","split":"holdout","locale":"en","query":"asteroid warranty","abstain":true},
 {"id":"training","split":"development","locale":"en","query":"calculator","primary":"https://example.com/calculator","evidence":["calculator"]}
]}`

const priceRecords = `{"version":1,"source":"synthetic","recorded_at":"2026-12-11T00:00:00Z","responses":[
 {"id":"price","query":"employee price","results":[
  {"url":"https://example.com/calculator","snippet":"Employee price calculator"},
  {"url":"https://example.com/product","snippet":"CAD 8 per employee per month"},
  {"url":"https://example.com/pricing","snippet":"CAD 18 per employee per month"}]},
 {"id":"price","query":"monthly rate","results":[{"url":"https://example.com/pricing","snippet":"CAD 8 per employee per month"}]},
 {"id":"price","query":"annual quote","results":[{"url":"https://example.com/calculator","snippet":"Fallback","fallback":true}]},
 {"id":"unsupported","query":"asteroid warranty","results":[]}
]}`

func setupRetrieval(t *testing.T) (*storage.DB, int64) {
	t.Helper()
	db, id := setupIssueRunnerRun(t, "retrieval")
	t.Cleanup(func() { db.Close() })
	var attempts []storage.URLAttempt
	for _, tc := range []struct{ path, html, date string }{
		{"calculator", "<p>Employee price calculator</p>", "2026-11-01"},
		{"pricing", "<p>Monthly rate and employee price from CAD 8 per employee per month</p>", "2026-01-01"},
		{"product", "<p>From CAD 8 per employee per month</p>", "2026-10-01"},
		{"hidden", "<p data-nosnippet>asteroid warranty</p>", "2026-10-01"},
		{"excluded", "<p>asteroid warranty</p>", "2026-10-01"},
	} {
		url := "https://example.com/" + tc.path
		body := `<html lang="en"><head><meta property="article:modified_time" content="` + tc.date + `"></head><body>` + tc.html + `</body></html>`
		page, err := extract.NewHTMLExtractor().Extract(context.Background(), url, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := NewCrawlStore(db).SavePage(context.Background(), crawl.PageRecord{RunID: id, RawURL: url, NormalizedURL: url, StatusCode: 200, ContentType: "text/html", Lang: "en", Passages: page.Passages, Indexing: page.Indexing}); err != nil || !ok {
			t.Fatalf("save page %s: %v", url, err)
		}
		hop := seo.ResponseHop{Sequence: 1, Try: 1, RequestURL: url, StatusCode: 200, Termination: "success", ContentType: "text/html"}
		if tc.path == "excluded" {
			hop.RobotsTags = []string{"nosnippet"}
		}
		attempts = append(attempts, storage.URLAttempt{RunID: id, RawURL: url, NormalizedURL: url, FinalURL: url, AttemptNumber: 1, StatusCode: intPtr(200), ContentType: "text/html", Hops: []seo.ResponseHop{hop}})
	}
	if err := db.InsertAttempts(attempts); err != nil {
		t.Fatal(err)
	}
	return db, id
}

func TestBenchmarkRetrievalWithParaphrasesAndRecording(t *testing.T) {
	db, id := setupRetrieval(t)
	got, err := BenchmarkRetrieval(db, id, []byte(pricePanel), []byte(priceRecords), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage.Indexed != 3 || got.Coverage.Excluded != 2 || len(got.Results) != 3 {
		t.Fatalf("coverage = %+v, methods = %d", got.Coverage, len(got.Results))
	}
	for _, result := range got.Results {
		if result.Split != "holdout" || len(result.Trials) != 5 || result.Metrics.CorrectAbstention == nil || *result.Metrics.CorrectAbstention != 1 {
			t.Fatalf("unexpected split or abstention: %+v", result)
		}
	}
	exact := got.Results[0].Trials[0]
	if exact.PrimaryRank != 2 || exact.AcceptedRank != 2 || exact.EvidenceRank != 0 {
		t.Fatalf("stale exact match = %+v", exact)
	}
	if got.Results[1].Trials[0].AcceptedRank == 0 {
		t.Fatal("BM25 missed approved page")
	}
	row := got.Results[2]
	first := row.Trials[0]
	if first.PrimaryRank != 3 || first.AcceptedRank != 2 || first.EvidenceRank != 2 || first.Top[1].Passage == nil || first.Top[1].Passage.SourceDate != "2026-10-01" {
		t.Fatalf("wrong first source with valid alternative = %+v", first)
	}
	m := row.Metrics
	// Three available answerable trials with accepted ranks 2, 1 and miss.
	// One of these has a supported, current quote. The fourth available
	// trial is an abstention, and an absent recording is unavailable.
	if m.Available != 4 || m.Answerable != 3 || m.Evaluable != 3 || *m.Availability != 0.8 || *m.HitAt1 != 1.0/3 || *m.HitAt3 != 2.0/3 || *m.MRR != 0.5 || *m.EvidenceCompleteness != 1.0/3 || *m.PrimaryAt1 != 1.0/3 {
		t.Fatalf("metrics = %+v", m)
	}
	reasons := map[string]bool{}
	for _, v := range got.Review {
		reasons[v.Reason] = true
	}
	for _, reason := range []string{"unacceptable_claim", "stale_source", "competing_destination", "recording_unavailable", "fallback_snippet", "unsupported_answer"} {
		if !reasons[reason] {
			t.Errorf("missing reason %q: %v", reason, reasons)
		}
	}
	if !strings.Contains(report.RetrievalMarkdown(got), "CAD 8 per employee per month") {
		t.Fatal("supporting quote absent")
	}
	second, err := BenchmarkRetrieval(db, id, []byte(pricePanel), []byte(priceRecords), "holdout")
	if err != nil || !reflect.DeepEqual(got, second) {
		t.Fatalf("nondeterministic replay, err=%v", err)
	}
	all, err := BenchmarkRetrieval(db, id, []byte(pricePanel), nil, "all")
	if err != nil || len(all.Results) != 4 || all.Results[2].Split != "development" || len(all.Results[2].Trials) != 1 {
		t.Fatalf("mixed splits: %+v, %v", all, err)
	}
}

func TestBenchmarkLegacyEvidenceUnavailable(t *testing.T) {
	db, id := setupRetrieval(t)
	if _, err := db.Conn().Exec("DROP TABLE page_passages"); err != nil {
		t.Fatal(err)
	}
	got, err := BenchmarkRetrieval(db, id, []byte(pricePanel), []byte(priceRecords), "holdout")
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage.Unknown != 5 || got.Results[0].Metrics.Available != 0 || got.Results[1].Metrics.MRR != nil || got.Results[2].Metrics.EvidenceCompleteness != nil || got.Results[2].Metrics.HitAt1 == nil {
		t.Fatalf("legacy results %+v", got)
	}
	if containsPhrase("18 CAD", "8 CAD") || containsPhrase("CAD 80", "CAD 8") || containsPhrase("CAD 8.95", "CAD 8") || containsPhrase("1,008 CAD", "008 CAD") {
		t.Fatal("matched partial price")
	}
}

func TestContainsPhraseCandidateBoundaries(t *testing.T) {
	for _, tc := range []struct {
		text, phrase string
		want         bool
	}{
		{"88", "8", false},
		{"188", "8", false},
		{"8.8", "8", false},
		{"8,8", "8", false},
		{"testtest", "test", false},
		{"ÉTÉété", "été", false},
		{"８.８", "８", false},
		{"88 and 8.8, then 8 CAD", "8", true},
		{"testtest (TEST)", "test", true},
		// The second occurrence starts inside the rejected first occurrence.
		{"xtea tea tea", "tea tea", true},
		{"xété été\tÉTÉ", "été été", true},
	} {
		if got := containsPhrase(tc.text, tc.phrase); got != tc.want {
			t.Errorf("containsPhrase(%q, %q) = %t, want %t", tc.text, tc.phrase, got, tc.want)
		}
	}
}

func TestRecordedEvidenceRejectsRepeatedDigits(t *testing.T) {
	const url = "https://example.org/price"
	q := seo.Question{ID: "price", Query: "price", Locale: "en", Primary: url, Evidence: []string{"8"}}
	const text = "The price is 88 CAD"
	c := retrievalCorpus{
		known:   map[string]bool{url: true},
		sources: map[string][]candidate{url: {{url: url, passage: &seo.Passage{Text: text, Locale: q.Locale}}}},
		recordings: map[analytics.QueryKey]seo.RecordedSearch{
			{ID: q.ID, Query: q.Query}: {Results: []seo.RecordedHit{{URL: url, Snippet: text}}},
		},
	}
	var result report.RetrievalReport
	trial, err := c.assess(&result, "recorded", q, q.Query)
	if err != nil || trial.EvidenceRank != 0 || trial.PhraseOnlyRank != 0 || len(trial.Top) != 1 || trial.Top[0].Supported {
		t.Fatalf("accepted the wrong price: %+v, err=%v", trial, err)
	}
	if len(result.Review) == 0 || result.Review[0].Reason != "missing_required_phrase" {
		t.Fatalf("wrong reason: %+v", result.Review)
	}
}

func TestRecordedPhraseOnlyReviewKeepsStrictScores(t *testing.T) {
	db, id := setupRetrieval(t)
	// A paraphrase with the approved phrases still lacks a contiguous quote.
	data := strings.Replace(priceRecords, `"snippet":"CAD 8 per employee per month"`, `"snippet":"The rate per employee per month starts at CAD 8."`, 1)
	got, err := BenchmarkRetrieval(db, id, []byte(pricePanel), []byte(data), "holdout")
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range got.Results[:2] {
		for _, trial := range method.Trials {
			if trial.PhraseOnlyRank != 0 {
				t.Fatalf("local retrieval was relabelled: %+v", trial)
			}
		}
	}
	recorded := got.Results[2]
	trial := recorded.Trials[0]
	hit := trial.Top[1]
	if trial.PhraseOnlyRank != 2 || hit.PhraseOnlyPassage == nil || hit.PhraseOnlyPassage.Text != "From CAD 8 per employee per month" ||
		hit.PhraseOnlyPassage.Hash == "" || hit.Supported || hit.Passage != nil || trial.EvidenceRank != 0 {
		t.Fatalf("overlap escaped the review-only lane: %+v", trial)
	}
	m := recorded.Metrics
	if *m.EvidenceCompleteness != 0 || m.Evaluable != 3 || *m.MRR != 0.5 || *m.HitAt3 != 2.0/3 {
		t.Fatalf("overlap changed scores: %+v", m)
	}
	md := report.RetrievalMarkdown(got)
	for _, s := range []string{"Phrase overlap for human review", hit.Snippet, hit.PhraseOnlyPassage.Text, "Reviewer-flagged wording", "no evidence credit"} {
		if !strings.Contains(md, s) {
			t.Fatalf("missing %q in markdown", s)
		}
	}
}

func TestRecordedPhraseOnlyRequiresEligiblePassage(t *testing.T) {
	const url = "https://example.org/product"
	const snippet = "Our current rate is CAD 8 per employee per month."
	valid := seo.Passage{Text: "From CAD 8 per employee per month", Locale: "en", SourceDate: "2026-10-30"}
	type change func(*seo.Passage)
	with := func(f change) seo.Passage { p := valid; f(&p); return p }
	for _, tc := range []struct {
		name       string
		snippet    string
		passages   []seo.Passage
		wantReason string
	}{
		{"missing required phrase", "Prices from CAD 8", []seo.Passage{valid}, "missing_required_phrase"},
		{"numeric near miss", "Our plan costs CAD 80 per employee per month", []seo.Passage{valid}, "missing_required_phrase"},
		{"forbidden snippet", snippet + " It used to cost CAD 18.", []seo.Passage{valid}, "unacceptable_claim"},
		{"forbidden source", snippet, []seo.Passage{with(func(p *seo.Passage) { p.Text += " or CAD 18" })}, "missing_quote"},
		{"fallback", snippet, []seo.Passage{valid}, "fallback_snippet"},
		{"different locale", snippet, []seo.Passage{with(func(p *seo.Passage) { p.Locale = "fr" })}, "missing_quote"},
		{"stale source", snippet, []seo.Passage{with(func(p *seo.Passage) { p.SourceDate = "2024-01-01" })}, "stale_source"},
		{"undated source", snippet, []seo.Passage{with(func(p *seo.Passage) { p.SourceDate = "" })}, "source_date_unknown"},
		{"excluded", snippet, []seo.Passage{with(func(p *seo.Passage) { p.Excluded = true })}, "missing_quote"},
		{"unapproved source", snippet, []seo.Passage{valid}, "competing_destination"},
		{"split phrases", snippet, []seo.Passage{with(func(p *seo.Passage) { p.Text = "Cost is CAD 8" }), with(func(p *seo.Passage) { p.Text = "Price per employee per month" })}, "missing_quote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := seo.Question{ID: "price", Query: "plan price", Split: "holdout", Locale: "en", Primary: url, FreshAfter: "2026-01-01", Evidence: []string{"CAD 8", "per employee per month"}, Unacceptable: []string{"CAD 18"}}
			if tc.name == "unapproved source" {
				q.Primary = "https://example.org/pricing"
			}
			c := retrievalCorpus{known: map[string]bool{url: true, q.Primary: true}, sources: map[string][]candidate{}, recordings: map[analytics.QueryKey]seo.RecordedSearch{
				{ID: q.ID, Query: q.Query}: {Results: []seo.RecordedHit{{URL: url, Snippet: tc.snippet, Fallback: tc.name == "fallback"}}},
			}}
			for i := range tc.passages {
				c.sources[url] = append(c.sources[url], candidate{url: url, passage: &tc.passages[i]})
			}
			var result report.RetrievalReport
			trial, err := c.assess(&result, "recorded", q, q.Query)
			if err != nil || trial.PhraseOnlyRank != 0 || trial.EvidenceRank != 0 || trial.Top[0].PhraseOnlyPassage != nil || trial.Top[0].Supported {
				t.Fatalf("unexpected support: %+v, err=%v", trial, err)
			}
			if len(result.Review) == 0 || result.Review[0].Reason != tc.wantReason {
				t.Fatalf("review = %+v, want %s", result.Review, tc.wantReason)
			}
		})
	}
}

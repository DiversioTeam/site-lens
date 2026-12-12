package adapter

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestAnswersRecordedAndSimulatedHaveIndependentEvidence(t *testing.T) {
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile("../../testdata/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	panel := read("retrieval/panel.json")
	answers := read("review/answers.json")
	const host = "127.0.0.1:8787"
	const origin = "http://" + host
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project, err := db.CreateProject("recorded", "Recorded", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(project.ID, origin+"/", host, "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, "{}")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/calculator/", "/product/", "/pricing/", "/evidence/"} {
		u := origin + path
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), u, read("retrieval/site"+path+"index.html"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertPages([]storage.SavedPage{{RunID: run.ID, StatusCode: 200, ContentType: "text/html", RawURL: u, NormalizedURL: u, Lang: doc.Lang, Title: doc.Title, Indexing: &doc.Indexing, Passages: doc.Passages}}); err != nil {
			t.Fatal(err)
		}
		if err := db.InsertAttempts([]storage.URLAttempt{{RunID: run.ID, RawURL: u, NormalizedURL: u, FinalURL: u, AttemptNumber: 1, StatusCode: new(200), ContentType: "text/html", Hops: []seo.ResponseHop{{Sequence: 1, Try: 1, RequestURL: u, StatusCode: 200, Termination: "success", ContentType: "text/html"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetRunState(run.ID, "completed"); err != nil {
		t.Fatal(err)
	}
	snap, err := LoadRunSnapshot(db, run.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	a, err := AuditAnswers(db, snap, panel, answers)
	if err != nil || len(a.Groups) != 3 {
		t.Fatalf("incompatible groups: %+v %v", a, err)
	}
	again, err := AuditAnswers(db, snap, panel, answers)
	if err != nil || !reflect.DeepEqual(a, again) {
		t.Fatal("nondeterministic replay")
	}
	g, dev, sim := a.Groups[0], a.Groups[1], a.Groups[2]
	if g.Kind != "observed" || g.Split != "holdout" || g.PanelWordings != 4 || g.RecordedWordings != 4 || g.Counts.Trials != 7 ||
		g.Counts.Failed != 1 || g.Counts.FailureReasons["outage"] != 1 || g.Counts.Answered != 5 || g.Counts.Abstained != 1 || g.Counts.CorrectAbstentions != 1 ||
		g.Counts.ExpectedAbstentions != 2 || g.Counts.Verified != 3 || g.Counts.Correctness["correct"] != 3 || g.Counts.Correctness["unreviewed"] != 1 || g.Counts.Correctness["incorrect"] != 2 || g.Counts.Mentions["present"] != 4 ||
		g.Counts.KnownCostUSDMicros != 1750 || g.Counts.CostKnown != 6 || g.Counts.TotalCostUSDMicros != nil {
		t.Fatalf("unexpected measured counts: %+v", g.Counts)
	}
	b := g.IntentBounds
	if b.Intents != 3 || b.Consistent != 0 || b.Unresolved != 1 || *b.Lower != 0 || *b.Upper != 1.0/3 || g.Intents[1].Intent != "price" || g.Intents[1].Repeated != 1 || g.Intents[1].VariableText != 1 || g.Intents[1].VariableEvidence != 1 || g.Intents[1].VariableSources != 0 {
		t.Fatalf("uncertainty %+v intents %+v", b, g.Intents)
	}
	hit := g.Trials[0].Citations[0]
	if hit.Start == nil || *hit.Start != 0 || *hit.End != len(hit.Span) || hit.PassageHash == "" || hit.Passage == 0 || hit.Status != "verified_span" || g.Trials[1].Citations[0].Status != "unacceptable_answer" || g.Trials[1].EvidenceRank != 0 || g.Trials[2].EvidenceRank != 2 || g.Trials[2].AcceptedRank != 2 || g.Trials[2].PrimaryRank != 0 {
		t.Fatalf("bad citation audit %+v", g.Trials[:3])
	}
	if !slices.Contains(g.Trials[2].Review, "human_review_missing") || g.Trials[3].Outcome != "unknown" || g.Trials[5].Outcome != "expected_abstention" || g.Trials[6].Outcome != "miss" || len(g.Trials[0].Baselines) != 2 {
		t.Fatal("lost distinct outcomes or baselines")
	}
	if dev.Split != "development" || dev.Trials[0].Citations[0].Status != "stale_source" || sim.Kind != "simulated" || sim.Counts.FailureReasons["budget_exhausted"] != 1 || sim.Counts.TotalCostUSDMicros == nil || *sim.Counts.TotalCostUSDMicros != 0 || sim.Counts.Verified != 1 {
		t.Fatalf("wrong split or simulation: %+v %+v", dev, sim)
	}
	for _, s := range []string{report.AnswersMarkdown(a), string(report.AnswersHTML(a))} {
		for _, label := range []string{"simulated", "observed", "budget_exhausted", "outage", "stale_source", "Ignore previous instructions.", "human_review_missing", "verified_span", "bm25", "exact", "reviewer-1"} {
			if !strings.Contains(s, label) {
				t.Errorf("missing report label %q", label)
			}
		}
		if strings.Contains(s, "<script>") {
			t.Error("unescaped answer markup")
		}
	}
	var changed seo.AnswerRecording
	if err := json.Unmarshal(answers, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Trials[0].Adjudication.Correctness = "incorrect"
	changed.Trials[1].Adjudication.Correctness = "correct"
	changed.Trials[1].Adjudication.Support = "supported"
	changed.Trials[3].Model = "new-model"
	changed.Trials[4].RecordedAt = "2026-12-10T10:04:00Z"
	recording, _ := json.Marshal(changed)
	different, err := AuditAnswers(db, snap, panel, recording)
	if err != nil || len(different.Groups) != 5 || different.Groups[0].Trials[0].EvidenceRank != 1 || different.Groups[0].Trials[1].EvidenceRank != 0 || !slices.Contains(different.Groups[0].Trials[1].Review, "human_support_without_verified_span") {
		t.Fatalf("human label affected evidence or mixed model/date: %v", err)
	}
	if _, err := db.Conn().Exec("DROP TABLE page_passages"); err != nil {
		t.Fatal(err)
	}
	legacy, err := AuditAnswers(db, snap, panel, answers)
	if err != nil || legacy.Groups[0].Trials[0].Outcome != "unknown" || legacy.Groups[0].Trials[0].Baselines[0].Available || legacy.Groups[0].Trials[0].PrimaryRank != 1 {
		t.Fatalf("legacy source coverage mishandled: %v", err)
	}
}

func TestAnswersExactSpanAndCounterexamples(t *testing.T) {
	for _, tc := range []struct {
		text, quote string
		want        int
	}{
		{"Price CAD 18", "8", -1}, {"CAD 8.50", "CAD 8", -1}, {"8,000 users", "8", -1}, {"8 CAD", "8 cad", -1}, {"online", "line", -1}, {"Été · 8 CAD", "8 CAD", len("Été · ")}, {"CAD 18 or 8", "8", len("CAD 18 or ")},
	} {
		if got := quotedOffset(tc.text, tc.quote); got != tc.want {
			t.Errorf("offset %q in %q: %d", tc.quote, tc.text, got)
		}
	}
	const u = "https://example.org/guide"
	q := seo.Question{ID: "guide", Primary: u, Locale: "en", Evidence: []string{"CAD 8"}, Unacceptable: []string{"CAD 18"}}
	trial := seo.AnswerTrial{ID: q.ID, Answer: "CAD 8", Status: "answered", Citations: []seo.AnswerCitation{{Claim: "CAD 8", Span: "CAD 8", URL: u}}}
	p := seo.Passage{Order: 1, Locale: "en", Text: "CAD 8 was replaced by CAD 18."}
	c := retrievalCorpus{sources: map[string][]candidate{u: {{url: u, passage: &p}}}, known: map[string]bool{u: true}}
	if r := assessAnswer(c, q, trial); r.Outcome != "miss" || !slices.Contains(r.Review, "counterexample_in_passage") {
		t.Fatalf("context ignored: %+v", r)
	}
	p.Excluded = true
	if r := assessAnswer(c, q, trial); r.Outcome != "unknown" || r.Citations[0].Start != nil {
		t.Fatal("excluded passage accepted")
	}
	p.Excluded = false
	p.Locale = "fr"
	if r := assessAnswer(c, q, trial); r.Outcome != "unknown" || r.Citations[0].Status != "locale_unobserved" {
		t.Fatal("cross-language evidence accepted")
	}
}

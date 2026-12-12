package adapter

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func overlapWords(prefix string, n int) string {
	words := make([]string, n)
	for i := range words {
		words[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return strings.Join(words, " ")
}

func TestOverlapAuditStoredVariantsAndSeparateIntents(t *testing.T) {
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const root = "https://example.test/"
	prj, err := db.CreateProject("overlap", "Synthetic overlap", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(prj.ID, root, "example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, `{"source_revision":"v2"}`)
	if err != nil {
		t.Fatal(err)
	}
	guide := overlapWords("guide", 100)
	manual := overlapWords("manual", 100)
	var pages []storage.SavedPage
	add := func(path, lang, title, text string) {
		p := storage.SavedPage{RunID: run.ID, NormalizedURL: root + path, RawURL: root + path, StatusCode: 200, ContentType: "text/html", Lang: lang, Title: title, H1: title, MainText: text}
		if path == "uk" {
			p.CanonicalURL = root + "ca"
		}
		if path == "truncated" {
			p.MainTextTruncated = true
		}
		if path == "corrupt" {
			p.TextHash = "mismatch"
		}
		pages = append(pages, p)
	}
	add("uk", "en-GB", "United Kingdom", guide)
	add("ca", "en-CA", "Canada", guide)
	add("other", "fr", "Guide", guide)
	add("reader", "en", "For readers", manual)
	add("author", "en", "For authors", strings.Replace(manual, "manual50", "writer", 1))
	add("truncated", "en", "Short view", manual)
	add("corrupt", "en", "Legacy", manual)
	add("missing", "en", "Missing", "")
	add("unknown", "", "Unknown locale", manual)
	add("tiny", "en", "Brief", "one two three")
	add("long", "en", "Long", overlapWords("long", 4097))
	if n, err := db.InsertPages(pages); err != nil || n != len(pages) {
		t.Fatalf("insert %d %v", n, err)
	}
	s, err := LoadRunSnapshot(db, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	s.State = "completed"
	s.CompletionReason = "exhausted"
	s.Discovery = &seo.Discovery{Inventory: []seo.RouteIntent{
		{URL: root + "reader", Family: "support"}, {URL: root + "author", Family: "editing"},
		{URL: root + "ca", Aliases: []string{root + "uk"}},
	}}
	s.Locale = &seo.LocaleAudit{Rows: []seo.LocaleRow{{URL: root + "ca", Alternates: []seo.LocaleAlternate{{URL: root + "uk", Valid: true, Reciprocal: "present", CanonicalTag: "en-GB"}}}}}
	a, err := AuditOverlap(db, run.ID, s)
	if err != nil {
		t.Fatal(err)
	}
	if a.Pages != 11 || a.Eligible != 5 || a.NearEligible != 5 || a.Exact != 1 || a.Near != 1 || a.SourceRevision != "v2" || !a.Incomplete || len(a.Pairs) != 2 {
		t.Fatalf("unexpected audit %+v", a)
	}
	for _, skip := range []string{"short_text", "language_unknown", "token_limit", "truncated", "text_unavailable", "text_hash_mismatch"} {
		if a.Skipped[skip] != 1 {
			t.Errorf("missing reason %s: %+v", skip, a.Skipped)
		}
	}
	exact, near := a.Pairs[0], a.Pairs[1]
	if exact.Kind != "exact" || exact.Left.URL != root+"ca" || exact.Review != "check_intended_variant" || exact.Jaccard != nil {
		t.Fatalf("variant %+v", exact)
	}
	for _, cue := range []string{"canonical_relationship", "language_variants", "owner_relationship", "reciprocal_alternates"} {
		if !slices.Contains(exact.Considerations, cue) {
			t.Errorf("variant consideration %s missing: %+v", cue, exact)
		}
	}
	if near.Kind != "near" || near.Shared != 91 || near.Union != 101 || *near.Jaccard != 91.0/101 || near.Review != "compare_intents" || !slices.Contains(near.Considerations, "different_families") || !slices.Contains(near.Considerations, "different_headings") {
		t.Fatalf("separate purposes %+v", near)
	}
	data, _ := json.Marshal(a)
	if strings.Contains(string(data), "manual50") {
		t.Fatal("raw body in overlap evidence")
	}
	slices.Reverse(s.Pages)
	again, err := AuditOverlap(db, run.ID, s)
	if err != nil || !reflect.DeepEqual(a, again) {
		t.Fatalf("nondeterministic overlap %v", err)
	}
}

func TestOverlapRemovesCommonTemplateBeforeScoring(t *testing.T) {
	c := overlapCorpus{audit: &seo.OverlapAudit{}}
	banner := overlapWords("shared", 500)
	for _, name := range []string{"one", "two", "three", "four", "four"} {
		if reason := c.add(report.PageFact{URL: "https://example.test/" + name, Lang: "en"}, banner+" "+overlapWords(name, 30), false); reason != "" {
			t.Fatal(reason)
		}
	}
	c.removeBoilerplate()
	c.compare()
	if c.audit.Near != 0 || c.audit.Exact != 1 || c.docs[0].page.Removed != 496 || c.docs[0].page.Retained != 30 {
		t.Fatalf("boilerplate produced false similarity %+v %+v", c.audit, c.docs[0].page)
	}
}

func TestOverlapBoundariesAndUnsupportedSegments(t *testing.T) {
	c := overlapCorpus{audit: &seo.OverlapAudit{}}
	if v := c.add(report.PageFact{Lang: "th"}, strings.Repeat("สวัสดี", 20), false); v != "unsupported_segmentation" {
		t.Fatal(v)
	}
	if v := c.add(report.PageFact{Lang: "ja"}, "このページには特定の課題に関する非常に詳しい説明が記載されています", false); v != "" {
		t.Fatalf("Japanese %s", v)
	}
	if terms := overlapTerms("Été E\u0301TE\u0301", "whitespace"); !slices.Equal(terms, []string{"été", "été"}) {
		t.Fatal(terms)
	}
	c.bytes = overlapMaxBytes
	if v := c.add(report.PageFact{Lang: "en"}, "sample", false); v != "corpus_limit" {
		t.Fatal(v)
	}
	c = overlapCorpus{audit: &seo.OverlapAudit{}}
	for i := range 46 {
		c.docs = append(c.docs, overlapDoc{page: seo.OverlapPage{URL: fmt.Sprint(i), Hash: "same"}, lang: "en"})
	}
	c.compare()
	if !slices.Contains(c.audit.Limitations, "pair_limit") || len(c.audit.Pairs) != overlapMaxPairs {
		t.Fatal("pair cap failed")
	}
	c = overlapCorpus{audit: &seo.OverlapAudit{}}
	for i := range overlapMaxPostings + 1 {
		keys := []string{"common"}
		for j := range 8 {
			keys = append(keys, fmt.Sprintf("token-%d-%d", i, j))
		}
		c.docs = append(c.docs, overlapDoc{keys: keys, page: seo.OverlapPage{Hash: fmt.Sprint(i)}, lang: "en"})
	}
	c.compare()
	if !slices.Contains(c.audit.Limitations, "posting_limit") || c.audit.Near != 0 {
		t.Fatal("posting cap failed")
	}
}

// The candidate index must recover every qualifying pair before any limit.
// Check a deterministic family of edits against all pairwise intersections.
func TestOverlapPrefixIndexMatchesExhaustiveReview(t *testing.T) {
	c := overlapCorpus{audit: &seo.OverlapAudit{}}
	for i := range 32 {
		var keys []string
		for j := range 58 {
			if (j*31+i*19)%53 > i%11 {
				keys = append(keys, fmt.Sprintf("key%02d", j))
			}
		}
		c.docs = append(c.docs, overlapDoc{keys: keys, page: seo.OverlapPage{Hash: fmt.Sprint(i), URL: fmt.Sprint(i)}, lang: "en"})
	}
	expected := map[[2]string]bool{}
	for i, x := range c.docs {
		for _, y := range c.docs[i+1:] {
			n := 0
			for _, term := range x.keys {
				if slices.Contains(y.keys, term) {
					n++
				}
			}
			if 5*n >= 4*(len(x.keys)+len(y.keys)-n) {
				expected[[2]string{x.page.URL, y.page.URL}] = true
			}
		}
	}
	c.compare()
	if c.audit.Incomplete || len(c.audit.Pairs) != len(expected) {
		t.Fatalf("generated %d of %d pairs", len(c.audit.Pairs), len(expected))
	}
	for _, p := range c.audit.Pairs {
		delete(expected, [2]string{p.Left.URL, p.Right.URL})
	}
	if len(expected) != 0 {
		t.Fatal("lost candidates", expected)
	}
}

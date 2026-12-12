package report

import (
	"strings"
	"testing"
)

func TestRetrievalMissingDataAndMisses(t *testing.T) {
	metrics := SummarizeRetrieval([]RetrievalTrial{{UnavailableReason: "not recorded"}})
	if metrics.Availability == nil || *metrics.Availability != 0 || metrics.HitAt1 != nil || metrics.EvidenceCompleteness != nil || metrics.MRR != nil || metrics.CorrectAbstention != nil {
		t.Fatalf("missing data generated scores: %+v", metrics)
	}
	metrics = SummarizeRetrieval([]RetrievalTrial{
		{Available: true, AcceptedRank: 4, PrimaryRank: 7, EvidenceKnown: true},
		{Available: true, Abstain: true, Top: []RetrievalHit{{URL: "https://example.org/"}}},
	})
	if *metrics.MRR != 0.25 || *metrics.HitAt3 != 0 || *metrics.CorrectAbstention != 0 || *metrics.EvidenceCompleteness != 0 {
		t.Fatalf("misses hidden: %+v", metrics)
	}
}

func TestRetrievalMarkdownEscapesQuestions(t *testing.T) {
	got := RetrievalMarkdown(RetrievalReport{Results: []MethodResult{{Trials: []RetrievalTrial{{Query: "<script>alert(1)</script>|table\nrow"}}}}})
	if strings.Contains(got, "<script>") || strings.Contains(got, "|table") || strings.Contains(got, "\nrow") {
		t.Fatal(got)
	}
}

package report

import (
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type RetrievalReport struct {
	RunID           int64             `json:"run_id"`
	AsOf            string            `json:"as_of"`
	PanelHash       string            `json:"panel_sha256"`
	RecordingSource string            `json:"recording_source,omitempty"`
	RecordedAt      string            `json:"recorded_at,omitempty"`
	RecordingHash   string            `json:"recording_sha256,omitempty"`
	Coverage        PassageCoverage   `json:"coverage"`
	Results         []MethodResult    `json:"results"`
	Review          []RetrievalReview `json:"review,omitempty"`
}

type PassageCoverage struct {
	StopReason string `json:"stop_reason,omitempty"`
	Pages      int    `json:"pages"`
	Captured   int    `json:"captured"`
	Truncated  int    `json:"truncated"`
	Indexed    int    `json:"indexed_passages"`
	Excluded   int    `json:"excluded_passages"`
	Unknown    int    `json:"unknown_pages"`
}

type MethodResult struct {
	Method  string           `json:"method"`
	Split   string           `json:"split"`
	Metrics RetrievalMetrics `json:"metrics"`
	Trials  []RetrievalTrial `json:"trials"`
}

type RetrievalTrial struct {
	ID                string         `json:"id"`
	Query             string         `json:"query"`
	Locale            string         `json:"locale"`
	Primary           string         `json:"primary,omitempty"`
	Abstain           bool           `json:"abstain"`
	Available         bool           `json:"available"`
	UnavailableReason string         `json:"unavailable_reason,omitempty"`
	PrimaryRank       int            `json:"primary_rank,omitempty"`
	AcceptedRank      int            `json:"accepted_rank,omitempty"`
	EvidenceRank      int            `json:"evidence_rank,omitempty"`
	PhraseOnlyRank    int            `json:"phrase_only_rank,omitempty"`
	EvidenceKnown     bool           `json:"evidence_known"`
	Top               []RetrievalHit `json:"top,omitempty"`
}

type RetrievalHit struct {
	URL               string       `json:"url"`
	Accepted          bool         `json:"accepted"`
	Supported         bool         `json:"supported"`
	Snippet           string       `json:"recorded_snippet,omitempty"`
	Passage           *seo.Passage `json:"passage,omitempty"`
	PhraseOnlyPassage *seo.Passage `json:"phrase_only_passage,omitempty"`
}

type RetrievalReview struct {
	Split  string `json:"split"`
	Method string `json:"method"`
	ID     string `json:"id"`
	Query  string `json:"query"`
	Reason string `json:"reason"`
	URL    string `json:"url,omitempty"`
	Rank   int    `json:"rank,omitempty"`
}

// Rates are fractions. A nil value denotes an empty denominator.
type RetrievalMetrics struct {
	Scheduled            int      `json:"scheduled"`
	Available            int      `json:"available"`
	Answerable           int      `json:"available_answerable"`
	Evaluable            int      `json:"evidence_evaluable"`
	AbstentionCases      int      `json:"available_abstention_cases"`
	Availability         *float64 `json:"availability"`
	PrimaryAt1           *float64 `json:"primary_at_1"`
	PrimaryAt3           *float64 `json:"primary_at_3"`
	HitAt1               *float64 `json:"hit_at_1"`
	HitAt3               *float64 `json:"hit_at_3"`
	MRR                  *float64 `json:"mrr"`
	EvidenceCompleteness *float64 `json:"evidence_completeness"`
	CorrectAbstention    *float64 `json:"correct_abstention"`
}

func SummarizeRetrieval(trials []RetrievalTrial) RetrievalMetrics {
	m := RetrievalMetrics{Scheduled: len(trials)}
	var primary1, primary3, hit1, hit3, reciprocal, complete, abstain float64
	for _, t := range trials {
		if !t.Available {
			continue
		}
		m.Available++
		if t.Abstain {
			m.AbstentionCases++
			if len(t.Top) == 0 {
				abstain++
			}
			continue
		}
		m.Answerable++
		if t.PrimaryRank == 1 {
			primary1++
		}
		if t.PrimaryRank > 0 && t.PrimaryRank <= 3 {
			primary3++
		}
		if t.AcceptedRank == 1 {
			hit1++
		}
		if t.AcceptedRank > 0 {
			reciprocal += 1 / float64(t.AcceptedRank)
			if t.AcceptedRank <= 3 {
				hit3++
			}
		}
		if t.EvidenceKnown {
			m.Evaluable++
			if t.EvidenceRank > 0 && t.EvidenceRank <= 3 {
				complete++
			}
		}
	}
	rate := func(n float64, denom int) *float64 {
		if denom == 0 {
			return nil
		}
		return new(n / float64(denom))
	}
	m.Availability = rate(float64(m.Available), m.Scheduled)
	m.PrimaryAt1, m.PrimaryAt3 = rate(primary1, m.Answerable), rate(primary3, m.Answerable)
	m.HitAt1, m.HitAt3, m.MRR = rate(hit1, m.Answerable), rate(hit3, m.Answerable), rate(reciprocal, m.Answerable)
	m.EvidenceCompleteness = rate(complete, m.Evaluable)
	m.CorrectAbstention = rate(abstain, m.AbstentionCases)
	return m
}

func RetrievalMarkdown(r RetrievalReport) string {
	var b strings.Builder
	c := r.Coverage
	fmt.Fprintf(&b, "# Retrieval benchmark · run %d\n\n%d of %d pages captured · %d indexed passages · %d excluded · %d truncated pages · %d unknown pages\n\n", r.RunID, c.Captured, c.Pages, c.Indexed, c.Excluded, c.Truncated, c.Unknown)
	if r.RecordingSource != "" {
		fmt.Fprintf(&b, "Recorded results from %s at %s\n\n", indexCell(r.RecordingSource), indexCell(r.RecordedAt))
	}
	b.WriteString("Source ranking and matching text are evaluated separately. Matching text alone cannot verify a claim. Rates use available trials in each split.\n\n")
	f := func(v *float64) string {
		if v == nil {
			return "N/A"
		}
		return fmt.Sprintf("%.3f", *v)
	}
	rank := func(v int) string {
		if v <= 0 {
			return "—"
		}
		return fmt.Sprintf("%d", v)
	}
	for _, result := range r.Results {
		m := result.Metrics
		fmt.Fprintf(&b, "## %s · %s\n\nAvailable %d/%d · answerable %d · evidence evaluated %d · abstention cases %d\n\n", result.Method, result.Split, m.Available, m.Scheduled, m.Answerable, m.Evaluable, m.AbstentionCases)
		fmt.Fprintf(&b, "Primary at 1 / 3 · %s / %s  \nAccepted at 1 / 3 · %s / %s  \nMean reciprocal rank · %s  \nEvidence completeness · %s  \nCorrect abstention · %s\n\n", f(m.PrimaryAt1), f(m.PrimaryAt3), f(m.HitAt1), f(m.HitAt3), f(m.MRR), f(m.EvidenceCompleteness), f(m.CorrectAbstention))
		b.WriteString("| Question | First result | Primary rank | Accepted rank | Supported rank in top 3 | Evidence |\n|---|---|---:|---:|---:|---|\n")
		for _, t := range result.Trials {
			first, evidence := "No results", ""
			if !t.Available {
				first = t.UnavailableReason
			} else if len(t.Top) > 0 {
				first = t.Top[0].URL
			}
			if t.EvidenceRank > 0 {
				h := t.Top[t.EvidenceRank-1]
				evidence = fmt.Sprintf("%s · passage %d · %s", h.URL, h.Passage.Order, h.Passage.Text)
			} else if !t.EvidenceKnown && !t.Abstain {
				evidence = "Unknown"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", indexCell(t.Query), indexCell(first), rank(t.PrimaryRank), rank(t.AcceptedRank), rank(t.EvidenceRank), indexCell(evidence))
		}
		b.WriteString("\n")
		shown := false
		for _, t := range result.Trials {
			if t.PhraseOnlyRank == 0 {
				continue
			}
			if !shown {
				b.WriteString("### Phrase overlap for human review\n\nThe required phrases appear in both texts. The full snippet could not be matched. These candidates earn no evidence credit.\n\n")
				b.WriteString("| Question | Rank | Recorded snippet | Source passage |\n|---|---:|---|---|\n")
				shown = true
			}
			h := t.Top[t.PhraseOnlyRank-1]
			p := h.PhraseOnlyPassage
			fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", indexCell(t.Query), t.PhraseOnlyRank, indexCell(h.Snippet), indexCell(fmt.Sprintf("%s · passage %d · %s", h.URL, p.Order, p.Text)))
		}
		if shown {
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "## Review queue · %d\n\n", len(r.Review))
	for _, item := range r.Review {
		label := map[string]string{
			"phrase_only_review":      "Shared phrases need human review",
			"missing_quote":           "No matching quote or shared passage",
			"missing_required_phrase": "Required wording missing from snippet",
			"unacceptable_claim":      "Reviewer-flagged wording in snippet",
		}[item.Reason]
		if label == "" {
			label = item.Reason
		}
		fmt.Fprintf(&b, "- %s · %s · %s · %s · %s\n", item.Split, item.Method, indexCell(item.Query), label, indexCell(item.URL))
	}
	return b.String()
}

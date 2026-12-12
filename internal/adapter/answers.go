package adapter

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// AuditAnswers never contacts a model or a cited URL. A recording and its
// human labels are separate inputs to the audit, never changes to crawl facts.
func AuditAnswers(db *storage.DB, snap report.RunSnapshot, panelRaw, answersRaw []byte) (*report.AnswerAudit, error) {
	if db == nil || snap.RunID < 1 {
		return nil, fmt.Errorf("recorded answers require a saved crawl")
	}
	rec, err := analytics.ParseAnswerRecording(answersRaw, panelRaw, snap.RunID)
	if err != nil {
		return nil, err
	}
	panel, err := analytics.ParseQuestionPanel(panelRaw)
	if err != nil {
		return nil, err
	}
	run, err := db.GetRun(snap.RunID)
	if err != nil {
		return nil, err
	}
	if run == nil || run.SiteID != snap.SiteID || run.State != string(seo.RunCompleted) {
		return nil, fmt.Errorf("answer recording requires a completed crawl of the selected site")
	}
	out := &report.AnswerAudit{Version: 1, RunID: run.ID, AsOf: run.CreatedAt, PanelHash: rec.PanelSHA256, RecordingHash: fmt.Sprintf("%x", sha256.Sum256(answersRaw)), Worker: rec.Worker}
	c, err := loadRetrievalCorpus(db, run, &out.Coverage)
	if err != nil {
		return nil, err
	}
	if c.index != nil {
		defer c.index.Close()
	}
	questions := map[string]seo.Question{}
	wordings := map[[2]string]int{}
	for _, q := range panel.Questions {
		questions[q.ID] = q
		wordings[[2]string{q.Locale, q.Split}] += 1 + len(q.Paraphrases)
	}
	groups := map[report.AnswerScope]int{}
	baselines := map[analytics.QueryKey][]report.AnswerBaseline{}
	for _, trial := range rec.Trials {
		q := questions[trial.ID]
		at, _ := time.Parse(time.RFC3339, trial.RecordedAt)
		k := report.AnswerScope{Kind: trial.Kind, Source: trial.Source, Provider: trial.Provider, Surface: trial.Surface, Model: trial.Model, Mode: trial.Mode, Day: at.UTC().Format(time.DateOnly), Locale: q.Locale, Split: q.Split}
		i, ok := groups[k]
		if !ok {
			i = len(out.Groups)
			groups[k] = i
			out.Groups = append(out.Groups, report.AnswerGroup{AnswerScope: k, PanelWordings: wordings[[2]string{q.Locale, q.Split}]})
		}
		key := analytics.QueryKey{ID: trial.ID, Query: trial.Query}
		if _, seen := baselines[key]; !seen {
			for _, method := range []string{"exact", "bm25"} {
				t, err := c.assess(&report.RetrievalReport{}, method, q, trial.Query)
				if err != nil {
					return nil, err
				}
				baselines[key] = append(baselines[key], report.AnswerBaseline{Method: method, Available: t.Available, NoResults: t.Available && len(t.Top) == 0, ApprovedRank: t.AcceptedRank, TopThreeEvidenceRank: t.EvidenceRank})
			}
		}
		row := assessAnswer(c, q, trial)
		row.Baselines = baselines[key]
		out.Groups[i].Trials = append(out.Groups[i].Trials, row)
	}
	for i := range out.Groups {
		if err := report.SummarizeAnswers(&out.Groups[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Exact byte offsets identify the quoted evidence. Refuse a substring cut
// from the middle of another word or amount, e.g. 8 in 18, 8.5 or 8,000.
func quotedOffset(text, quote string) int {
	if quote == "" {
		return -1
	}
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }
	first, _ := utf8.DecodeRuneInString(quote)
	last, _ := utf8.DecodeLastRuneInString(quote)
	for start := 0; start < len(text); {
		pos := strings.Index(text[start:], quote)
		if pos < 0 {
			return -1
		}
		pos += start
		end := pos + len(quote)
		prev, n := utf8.DecodeLastRuneInString(text[:pos])
		next, m := utf8.DecodeRuneInString(text[end:])
		left := word(first) && word(prev)
		right := word(last) && word(next)
		if unicode.IsDigit(first) && (prev == '.' || prev == ',') {
			before, _ := utf8.DecodeLastRuneInString(text[:pos-n])
			left = unicode.IsDigit(before)
		}
		if unicode.IsDigit(last) && (next == '.' || next == ',') {
			after, _ := utf8.DecodeRuneInString(text[end+m:])
			right = unicode.IsDigit(after)
		}
		if !left && !right {
			return pos
		}
		start = pos + 1
	}
	return -1
}

func assessCitation(c retrievalCorpus, q seo.Question, t seo.AnswerTrial, source seo.AnswerCitation, rank int) report.CitationAssessment {
	out := report.CitationAssessment{Rank: rank, URL: source.URL, Approved: source.URL == q.Primary || slices.Contains(q.Acceptable, source.URL), Claim: source.Claim, Span: source.Span, Status: "source_unobserved"}
	items := c.sources[source.URL]
	if len(items) == 0 {
		return out
	}
	out.Status = "locale_unobserved"
	for _, hit := range items {
		p := hit.passage
		if p == nil || p.Excluded || !strings.EqualFold(cmp.Or(p.Locale, "und"), q.Locale) {
			continue
		}
		if c.known[source.URL] {
			out.Status = "quote_not_found"
		} else {
			out.Status = "incomplete_source"
		}
		offset := quotedOffset(p.Text, source.Span)
		if offset < 0 {
			continue
		}
		out.Passage, out.PassageHash, out.SourceDate = p.Order, p.Hash, p.SourceDate
		out.Start, out.End = new(offset), new(offset+len(source.Span))
		switch {
		case q.Abstain:
			out.Status = "abstention_expected"
		case !out.Approved:
			out.Status = "other_source"
		case quotedOffset(t.Answer, source.Claim) < 0:
			out.Status = "partial_claim"
		case containsForbiddenPhrase(t.Answer, q.Unacceptable):
			out.Status = "unacceptable_answer"
		case containsForbiddenPhrase(p.Text, q.Unacceptable):
			out.Status = "counterexample_in_passage"
		case !containsEveryPhrase(source.Claim, q.Evidence):
			out.Status = "missing_claim_phrase"
		case !containsEveryPhrase(source.Span, q.Evidence):
			out.Status = "missing_quote_phrase"
		case q.FreshAfter != "" && p.SourceDate == "":
			out.Status = "source_date_unknown"
		case q.FreshAfter != "" && p.SourceDate < q.FreshAfter:
			out.Status = "stale_source"
		default:
			out.Status = "verified_span"
		}
		return out
	}
	return out
}

func assessAnswer(c retrievalCorpus, q seo.Question, t seo.AnswerTrial) report.AnswerAssessment {
	row := report.AnswerAssessment{ID: t.ID, Intent: t.Intent, Query: normalize.Redact(t.Query), Repeat: t.Repeat, RecordedAt: t.RecordedAt, CostUSDMicros: t.CostUSDMicros, Status: t.Status, Failure: t.Failure, ExpectedAbstain: q.Abstain, Mention: t.Mention, Answer: t.Answer, Adjudication: t.Adjudication, Outcome: "unknown"}
	if t.Status == "failed" {
		return row
	}
	if t.Answer != "" {
		row.AnswerHash = fmt.Sprintf("%x", sha256.Sum256([]byte(t.Answer)))
	}
	review := func(code string) {
		if !slices.Contains(row.Review, code) {
			row.Review = append(row.Review, code)
		}
	}
	unknown := false
	for i, s := range t.Citations {
		citation := assessCitation(c, q, t, s, i+1)
		row.Citations = append(row.Citations, citation)
		if s.URL == q.Primary && row.PrimaryRank == 0 {
			row.PrimaryRank = i + 1
		}
		if citation.Approved && row.AcceptedRank == 0 {
			row.AcceptedRank = i + 1
		}
		if citation.Status == "verified_span" {
			if row.EvidenceRank == 0 {
				row.EvidenceRank = i + 1
			}
		} else {
			review(citation.Status)
			if citation.Approved && slices.Contains([]string{"source_unobserved", "locale_unobserved", "incomplete_source", "source_date_unknown"}, citation.Status) {
				unknown = true
			}
		}
	}
	switch {
	case q.Abstain && t.Status == "abstained":
		row.Outcome = "expected_abstention"
	case q.Abstain:
		row.Outcome = "miss"
		review("unexpected_answer")
	case t.Status == "abstained":
		row.Outcome = "miss"
		review("unexpected_abstention")
	case containsForbiddenPhrase(t.Answer, q.Unacceptable):
		row.Outcome = "miss"
		review("unacceptable_answer")
	case row.EvidenceRank > 0:
		row.Outcome = "verified_span"
	case row.AcceptedRank == 0:
		row.Outcome = "miss"
		review("approved_source_missing")
	case !unknown:
		row.Outcome = "miss"
	}
	switch a := t.Adjudication; {
	case a == nil:
		review("human_review_missing")
	case a.Correctness == "uncertain" || a.Support == "uncertain":
		review("human_review_uncertain")
	case a.Correctness == "incorrect" || a.Support == "unsupported":
		review("human_review_negative")
	case a.Support == "supported" && row.EvidenceRank == 0:
		review("human_support_without_verified_span")
	}
	return row
}

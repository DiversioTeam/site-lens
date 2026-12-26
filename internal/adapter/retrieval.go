package adapter

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type retrievalCorpus struct {
	index      *storage.PassageIndex
	entries    []candidate
	sources    map[string][]candidate
	known      map[string]bool
	locales    map[string]bool
	recordings map[analytics.QueryKey]seo.RecordedSearch
}

type candidate struct {
	url      string
	passage  *seo.Passage
	recorded *seo.RecordedHit
}

func loadRetrievalCorpus(db *storage.DB, run *storage.Run, coverage *report.PassageCoverage) (retrievalCorpus, error) {
	c := retrievalCorpus{sources: map[string][]candidate{}, known: map[string]bool{}, locales: map[string]bool{}, recordings: map[analytics.QueryKey]seo.RecordedSearch{}}
	pages, err := db.ListPages(run.ID)
	if err != nil {
		return c, err
	}
	attempts, err := db.ListAttempts(run.ID)
	if err != nil {
		return c, err
	}
	decisions, err := IndexingDecisions(pages, attempts, run.CreatedAt)
	if err != nil {
		return c, err
	}
	controls := map[string]seo.IndexingDecision{}
	for _, d := range decisions {
		controls[d.URL] = d
	}
	sets, err := db.ListPassages(run.ID)
	if err != nil {
		return c, err
	}
	stop, err := db.RunCoverage(run.ID)
	if err != nil {
		return c, err
	}
	coverage.StopReason = stop.CompletionReason
	sort.Slice(pages, func(i, j int) bool { return pages[i].NormalizedURL < pages[j].NormalizedURL })
	var entries []storage.PassageEntry
	for _, page := range pages {
		if !isDocument(page.ContentType) || page.StatusCode < 200 || page.StatusCode >= 300 {
			continue
		}
		coverage.Pages++
		url := normalize.RedactURL(page.NormalizedURL)
		set, ok := sets[page.ID]
		if !ok {
			coverage.Unknown++
			continue
		}
		coverage.Captured++
		if set.Truncated {
			coverage.Truncated++
		}
		d := controls[url]
		if d.Index == "unknown" || d.Preview == "unknown" || stop.Dispositions[url] == "extraction_failed" {
			coverage.Unknown++
			continue
		}
		c.known[url] = !set.Truncated
		for i := range set.Items {
			p := &set.Items[i]
			if p.Excluded || d.Index == "restricted" || d.Preview == "restricted" || (d.MaxSnippet != nil && utf8.RuneCountInString(p.Text) > *d.MaxSnippet) {
				coverage.Excluded++
				continue
			}
			locale := strings.ToLower(p.Locale)
			if locale == "" {
				locale = "und"
			}
			c.locales[locale] = true
			hit := candidate{url: url, passage: p}
			c.entries = append(c.entries, hit)
			c.sources[url] = append(c.sources[url], hit)
			entries = append(entries, storage.PassageEntry{
				Locale: locale, Title: normalize.Redact(page.Title),
				Section: p.Section + " " + p.TableHeader, Text: p.Text,
			})
		}
	}
	coverage.Indexed = len(entries)
	if len(entries) > 0 {
		c.index, err = storage.NewPassageIndex(entries)
	}
	return c, err
}

func (c retrievalCorpus) search(method string, q seo.Question, query string) ([]candidate, string, error) {
	var hits []candidate
	if method == "recorded" {
		r, found := c.recordings[analytics.QueryKey{ID: q.ID, Query: query}]
		if !found || r.Unavailable {
			return nil, "recording_unavailable", nil
		}
		for i := range r.Results {
			observed := &r.Results[i]
			hit := candidate{url: observed.URL, recorded: observed}
			// Do not use expected answers to choose the source. Only verbatim,
			// contiguous support in a single eligible passage qualifies.
			for _, p := range c.sources[observed.URL] {
				locale := p.passage.Locale
				if locale == "" {
					locale = "und"
				}
				if strings.EqualFold(locale, q.Locale) && containsPhrase(p.passage.Text, observed.Snippet) {
					hit.passage = p.passage
					break
				}
			}
			hits = append(hits, hit)
		}
		return hits, "", nil
	}
	if c.index == nil || !c.locales[strings.ToLower(q.Locale)] {
		return nil, "no_eligible_passages", nil
	}
	seen := map[string]bool{}
	err := c.index.Search(analytics.RetrievalTerms(query), q.Locale, method == "bm25", func(i int) bool {
		h := c.entries[i]
		if !seen[h.url] {
			hits = append(hits, h)
			seen[h.url] = true
		}
		return true
	})
	return hits, "", err
}

func fold(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func containsEveryPhrase(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if !containsPhrase(text, phrase) {
			return false
		}
	}
	return len(phrases) > 0
}

func containsForbiddenPhrase(text string, phrases []string) bool {
	return slices.ContainsFunc(phrases, func(phrase string) bool { return containsPhrase(text, phrase) })
}

// Review only. This search runs after source selection and strict quote
// matching. It cannot change ranking, evidence availability or scores.
func (c retrievalCorpus) phraseOnly(q seo.Question, url string) (*seo.Passage, string) {
	reason := "missing_quote"
	for _, h := range c.sources[url] {
		p := h.passage
		locale := p.Locale
		if locale == "" {
			locale = "und"
		}
		if p.Excluded || !strings.EqualFold(locale, q.Locale) || !containsEveryPhrase(p.Text, q.Evidence) || containsForbiddenPhrase(p.Text, q.Unacceptable) {
			continue
		}
		if p.SourceDate < q.FreshAfter {
			reason = "stale_source"
			if p.SourceDate == "" {
				reason = "source_date_unknown"
			}
			continue
		}
		return p, "phrase_only_review"
	}
	return nil, reason
}

// Match complete words so "8 CAD" cannot validate "18 CAD".
func containsPhrase(text, phrase string) bool {
	text, phrase = fold(text), fold(phrase)
	if phrase == "" {
		return false
	}
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
	first, step := utf8.DecodeRuneInString(phrase)
	last, _ := utf8.DecodeLastRuneInString(phrase)
	for cursor := 0; ; {
		offset := strings.Index(text[cursor:], phrase)
		if offset < 0 {
			return false
		}
		// Keep the complete prefix for boundary checks. Advance only one
		// rune from this start so a rejected match can overlap a valid one.
		i := cursor + offset
		cursor = i + step
		end := i + len(phrase)
		prev, left := utf8.DecodeLastRuneInString(text[:i])
		next, right := utf8.DecodeRuneInString(text[end:])
		if word(prev) && word(first) || word(last) && word(next) {
			continue
		}
		// A decimal point or grouping separator inside a number is also
		// significant. "CAD 8" is different from "CAD 8.95".
		if unicode.IsDigit(first) && (prev == '.' || prev == ',') {
			if r, _ := utf8.DecodeLastRuneInString(text[:i-left]); unicode.IsDigit(r) {
				continue
			}
		}
		if unicode.IsDigit(last) && (next == '.' || next == ',') {
			if r, _ := utf8.DecodeRuneInString(text[end+right:]); unicode.IsDigit(r) {
				continue
			}
		}
		return true
	}
}

func (c retrievalCorpus) assess(result *report.RetrievalReport, method string, q seo.Question, query string) (report.RetrievalTrial, error) {
	trial := report.RetrievalTrial{ID: q.ID, Query: normalize.Redact(query), Locale: q.Locale, Primary: q.Primary, Abstain: q.Abstain}
	review := func(reason, url string, rank int) {
		result.Review = append(result.Review, report.RetrievalReview{Split: q.Split, ID: q.ID, Method: method, Query: trial.Query, Reason: reason, URL: url, Rank: rank})
	}
	hits, reason, err := c.search(method, q, query)
	if err != nil {
		return trial, err
	}
	if reason != "" {
		trial.UnavailableReason = reason
		review(reason, "", 0)
		return trial, nil
	}
	trial.Available = true
	if !q.Abstain {
		trial.EvidenceKnown = c.known[q.Primary]
		for _, u := range q.Acceptable {
			trial.EvidenceKnown = trial.EvidenceKnown || c.known[u]
		}
	}
	for i, h := range hits {
		rank := i + 1
		primary := q.Primary == h.url
		accepted := primary || slices.Contains(q.Acceptable, h.url)
		if primary && trial.PrimaryRank == 0 {
			trial.PrimaryRank = rank
		}
		if accepted && trial.AcceptedRank == 0 {
			trial.AcceptedRank = rank
		}
		if rank > 3 {
			continue
		}
		hit := report.RetrievalHit{URL: h.url, Accepted: accepted, Passage: h.passage}
		text := ""
		if h.passage != nil {
			text = h.passage.Text
		}
		supported := accepted && h.passage != nil
		fallback := false
		if h.recorded != nil {
			text = h.recorded.Snippet
			hit.Snippet = text
			fallback = h.recorded.Fallback || strings.TrimSpace(text) == ""
			if fallback {
				review("fallback_snippet", h.url, rank)
				supported = false
			}
			if h.passage == nil && accepted && !c.known[h.url] {
				trial.EvidenceKnown = false
			}
		}
		forbidden := containsForbiddenPhrase(text, q.Unacceptable)
		if forbidden {
			review("unacceptable_claim", h.url, rank)
			supported = false
		}
		if accepted && h.passage != nil && q.FreshAfter != "" && h.passage.SourceDate < q.FreshAfter {
			if h.passage.SourceDate == "" {
				review("source_date_unknown", h.url, rank)
			} else {
				review("stale_source", h.url, rank)
			}
			supported = false
		}
		hasPhrases := containsEveryPhrase(text, q.Evidence)
		supported = supported && hasPhrases
		if accepted && !supported {
			switch {
			case h.recorded == nil:
				review("unsupported_answer", h.url, rank)
			case fallback || forbidden:
				// Already attributed to a specific review reason above.
			case !hasPhrases:
				review("missing_required_phrase", h.url, rank)
			case h.passage == nil:
				p, why := c.phraseOnly(q, h.url)
				hit.PhraseOnlyPassage = p
				if p != nil && trial.PhraseOnlyRank == 0 {
					trial.PhraseOnlyRank = rank
				}
				review(why, h.url, rank)
			}
		}
		if rank == 1 && !q.Abstain && !primary {
			review("competing_destination", h.url, rank)
		}
		hit.Supported = supported
		if supported && trial.EvidenceRank == 0 {
			trial.EvidenceRank = rank
		}
		trial.Top = append(trial.Top, hit)
	}
	if q.Abstain {
		if len(hits) > 0 {
			review("unexpected_result", hits[0].url, 1)
		}
	} else if trial.EvidenceRank > 0 {
		trial.EvidenceKnown = true
	} else if !trial.EvidenceKnown {
		review("source_unobserved", q.Primary, 0)
	} else if trial.AcceptedRank == 0 || trial.AcceptedRank > 3 {
		review("preferred_source_missing", q.Primary, 0)
	}
	return trial, nil
}

// BenchmarkRetrieval reads one immutable crawl and evaluates independent
// local and recorded panels. No expected label affects ranking.
func BenchmarkRetrieval(db *storage.DB, runID int64, panelFile, recordedFile []byte, split string) (report.RetrievalReport, error) {
	r := report.RetrievalReport{RunID: runID, PanelHash: fmt.Sprintf("%x", sha256.Sum256(panelFile))}
	if split == "" {
		split = "holdout"
	}
	if split != "holdout" && split != "development" && split != "all" {
		return r, fmt.Errorf("split must be holdout, development or all")
	}
	panel, err := analytics.ParseQuestionPanel(panelFile)
	if err != nil {
		return r, err
	}
	run, err := db.GetRun(runID)
	if err != nil {
		return r, err
	}
	if run == nil {
		return r, fmt.Errorf("run %d not found", runID)
	}
	r.AsOf = run.CreatedAt
	c, err := loadRetrievalCorpus(db, run, &r.Coverage)
	if err != nil {
		return r, err
	}
	if c.index != nil {
		defer c.index.Close()
	}
	methods := []string{"exact", "bm25"}
	if recordedFile != nil {
		rec, err := analytics.ParseSearchRecording(recordedFile, panel)
		if err != nil {
			return r, err
		}
		r.RecordingHash = fmt.Sprintf("%x", sha256.Sum256(recordedFile))
		r.RecordingSource, r.RecordedAt = normalize.Redact(rec.Source), rec.RecordedAt
		for _, obs := range rec.Responses {
			c.recordings[analytics.QueryKey{ID: obs.ID, Query: obs.Query}] = obs
		}
		methods = append(methods, "recorded")
	}
	for _, group := range []string{"holdout", "development"} {
		if split != "all" && split != group {
			continue
		}
		for _, method := range methods {
			row := report.MethodResult{Method: method, Split: group}
			for _, q := range panel.Questions {
				if q.Split != group {
					continue
				}
				for _, query := range append([]string{q.Query}, q.Paraphrases...) {
					t, err := c.assess(&r, method, q, query)
					if err != nil {
						return r, err
					}
					row.Trials = append(row.Trials, t)
				}
			}
			if len(row.Trials) > 0 {
				row.Metrics = report.SummarizeRetrieval(row.Trials)
				r.Results = append(r.Results, row)
			}
		}
	}
	if len(r.Results) == 0 {
		return r, fmt.Errorf("no questions in %s split", split)
	}
	return r, nil
}

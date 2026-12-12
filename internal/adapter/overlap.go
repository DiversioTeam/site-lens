package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	overlapSize          = 5
	overlapMinimum       = 80
	overlapMaxDocs       = 5000
	overlapMaxBytes      = 16 << 20
	overlapMaxShingles   = 500_000
	overlapMaxPostings   = 64
	overlapMaxCandidates = 50_000
	overlapMaxWork       = 12_000_000
	overlapMaxPairs      = 1000
)

type overlapDoc struct {
	page seo.OverlapPage
	lang string
	keys []string
}
type overlapCohort struct{ lang, family string }
type overlapSignal struct{ lang, term string }
type overlapCorpus struct {
	audit           *seo.OverlapAudit
	docs            []overlapDoc
	alternates      map[[2]string]bool
	preferred       map[string]string
	families        map[string]string
	bytes, shingles int
}

func (c *overlapCorpus) limit(reason string) {
	a := c.audit
	a.Incomplete = true
	if !slices.Contains(a.Limitations, reason) {
		a.Limitations = append(a.Limitations, reason)
	}
}

// AuditOverlap streams stored main text without fetching any linked pages.
// Exact text is checked independently from candidate generation for near pairs.
func AuditOverlap(db *storage.DB, runID int64, snap report.RunSnapshot) (*seo.OverlapAudit, error) {
	if db == nil || snap.RunID != runID || runID <= 0 {
		return nil, fmt.Errorf("overlap: invalid run or database")
	}
	a := &seo.OverlapAudit{Version: 1, ShingleSize: overlapSize, Minimum: float64(overlapMinimum) / 100, Skipped: map[string]int{}, Pairs: []seo.OverlapPair{}}
	var cfg seo.RuntimeConfig
	if snap.ConfigJSON != "" && json.Unmarshal([]byte(snap.ConfigJSON), &cfg) != nil {
		return nil, fmt.Errorf("overlap: invalid saved settings")
	}
	a.SourceRevision = cfg.SourceRevision
	c := &overlapCorpus{audit: a, alternates: map[[2]string]bool{}, preferred: map[string]string{}, families: map[string]string{}}
	c.context(snap)
	pages := map[int64]*report.PageFact{}
	for i := range snap.Pages {
		p := &snap.Pages[i]
		if p.StatusCode >= 200 && p.StatusCode < 300 && isDocument(p.ContentType) {
			a.Pages++
			if p.StatusCode == 206 || snap.Dispositions[p.URL] == "incomplete_body" || snap.Dispositions[p.URL] == "extraction_failed" || snap.Dispositions[p.URL] == "file_too_large" {
				a.Skipped["incomplete_document"]++
				continue
			}
			pages[p.ID] = p
		}
	}
	if a.Pages == 0 {
		return nil, nil
	}
	err := db.VisitOverlapText(runID, extract.DefaultMainTextLimit, func(id int64, text string, truncated bool) bool {
		p := pages[id]
		if p == nil {
			return true
		}
		reason := c.add(*p, text, truncated)
		if reason == "corpus_limit" {
			a.Skipped[reason] = len(pages)
			c.limit(reason)
			clear(pages)
			return false
		}
		if reason != "" {
			a.Skipped[reason]++
		}
		delete(pages, id)
		return true
	})
	if err != nil {
		return nil, fmt.Errorf("read overlap evidence: %w", err)
	}
	if len(pages) > 0 {
		a.Skipped["text_unavailable"] += len(pages)
	}
	if len(a.Skipped) > 0 {
		c.limit("incomplete_text_coverage")
	}
	a.Eligible = len(c.docs)
	c.removeBoilerplate()
	c.compare()
	slices.Sort(a.Limitations)
	return a, nil
}

func (c *overlapCorpus) context(snap report.RunSnapshot) {
	if snap.State != "completed" || snap.CompletionReason != "exhausted" || snap.Scheduled > snap.Attempted || snap.FailedAttempts > 0 || snap.Discovery != nil && snap.Discovery.Partial {
		c.limit("partial_sample")
	}
	for _, d := range snap.Dispositions {
		switch d {
		case "budget", "depth", "paused", "stopped", "unobserved", "blocked", "filter", "calendar_limit", "query_family_limit", "template_limit":
			c.limit("partial_sample")
		}
	}
	if snap.Locale != nil {
		for _, r := range snap.Locale.Rows {
			if r.Threshold != nil {
				c.families[r.URL] = r.Threshold.Template
			}
			for _, alt := range r.Alternates {
				if alt.Valid && alt.Reciprocal == "present" && alt.CanonicalTag != "x-default" && len(alt.Reasons) == 0 {
					c.alternates[[2]string{r.URL, alt.URL}] = true
				}
			}
		}
	}
	if snap.Discovery != nil {
		for _, intent := range snap.Discovery.Inventory {
			if intent.Family != "" {
				c.families[intent.URL] = intent.Family
			}
			if intent.Preferred != "" {
				c.preferred[intent.URL] = intent.Preferred
			}
			for _, alias := range intent.Aliases {
				c.preferred[alias] = intent.URL
			}
		}
	}
}

func (c *overlapCorpus) add(p report.PageFact, text string, truncated bool) string {
	if truncated {
		return "truncated"
	}
	if text == "" {
		return "text_unavailable"
	}
	if len(c.docs) >= overlapMaxDocs || c.bytes+len(text) > overlapMaxBytes {
		return "corpus_limit"
	}
	c.bytes += len(text)
	tag, err := language.Parse(p.Lang)
	if err != nil || tag == language.Und || strings.Contains(p.Lang, "_") {
		return "language_unknown"
	}
	base, _, _ := tag.Raw()
	if base.String() == "und" {
		return "language_unknown"
	}
	hash := sha256.Sum256([]byte(text))
	digest := hex.EncodeToString(hash[:])
	if p.TextHash != "" && p.TextHash != digest {
		return "text_hash_mismatch"
	}
	mode := extract.DetectLocale(text, p.Lang).Segmentation
	if mode == "unknown" {
		return "unsupported_segmentation"
	}
	terms := overlapTerms(text, mode)
	if len(terms) < 24 {
		return "short_text"
	}
	if len(terms) > 4096 {
		return "token_limit"
	}
	keys := overlapShingles(terms)
	if c.shingles+len(keys) > overlapMaxShingles {
		return "corpus_limit"
	}
	c.shingles += len(keys)
	canonical, _ := normalize.Normalize(p.CanonicalURL)
	data := seo.OverlapPage{URL: p.URL, Language: tag.String(), Family: c.families[p.URL], Title: p.Title, Heading: p.H1, Canonical: canonical, NoIndex: p.NoIndex, Hash: digest, Tokens: len(terms)}
	c.docs = append(c.docs, overlapDoc{page: data, lang: base.String(), keys: keys})
	return ""
}

func overlapTerms(text, mode string) []string {
	text = strings.ToLower(norm.NFC.String(text))
	if mode == "cjk_characters" {
		var b strings.Builder
		for _, r := range text {
			if unicode.In(r, unicode.Han, unicode.Katakana, unicode.Hiragana) {
				b.WriteByte(' ')
				b.WriteRune(r)
				b.WriteByte(' ')
			} else {
				b.WriteRune(r)
			}
		}
		text = b.String()
	}
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) })
}

// Exact substrings of one normalized buffer avoid both redundant copies and
// hash collisions during candidate verification.
func overlapShingles(terms []string) []string {
	if len(terms) < overlapSize {
		return nil
	}
	text := strings.Join(terms, " ")
	keys := make([]string, 0, len(terms)-overlapSize+1)
	start, end := 0, 0
	for i, t := range terms {
		end += len(t)
		if i >= overlapSize-1 {
			keys = append(keys, text[start:end])
			start += len(terms[i-overlapSize+1]) + 1
		}
		end++
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// Group boilerplate by primary language and owner-supplied template. Count a
// repeated full-text capture once so mirrors do not dominate the frequency.
func (c *overlapCorpus) removeBoilerplate() {
	type counts struct {
		texts map[string]bool
		freq  map[string]int
	}
	groups := map[overlapCohort]*counts{}
	for _, d := range c.docs {
		k := overlapCohort{d.lang, d.page.Family}
		if groups[k] == nil {
			groups[k] = &counts{map[string]bool{}, map[string]int{}}
		}
		g := groups[k]
		if g.texts[d.page.Hash] {
			continue
		}
		g.texts[d.page.Hash] = true
		for _, key := range d.keys {
			g.freq[key]++
		}
	}
	for i := range c.docs {
		d := &c.docs[i]
		g := groups[overlapCohort{d.lang, d.page.Family}]
		before := len(d.keys)
		d.keys = slices.DeleteFunc(d.keys, func(key string) bool { n := g.freq[key]; return n >= 3 && n*5 >= len(g.texts)*3 })
		d.page.Removed = before - len(d.keys)
		d.page.Retained = len(d.keys)
		if len(d.keys) >= 8 {
			c.audit.NearEligible++
		} else {
			c.limit("insufficient_distinctive_text")
		}
	}
}

package adapter

import (
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Compare identical full text first, then verify near candidates on complete
// post-filter shingle sets. The prefix index only proposes candidates. For
// Jaccard >= t each set needs >= ceil(t * its size) shared terms. Therefore
// the first shared term must occur in both indexed prefixes in lexical order.
func (c *overlapCorpus) compare() {
	exact := map[overlapSignal][]int{}
	for j, d := range c.docs {
		key := overlapSignal{d.lang, d.page.Hash}
		for _, i := range exact[key] {
			if !c.pair(c.docs[i], d, "exact", 0, 0) {
				return
			}
		}
		exact[key] = append(exact[key], j)
	}
	postings := map[overlapSignal][]int{}
	seen := make([]int, len(c.docs))
	work := 0
	for j, d := range c.docs {
		if len(d.keys) < 8 {
			continue
		}
		prefix := len(d.keys) - (len(d.keys)*overlapMinimum+99)/100 + 1
		for _, term := range d.keys[:prefix] {
			key := overlapSignal{d.lang, term}
			for _, i := range postings[key] {
				if seen[i] == j+1 {
					continue
				}
				seen[i] = j + 1
				left := c.docs[i]
				n, m := len(left.keys), len(d.keys)
				if left.page.Hash == d.page.Hash || min(m, n)*100 < max(m, n)*overlapMinimum {
					continue
				}
				work += n + m
				if c.audit.Verified >= overlapMaxCandidates || work > overlapMaxWork {
					c.limit("verification_limit")
					return
				}
				c.audit.Verified++
				shared := overlapShared(left.keys, d.keys)
				union := m + n - shared
				if shared*100 >= union*overlapMinimum && !c.pair(left, d, "near", shared, union) {
					return
				}
			}
			if len(postings[key]) >= overlapMaxPostings {
				c.limit("posting_limit")
				continue
			}
			postings[key] = append(postings[key], j)
		}
	}
}

func overlapShared(a, b []string) int {
	common := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch strings.Compare(a[i], b[j]) {
		case 0:
			common++
			i++
			j++
		case -1:
			i++
		default:
			j++
		}
	}
	return common
}

func (c *overlapCorpus) pair(x, y overlapDoc, kind string, shared, union int) bool {
	a := c.audit
	if len(a.Pairs) >= overlapMaxPairs {
		c.limit("pair_limit")
		return false
	}
	p := seo.OverlapPair{Kind: kind, Left: x.page, Right: y.page, Review: "inspect_shared_text", Shared: shared, Union: union}
	if kind == "near" {
		p.Jaccard = new(float64(shared) / float64(union))
		a.Near++
	} else {
		a.Exact++
	}
	l, r := p.Left, p.Right
	different := func(one, two string) bool {
		return one != "" && two != "" && !strings.EqualFold(strings.Join(strings.Fields(one), " "), strings.Join(strings.Fields(two), " "))
	}
	if different(l.Title, r.Title) {
		p.Considerations = append(p.Considerations, "different_titles")
	}
	if different(l.Heading, r.Heading) {
		p.Considerations = append(p.Considerations, "different_headings")
	}
	if different(l.Family, r.Family) {
		p.Considerations = append(p.Considerations, "different_families")
	}
	if len(p.Considerations) > 0 {
		p.Review = "compare_intents"
	}
	n := len(p.Considerations)
	if l.Language != r.Language {
		p.Considerations = append(p.Considerations, "language_variants")
	}
	if l.Canonical == r.URL || r.Canonical == l.URL || l.Canonical != "" && l.Canonical == r.Canonical {
		p.Considerations = append(p.Considerations, "canonical_relationship")
	}
	if a, b := c.preferred[l.URL], c.preferred[r.URL]; a == r.URL || b == l.URL || a != "" && a == b {
		p.Considerations = append(p.Considerations, "owner_relationship")
	}
	if c.alternates[[2]string{l.URL, r.URL}] || c.alternates[[2]string{r.URL, l.URL}] {
		p.Considerations = append(p.Considerations, "reciprocal_alternates")
	}
	if l.NoIndex || r.NoIndex {
		p.Considerations = append(p.Considerations, "restricted_indexing")
	}
	if len(p.Considerations) > n {
		p.Review = "check_intended_variant"
	}
	a.Pairs = append(a.Pairs, p)
	return true
}

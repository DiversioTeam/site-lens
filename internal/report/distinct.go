package report

import (
	"fmt"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Keep every address for evidence. Pick a consistent address for counts,
// preferring one open to search when the same text has both kinds.
func (e *evidence) indexContent() {
	e.distinct = map[string]string{}
	e.identity = map[string]string{}
	e.addresses = map[string][]string{}
	group := ruleNumber(e.ruleVersion()) >= 26
	var keys map[string]string
	if group {
		identities := make([]extract.PageIdentity, 0, len(e.pages))
		for _, p := range e.pages {
			identities = append(identities, p.identity())
		}
		keys = extract.PageKeys(identities)
	}
	for u, p := range e.pages {
		key := u
		if group {
			key = keys[u]
		}
		e.identity[u] = key
		old := e.distinct[key]
		if old == "" || e.pages[old].NoIndex && !p.NoIndex || e.pages[old].NoIndex == p.NoIndex && u < old {
			e.distinct[key] = u
		}
		if !p.NoIndex {
			e.addresses[key] = append(e.addresses[key], u)
		}
	}
	for _, a := range e.addresses {
		slices.Sort(a)
	}
}

func (p PageFact) identity() extract.PageIdentity {
	return extract.PageIdentity{URL: p.URL, TextHash: p.TextHash, Title: p.Title, Description: p.MetaDescription,
		Canonical: p.CanonicalURL, TextUnits: p.TextUnits, Images: p.Images, Media: p.Media}
}

func (e evidence) subject(u string) string {
	if key := e.identity[u]; key != "" {
		return key
	}
	return u
}

// Content is the number of saved addresses with a page of their own.
func (c CoverageSummary) Content() int { return c.SavedHTMLPages - c.ForwardingPages }

// PageCount leaves out copies and forwarding pages.
func (c CoverageSummary) PageCount() int { return c.forScore().SavedHTMLPages }

func (c CoverageSummary) forScore() CoverageSummary {
	if c.DistinctPages != nil {
		c.SavedHTMLPages = *c.DistinctPages
	}
	return c
}

func (e evidence) describeGroup(g *IssueGroupSummary) {
	if g.Code == "page_alias" && len(g.Examples) > 0 {
		var examples []IssueExample
		for _, ex := range g.Examples {
			a := e.addresses[e.subject(ex.URL)]
			if len(a) < 2 {
				continue
			}
			title := fmt.Sprintf("The same page has %d addresses", len(a))
			if g.Count == 1 {
				g.Title = title
			} else {
				g.Title = "Several pages have more than one address"
			}
			for _, u := range a[:min(len(a), maxIssueExamplesPerGroup-len(examples))] {
				examples = append(examples, IssueExample{URL: u, Details: title})
			}
		}
		if len(examples) > 0 {
			g.Examples = examples
		}
	}
	if g.Code != "page_alias" {
		seen := map[string]bool{}
		for j, ex := range g.Examples {
			key := e.subject(ex.URL)
			g.Examples[j].SamePage = seen[key]
			seen[key] = true
		}
	}
	if g.Scope == "site" || g.EligibleCount == len(e.pages)+len(e.forward) {
		return
	}
	// A field-specific label is accurate only if it removed a page.
	n := len(e.distinct)
	if extract.SearchOnly(g.Code) && ruleNumber(e.ruleVersion()) >= 23 {
		if g.EligibleCount == len(e.addresses) && len(e.addresses) < len(e.pages) {
			for _, p := range e.pages {
				if p.NoIndex {
					g.PageLabel = "pages open to search"
					return
				}
			}
		}
		n = len(e.addresses)
	}
	if g.EligibleCount == n {
		g.PageLabel = "distinct pages"
	}
}

func (g IssueGroupSummary) pageScope(scope string) string {
	if g.Code == "meta_refresh_redirect" || g.Code == "meta_refresh_loop" {
		if g.Count == 1 {
			return "1 forwarding address"
		}
		return fmt.Sprintf("%d forwarding addresses", g.Count)
	}
	if g.PageLabel != "" {
		label := g.PageLabel
		if g.EligibleCount == 1 {
			label = strings.Replace(label, "pages", "page", 1)
		}
		return fmt.Sprintf("%d of %d %s", g.Count, g.EligibleCount, label)
	}
	return scope + eligiblePages(g.Code)
}

const scriptOnlyReason = "These pages show no content without scripts, and this review does not run scripts"

// closed reports a note about pages that stay out of search.
func (g IssueGroupSummary) closed() bool {
	return g.Severity == seo.IssueInfo && (g.Code == extract.IssueCodeNoindexRobotsMeta || g.Code == extract.IssueCodeXRobotsNoindex)
}

func (g IssueGroupSummary) firstDetails() string {
	if len(g.Examples) == 0 {
		return ""
	}
	return g.Examples[0].Details
}

// commonElement picks the element that most of the pages share. The pages are
// the ones in the row, so copies and pages for review have no vote.
func (g IssueGroupSummary) commonElement(elements, pages []string) string {
	best, most := elements[0], 0
	if g.Code == extract.IssueCodeHeadingLevelSkip {
		return best // These come in pairs.
	}
	for _, s := range elements {
		n := 0
		for _, ex := range g.Examples {
			if slices.Contains(pages, ex.URL) && slices.Contains(ex.Elements, s) {
				n++
			}
		}
		if n > most {
			best, most = s, n
		}
	}
	return best
}

// templateExample finds the code of the shared element on another page.
func (g IssueGroupSummary) templateExample() string {
	for _, ex := range g.Examples {
		for _, s := range ex.Elements {
			if extract.SameElement(s, g.TemplateElement) {
				return s
			}
		}
	}
	return g.TemplateElement
}

func (g IssueGroupSummary) describeExamples(row *PlainFinding, examples []string) {
	if g.Code == "page_alias" {
		row.Problem = g.Title + "."
		row.Examples = examples
	}
	if g.Code == extract.IssueCodeCanonicalInvalid && !g.otherReason {
		row.Problem = "The preferred address is in the wrong part of the page."
		row.Impact = "Search engines ignore it there and may pick another address."
		row.Request = "Move the tag into the head. Look for an element before it that ends the head early"
	}
	if g.Code == extract.IssueCodeCanonicalHostDiffers && !g.otherHost {
		row.Problem = "This address opens, but the code prefers the same address with or without www."
		row.Impact = "People and search engines can find two copies of the site."
		row.Request = "Set up a permanent redirect from this address to the preferred one"
		row.Term = "HTTP 301"
	}
	if g.Code == extract.IssueCodeAISearchCrawlerBlocked && g.Severity == seo.IssueInfo {
		row.Problem = "The site turns away some AI search services by name."
		row.Impact = "That can be a deliberate choice. People who ask these services may not find the site."
		row.Request = "Confirm that this is what you want"
	}
	if g.Code == extract.IssueCodeMainLandmarkMissing && g.Severity == seo.IssueInfo {
		row.Impact = "Screen readers can jump straight to a marked area."
		if !g.skipLink {
			row.Impact += " We saw no long menu that people must listen to first."
		} else if !g.noSkipLink {
			row.Impact += " A link at the top already leads past the menu."
		}
	}
}

func issueCount(counts map[string]int) int {
	n := 0
	for _, v := range counts {
		n += v
	}
	return n
}

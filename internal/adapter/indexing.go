package adapter

import (
	"fmt"
	"sort"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// IndexingDecisions combines page and final-response evidence by document
// identity. The caller supplies the recorded run time, never a replay clock.
func IndexingDecisions(pages []storage.SavedPage, attempts []storage.URLAttempt, asOf string) ([]seo.IndexingDecision, error) {
	decisions, _, err := indexDocuments(pages, attempts, asOf)
	return decisions, err
}

type pageControls struct {
	expiredSource string
	alternates    []seo.HreflangReference
	header        extract.RobotsDirectives
	observed      bool
	canonicals    []seo.CanonicalDeclaration
	preferred     string
}

// Keep HTML and HTTP observations joined by the effective URL, so all outputs
// resolve declarations against the same document.
func indexDocuments(pages []storage.SavedPage, attempts []storage.URLAttempt, asOf string) ([]seo.IndexingDecision, map[string]pageControls, error) {
	byURL := make(map[string]seo.IndexingDecision, len(attempts))
	responses := make(map[string]seo.ResponseHop)
	for _, a := range attempts {
		request := normalize.RedactURL(a.NormalizedURL)
		state := "failed"
		switch seo.AttemptStatus(a.ErrorType) {
		case seo.AttemptRobotsDenied:
			state = "blocked"
		case seo.AttemptFilteredOut, seo.AttemptRobotsUnavailable, seo.AttemptOutOfScope, seo.AttemptBudgetExceeded, seo.AttemptRateLimited:
			state = "unknown"
		default:
			if a.StatusCode != nil && *a.StatusCode == 429 {
				state = "unknown"
			}
			if a.RedirectStatus() != 0 && !seo.AttemptStatus(a.ErrorType).IsRedirectFailure() && a.StatusCode != nil && *a.StatusCode < 400 {
				state = "moved"
			}
		}
		if last, ok := terminalResponse(a); ok {
			url, err := normalize.Normalize(last.RequestURL)
			if err != nil || url == "" {
				return nil, nil, fmt.Errorf("invalid terminal URL for indexing evidence")
			}
			// SavePage retains the first successful representation, even if
			// several aliases ultimately return the same document.
			if _, seen := responses[url]; !seen {
				if last.ContentType == "" {
					last.ContentType = a.ContentType
				}
				responses[url] = last
			}
			byURL[url] = seo.IndexingDecision{URL: url, AsOf: asOf, Crawl: "fetched"}
			if request != url {
				state = "moved"
			}
		} else if a.StatusCode != nil && *a.StatusCode >= 200 && *a.StatusCode < 300 && a.ErrorType == "" {
			state = "fetched"
		}
		if request != "" && byURL[request].Crawl != "fetched" {
			byURL[request] = seo.IndexingDecision{URL: request, AsOf: asOf, Crawl: state}
		}
	}
	saved := make(map[string]bool, len(pages))
	for _, p := range pages {
		if p.StatusCode < 200 || p.StatusCode >= 300 || !isDocument(p.ContentType) {
			continue
		}
		url := normalize.RedactURL(p.NormalizedURL)
		tags, err := p.IndexingMetaTags()
		if err != nil {
			return nil, nil, fmt.Errorf("decode indexing evidence for page %d: %w", p.ID, err)
		}
		d := seo.IndexingDecision{URL: url, AsOf: asOf, Crawl: "fetched"}
		if p.Indexing != nil {
			d.Canonicals = append([]seo.CanonicalDeclaration(nil), p.Indexing.Canonicals...)
			for i := range d.Canonicals {
				d.Canonicals[i].URL = normalize.RedactURL(d.Canonicals[i].URL)
				d.Canonicals[i].Raw = normalize.RedactURL(d.Canonicals[i].Raw)
			}
			d.Exclusions = p.Indexing.Exclusions
			saved[url] = true
		} else if p.CanonicalURL != "" {
			d.Canonicals = []seo.CanonicalDeclaration{extract.CanonicalDeclaration("legacy", url, p.CanonicalURL)}
		}
		d.Directives = extract.DirectiveSources(p.RobotsMeta, tags, nil)
		byURL[url] = d
	}
	out := make([]seo.IndexingDecision, 0, len(byURL))
	controls := make(map[string]pageControls, len(pages))
	for url, d := range byURL {
		hop, observed := responses[url]
		complete := observed && (saved[url] || hop.ContentType != "" && !isDocument(hop.ContentType))
		if observed {
			d.Canonicals = append(d.Canonicals, extract.HTTPCanonicals(url, hop.Links)...)
			d.Directives = append(d.Directives, extract.DirectiveSources("", nil, hop.RobotsTags)...)
		}
		preferred, _ := extract.UniqueCanonical(d.Canonicals)
		extract.ResolveIndexing(&d, complete)
		controls[url] = pageControls{expiredSource: extract.ExpiredSource(d), alternates: extract.HTTPAlternates(url, hop.Links), header: extract.ParseRobotsDirectives(hop.RobotsTags...), observed: observed, canonicals: d.Canonicals, preferred: preferred}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out, controls, nil
}

func isDocument(mime string) bool {
	mediaType, _, _ := strings.Cut(mime, ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "text/html", "application/xhtml+xml":
		return true
	}
	return false
}

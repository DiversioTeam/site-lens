package adapter

import (
	"cmp"
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// PageAccess holds the addresses for the crawler access checks.
type PageAccess struct {
	Start string     // where the starting address ends
	Via   []string   // what it forwards through on the way there
	Pages [][]string // the addresses of each saved page
}

// PageAccessURLs returns the requested starting address and the saved pages
// for the crawler access checks. Addresses of one page form one group, by the
// same definition as in findings and reports. Forwarding pages are left out.
func PageAccessURLs(db *storage.DB, runID int64, seedKey string) (PageAccess, error) {
	start, err := db.PageAccessStart(runID, seedKey)
	if err != nil {
		return PageAccess{}, err
	}
	run, err := db.GetRun(runID)
	if err != nil {
		return PageAccess{}, err
	}
	if run == nil {
		return PageAccess{}, fmt.Errorf("run %d not found", runID)
	}
	pages, err := db.ListPages(runID)
	if err != nil {
		return PageAccess{}, err
	}
	attempts, err := db.ListAttempts(runID)
	if err != nil {
		return PageAccess{}, err
	}
	_, controls, err := indexDocuments(pages, attempts, run.CreatedAt)
	if err != nil {
		return PageAccess{}, err
	}
	inputs, err := issuePagesFromRunData(pages, nil, attempts, controls, false)
	if err != nil {
		return PageAccess{}, err
	}
	// A start that forwards by HTML is judged by its destination, which can be
	// an address that was never read.
	forward, spelling := map[string]string{}, map[string]string{}
	for i, p := range inputs {
		if next := p.ContentSignals.RefreshURL; next != "" {
			key, _ := normalize.Normalize(next)
			forward[p.URL] = key
			spelling[key] = next
		}
		spelling[p.URL] = pages[i].RawURL
	}
	key, _ := normalize.Normalize(cmp.Or(start, seedKey))
	last := map[string]storage.URLAttempt{}
	for _, a := range attempts {
		last[a.NormalizedURL] = a
	}
	via := passed(last[cmp.Or(seedKey, key)])
	first, seen := start, map[string]bool{}
	for forward[key] != "" {
		if seen[key] {
			start = first // A circle has no destination.
			break
		}
		seen[key] = true
		via = append(via, spelling[key])
		key = forward[key]
		via = append(via, passed(last[key])...)
		start = spelling[key]
		// The destination can redirect once more, even to an address that is closed.
		reached, err := db.PageAccessStart(runID, key)
		if err != nil {
			return PageAccess{}, err
		}
		if reached != "" {
			start = reached
			key, _ = normalize.Normalize(reached)
		}
	}
	var identities []extract.PageIdentity
	var requested []string
	for i, p := range inputs {
		if p.ContentSignals.RefreshURL == "" {
			identities = append(identities, p.Identity())
			requested = append(requested, pages[i].RawURL)
		}
	}
	keys := extract.PageKeys(identities)
	index := map[string]int{}
	var groups [][]string
	for i, p := range identities {
		key := keys[p.URL]
		if at, seen := index[key]; seen {
			groups[at] = append(groups[at], requested[i])
			continue
		}
		index[key] = len(groups)
		groups = append(groups, []string{requested[i]})
	}
	return PageAccess{start, via, groups}, nil
}

// passed returns the addresses that redirected in the last try of a request.
func passed(a storage.URLAttempt) []string {
	var via []string
	for _, h := range a.Hops {
		if h.Try != a.Hops[len(a.Hops)-1].Try || h.StatusCode/100 != 3 || h.StatusCode == 304 || h.ResolvedURL == "" {
			continue
		}
		via = append(via, h.RequestURL)
	}
	return via
}

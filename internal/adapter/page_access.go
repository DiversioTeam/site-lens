package adapter

import (
	"fmt"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

// PageAccessURLs returns the requested starting address and the saved pages
// for the crawler access checks. Addresses of one page form one group, by the
// same definition as in findings and reports. Forwarding pages are left out.
func PageAccessURLs(db *storage.DB, runID int64, seedKey string) (string, [][]string, error) {
	start, err := db.PageAccessStart(runID, seedKey)
	if err != nil {
		return "", nil, err
	}
	run, err := db.GetRun(runID)
	if err != nil {
		return "", nil, err
	}
	if run == nil {
		return "", nil, fmt.Errorf("run %d not found", runID)
	}
	pages, err := db.ListPages(runID)
	if err != nil {
		return "", nil, err
	}
	attempts, err := db.ListAttempts(runID)
	if err != nil {
		return "", nil, err
	}
	_, controls, err := indexDocuments(pages, attempts, run.CreatedAt)
	if err != nil {
		return "", nil, err
	}
	inputs, err := issuePagesFromRunData(pages, nil, attempts, controls)
	if err != nil {
		return "", nil, err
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
	return start, groups, nil
}

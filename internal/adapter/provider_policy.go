package adapter

import (
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// CaptureProviderPolicy joins current run evidence once. Later reads never
// fetch fresh policy, consume a changed config or silently update the registry.
func CaptureProviderPolicy(db *storage.DB, runID int64, sched *crawl.Scheduler, priorityURLs []string, cfg seo.ProviderPolicyConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := cfg.ValidateTargets(priorityURLs); err != nil {
		return err
	}
	run, err := db.GetRun(runID)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("provider policy run %d missing", runID)
	}
	pages, err := db.ListPages(runID)
	if err != nil {
		return err
	}
	attempts, err := db.ListAttempts(runID)
	if err != nil {
		return err
	}
	indexing, err := IndexingDecisions(pages, attempts, run.CreatedAt)
	if err != nil {
		return err
	}
	date, _, _ := strings.Cut(run.CreatedAt, " ")
	date, _, _ = strings.Cut(date, "T")
	snapshot, err := sched.ProviderPolicy(priorityURLs, indexing, cfg, date)
	if err != nil {
		return err
	}
	return db.SaveProviderPolicy(runID, snapshot)
}

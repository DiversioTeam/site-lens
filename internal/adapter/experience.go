package adapter

import (
	"fmt"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// LoadExperience never launches a browser or substitutes field and lab data.
func LoadExperience(db *storage.DB, runID int64, scans ...seo.AxeScan) (*report.ExperienceSummary, error) {
	sets, err := db.Experience(runID)
	if err != nil {
		return nil, err
	}
	if len(scans) > 0 {
		run, err := db.GetRun(runID)
		if err != nil {
			return nil, err
		}
		if run == nil {
			return nil, fmt.Errorf("experience: unknown run %d", runID)
		}
		for _, scan := range scans {
			if err := analytics.ValidateAxeScan(scan); err != nil {
				return nil, err
			}
		}
		at := run.CreatedAt
		if t, err := time.Parse(time.DateTime, at); err == nil {
			at = t.UTC().Format(time.RFC3339)
		}
		sets = append(sets, seo.ExperienceEvidence{Version: 1, CollectedAt: at, Axe: scans})
	}
	return report.SummarizeExperience(sets), nil
}

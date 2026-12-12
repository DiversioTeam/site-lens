package adapter

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// AuditEntities derives a separate review from the original run configuration
// and evidence. It does not alter scored findings or invoke any provider.
func AuditEntities(db *storage.DB, runID int64, pages []storage.SavedPage, configJSON string) (*seo.EntityAudit, error) {
	var cfg struct {
		Profiles []seo.EntityProfile `json:"entity_profiles"`
	}
	if strings.TrimSpace(configJSON) != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return nil, fmt.Errorf("invalid saved entity profile settings")
		}
		if err := seo.ValidateEntityProfiles(cfg.Profiles); err != nil {
			return nil, err
		}
	}
	m := map[int64]*storage.SavedPage{}
	for i := range pages {
		p := &pages[i]
		if p.RunID == runID && p.StatusCode >= 200 && p.StatusCode < 300 && isDocument(p.ContentType) {
			m[p.ID] = p
		}
	}
	a := &seo.EntityAudit{Version: extract.EntityVersion}
	err := db.VisitEntityEvidence(runID, func(id int64, blocks []seo.JSONLDRecord, passages *seo.PassageSet) error {
		p := m[id]
		if p == nil {
			return nil
		}
		var markup *seo.EntityMarkup
		if p.Indexing != nil {
			markup = p.Indexing.Markup
		}
		d := extract.AuditEntityPage(p.NormalizedURL, p.Lang, markup, blocks, passages, cfg.Profiles)
		a.Coverage.Add(d)
		a.Pages = append(a.Pages, d)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(a.Pages, func(i, j int) bool { return a.Pages[i].URL < a.Pages[j].URL })
	return a, nil
}

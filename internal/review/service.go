// Package review supplies offline operations shared by the CLI and the local
// review interface. Neither surface owns release logic or imports the other.
package review

import (
	"fmt"
	"time"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

type Service struct {
	DB         *storage.DB
	Reevaluate bool
}

func (s Service) Run(id int64) (report.RunSnapshot, error) {
	if s.DB == nil || id < 1 {
		return report.RunSnapshot{}, fmt.Errorf("a local database and positive run ID are required")
	}
	return adapter.LoadRunSnapshot(s.DB, id, s.Reevaluate)
}
func (s Service) Inventory(id int64) (*report.DiscoveryAudit, error) {
	r, err := s.Run(id)
	if err != nil {
		return nil, err
	}
	return report.AuditDiscovery(r), nil
}
func (s Service) Compare(base, target int64) (report.RunDiff, error) {
	b, err := s.Run(base)
	if err != nil {
		return report.RunDiff{}, err
	}
	t, err := s.Run(target)
	if err != nil {
		return report.RunDiff{}, err
	}
	return report.Compare(b, t), nil
}
func (s Service) Check(base, target int64, c config.ReleaseContract, asOf time.Time) (report.ReleaseResult, error) {
	b, err := s.Run(base)
	if err != nil {
		return report.ReleaseResult{}, err
	}
	t, err := s.Run(target)
	if err != nil {
		return report.ReleaseResult{}, err
	}
	return report.CheckRelease(b, t, c, asOf)
}

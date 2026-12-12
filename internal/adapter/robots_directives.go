package adapter

import (
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// A missing history table, an intermediate response, or an unsuccessful fetch
// provides no evidence of the final resource's indexing policy.
func terminalResponse(a storage.URLAttempt) (seo.ResponseHop, bool) {
	if len(a.Hops) == 0 || a.StatusCode == nil || (a.ErrorType != "" && a.ErrorType != string(seo.AttemptSuccess)) {
		return seo.ResponseHop{}, false
	}
	last := a.Hops[len(a.Hops)-1]
	if last.StatusCode == 304 && last.Conditional && last.RevalidatedFrom > 0 && last.Termination == "revalidated" && *a.StatusCode == 200 && !last.Truncated {
		return last, true
	}
	if last.StatusCode != *a.StatusCode || last.StatusCode < 200 || last.StatusCode >= 300 ||
		last.StatusCode == 204 || last.StatusCode == 205 || last.StatusCode == 206 || last.Truncated {
		return seo.ResponseHop{}, false
	}
	return last, true
}

func terminalDirectives(a storage.URLAttempt) (extract.RobotsDirectives, bool) {
	last, observed := terminalResponse(a)
	return extract.ParseRobotsDirectives(last.RobotsTags...), observed
}

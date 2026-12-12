package report

import "encoding/json"

// RenderJSON renders ReportData as stable, human- and agent-readable indented JSON.
func RenderJSON(data ReportData) ([]byte, error) {
	return json.MarshalIndent(data, "", "  ")
}

// RenderDiffJSON renders a RunDiff as indented JSON.
func RenderDiffJSON(diff RunDiff) ([]byte, error) {
	return json.MarshalIndent(diff, "", "  ")
}

// UnmarshalJSON reads both the v2 comparison and the unversioned v1 diff.
// Old files contain only the displayed samples, so the sample sizes are the
// only available counts. Numeric v1 health values decode into the v2 pointers.
func (d *RunDiff) UnmarshalJSON(data []byte) error {
	type wire RunDiff
	var parsed wire
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	if parsed.GeneratorVersion == "" {
		parsed.URLCounts = URLChangeCounts{
			Added: len(parsed.AddedURLs), Removed: len(parsed.RemovedURLs),
			FixedBroken: len(parsed.FixedBrokenURLs), NewlyBroken: len(parsed.NewlyBrokenURLs),
		}
	}
	*d = RunDiff(parsed)
	return nil
}

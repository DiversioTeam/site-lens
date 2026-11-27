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

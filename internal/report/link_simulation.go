package report

import (
	"fmt"
	"strings"
)

type LinkProposal struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Anchor string `json:"anchor"`
	Owner  string `json:"owner"`
	Retest string `json:"retest"`
}

type PathChange struct {
	URL    string `json:"url"`
	Before *int   `json:"observed_clicks"`
	After  int    `json:"simulated_clicks"`
}

type LinkSimulation struct {
	Version    int            `json:"version"`
	Kind       string         `json:"kind"`
	RunID      int64          `json:"run_id"`
	Pages      int            `json:"documents"`
	Incomplete bool           `json:"incomplete_sample"`
	Before     int            `json:"observed_reachable"`
	After      int            `json:"simulated_reachable"`
	Improved   int            `json:"improved_paths"`
	Omitted    int            `json:"omitted_paths"`
	Links      []LinkProposal `json:"proposed_links"`
	Changes    []PathChange   `json:"changes"`
}

func LinkSimulationMarkdown(s *LinkSimulation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Internal link simulation · run %d\n\n%d of %d documents reachable in the saved graph. %d would be reachable in the simulation. Proposed links · %d. Newly reachable or closer documents · %d.\n\n", s.RunID, s.Before, s.Pages, s.After, len(s.Links), s.Improved)
	b.WriteString("This offline scenario makes no edits and predicts no ranking changes. ")
	if s.Incomplete {
		b.WriteString("The crawl is incomplete. Other routes may exist.")
	}
	b.WriteString("\n\n")
	for i, l := range s.Links {
		fmt.Fprintf(&b, "%d. %s → %s · %s · owner %s · retest %s\n", i+1, indexCell(l.Source), indexCell(l.Target), indexCell(l.Anchor), indexCell(l.Owner), indexCell(l.Retest))
	}
	b.WriteString("\n")
	if len(s.Changes) > 0 {
		b.WriteString("| Document | Observed clicks | Simulated clicks |\n|---|---:|---:|\n")
		for _, c := range s.Changes {
			before := "No path observed"
			if c.Before != nil {
				before = fmt.Sprint(*c.Before)
			}
			fmt.Fprintf(&b, "| %s | %s | %d |\n", indexCell(c.URL), before, c.After)
		}
	}
	if s.Omitted > 0 {
		fmt.Fprintf(&b, "\n%d further changes omitted.\n", s.Omitted)
	}
	return b.String()
}

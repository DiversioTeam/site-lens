package main

import (
	"fmt"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/report"
)

// Sharing has its own command to prevent accidentally selecting a detailed
// private report format. No report package or current pointer is registered.
func cmdReportExport(flags, globalFlags map[string]string) error {
	for key, value := range flags {
		switch key {
		case "run", "out":
		case "read-only", "re-eval":
			if !boolFlag(flags, key) || value == "" {
				return fmt.Errorf("report export: expected a boolean flag")
			}
		default:
			return fmt.Errorf("report export: unsupported flag (use --run, --out, --read-only or --re-eval)")
		}
	}
	runID, err := requiredRunID("report export", flags)
	if err != nil {
		return err
	}
	out := strings.TrimSpace(flags["out"])
	if out == "" || out == flagValueTrue {
		return fmt.Errorf("report export: --out <new-directory> is required")
	}
	db, _, err := openDBMode(globalFlags, true)
	if err != nil {
		return fmt.Errorf("report export: cannot open the local database for reading")
	}
	defer db.Close()

	if err := requireReportPages(db, runID); err != nil {
		return err
	}
	data, err := adapter.LoadReportData(db, runID, adapter.ReportLoadOptions{EvaluateInMemory: boolFlag(flags, "re-eval")})
	if err != nil {
		// Adapter errors can contain raw stored URLs. Diagnose them privately.
		return fmt.Errorf("report export: cannot load the run. Check the run ID and database using report generate --read-only")
	}
	if err := report.WriteShareable(data, out); err != nil {
		return fmt.Errorf("report export: %w", err)
	}
	fmt.Println("Created a redacted summary in index.html, summary.md and summary.json. Review the aggregate counts before sharing.")
	return nil
}

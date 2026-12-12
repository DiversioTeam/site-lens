package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
)

func cmdExperience(args []string, globalFlags map[string]string) error {
	flags, pos := parseFlags(args)
	if len(pos) != 1 || (pos[0] != "import" && pos[0] != "summary") {
		return fmt.Errorf("experience expects import or summary")
	}
	summary := pos[0] == "summary"
	values, switches := "run file", ""
	if summary {
		values, switches = "run format", "read-only"
	}
	if err := validateFlags(args, values, switches, 1); err != nil {
		return err
	}
	id, err := requiredRunID("experience "+pos[0], flags)
	if err != nil {
		return err
	}
	if !summary && flags["file"] == "" {
		return fmt.Errorf("experience import requires --file")
	}
	db, _, err := openDBMode(globalFlags, summary)
	if err != nil {
		return err
	}
	defer db.Close()
	if summary {
		run, err := adapter.LoadRunSnapshot(db, id, false)
		if err != nil {
			return err
		}
		s := run.Experience
		switch flags["format"] {
		case "", "json":
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(s)
		case "markdown", "md":
			if s == nil {
				fmt.Println("No experience observations recorded.")
			} else {
				fmt.Print(report.ExperienceMarkdown(s))
			}
		case "html":
			fmt.Print(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Site Lens · Experience evidence</title><style>body{max-width:78rem;margin:auto;padding:2rem;font:1rem/1.5 system-ui,sans-serif;color:#153933}table{width:100%;border-collapse:collapse}td,th{text-align:left;border-bottom:1px solid #adbfb8;padding:.5rem}</style><main><h1>Site Lens</h1>`)
			if s == nil {
				fmt.Print("<p>No experience observations recorded.</p>")
			} else {
				fmt.Print(report.ExperienceHTML(s))
			}
			fmt.Println("</main></html>")
		default:
			return fmt.Errorf("experience summary expects json, markdown or html")
		}
		return nil
	}
	run, err := db.GetRun(id)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("unknown run %d", id)
	}
	site, err := db.GetSite(run.SiteID)
	if err != nil {
		return err
	}
	if site == nil {
		return fmt.Errorf("unknown site for run")
	}
	base := site.BaseURL
	if cfg, err := storage.UnmarshalConfig(run.ConfigJSON); err == nil && cfg.SeedURL != "" {
		base = cfg.SeedURL
	}
	raw, err := observationFile(flags["file"])
	if err != nil {
		return err
	}
	e, err := analytics.ParseExperience(raw, base)
	if err != nil {
		return err
	}
	if err := db.SaveExperience(id, e); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]int{"field": len(e.Field), "lab": len(e.Lab), "axe": len(e.Axe), "manual": len(e.Manual)})
}

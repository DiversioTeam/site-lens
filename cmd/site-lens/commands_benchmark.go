package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/report"
)

func cmdBenchmark(args []string, globalFlags map[string]string) error {
	flags, extra := parseFlags(args)
	for k := range flags {
		switch k {
		case "run", "questions", "recorded", "split", "format", "read-only":
		default:
			return fmt.Errorf("unknown benchmark option --%s", k)
		}
	}
	if len(extra) > 0 {
		return fmt.Errorf("benchmark expects named options")
	}
	id, err := requiredRunID("benchmark", flags)
	if err != nil {
		return err
	}
	format := flags["format"]
	if format != "" && format != "md" && format != "markdown" && format != "json" {
		return fmt.Errorf("benchmark format must be markdown or json")
	}
	read := func(key string) ([]byte, error) {
		p := flags[key]
		if p == "" || p == flagValueTrue {
			return nil, fmt.Errorf("benchmark requires --%s <file.json>", key)
		}
		file, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return analytics.ReadExport(file)
	}
	panel, err := read("questions")
	if err != nil {
		return err
	}
	var recorded []byte
	if _, ok := flags["recorded"]; ok {
		recorded, err = read("recorded")
		if err != nil {
			return err
		}
	}
	db, _, err := openDBMode(globalFlags, true)
	if err != nil {
		return err
	}
	defer db.Close()
	r, err := adapter.BenchmarkRetrieval(db, id, panel, recorded, flags["split"])
	if err != nil {
		return err
	}
	if format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	_, err = fmt.Print(report.RetrievalMarkdown(r))
	return err
}

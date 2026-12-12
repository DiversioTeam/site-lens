package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/DiversioTeam/site-lens/internal/ruleaudit"
)

func cmdRules(args []string) error {
	if err := validateFlags(args, "file format", "", 1); err != nil {
		return err
	}
	flags, pos := parseFlags(args)
	if len(pos) != 1 || pos[0] != "review" || flags["file"] == "" {
		return fmt.Errorf("rules review requires --file <quarter.json>")
	}
	raw, err := observationFile(flags["file"])
	if err != nil {
		return err
	}
	data, err := ruleaudit.Evaluate(raw)
	if err != nil {
		return err
	}
	switch flags["format"] {
	case "", "json":
		return json.NewEncoder(os.Stdout).Encode(data)
	case "md", "markdown":
		_, err = fmt.Print(ruleaudit.Markdown(data))
		return err
	default:
		return fmt.Errorf("rules review supports json or markdown")
	}
}

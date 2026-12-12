package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/review"
)

// Desk mutations produce new owner files only. Existing SQLite evidence,
// contracts and plans remain read-only.
func cmdDesk(args []string, global map[string]string) error {
	if len(args) == 0 {
		return fmt.Errorf("desk requires init, assign, waive, explain, retest, contract or share")
	}
	sub := args[0]
	fields := map[string]string{
		"init":     "base contract as-of out",
		"assign":   "run file id owner note retest out",
		"waive":    "run file id owner reason expires out",
		"explain":  "run file id",
		"retest":   "run file id target as-of out revision",
		"contract": "file out",
		"share":    "run file out",
	}
	allowed, ok := fields[sub]
	if !ok {
		return fmt.Errorf("unknown desk operation %q", sub)
	}
	if err := validateFlags(args[1:], allowed, "", 0); err != nil {
		return err
	}
	flags, _ := parseFlags(args[1:])
	date := flags["as-of"]
	if date == "" {
		date = time.Now().UTC().Format(time.DateOnly)
	}
	write := func(data any) error {
		if flags["out"] == "" {
			return fmt.Errorf("desk %s requires a new --out file", sub)
		}
		return writeNewPrivateFile(context.Background(), flags["out"], func(w io.Writer) error {
			return json.NewEncoder(w).Encode(data)
		})
	}
	if sub == "init" {
		id, err := requiredRunID("desk init", map[string]string{"run": flags["base"]})
		if err != nil {
			return fmt.Errorf("desk init requires a positive --base run")
		}
		if flags["contract"] == "" {
			return fmt.Errorf("desk init requires --contract")
		}
		contract, err := config.LoadReleaseContract(flags["contract"])
		if err != nil {
			return err
		}
		p, err := review.NewPlan(id, contract, date)
		if err != nil {
			return err
		}
		return write(p)
	}
	if flags["file"] == "" {
		return fmt.Errorf("desk %s requires --file", sub)
	}
	raw, err := observationFile(flags["file"])
	if err != nil {
		return err
	}
	if sub == "contract" {
		p, err := review.ParsePlan(raw)
		if err != nil {
			return err
		}
		return write(p.Contract)
	}
	run, err := requiredRunID("desk "+sub, flags)
	if err != nil {
		return err
	}
	db, _, err := openDBMode(global, true)
	if err != nil {
		return err
	}
	defer db.Close()
	service := review.Service{DB: db}
	target, err := service.Run(run)
	if err != nil {
		return err
	}
	desk, err := service.Build(target, raw)
	if err != nil {
		return err
	}
	if sub == "share" {
		if flags["out"] == "" {
			return fmt.Errorf("desk share requires a new --out directory")
		}
		return desk.WriteSummary(flags["out"])
	}
	id := flags["id"]
	if id == "" {
		return fmt.Errorf("desk %s requires --id <control-id>", sub)
	}
	switch sub {
	case "assign":
		p, err := desk.Assign(review.Assignment{ID: id, Owner: flags["owner"], Note: flags["note"], Retest: flags["retest"]})
		if err != nil {
			return err
		}
		return write(p)
	case "waive":
		p, err := desk.Waive(id, flags["owner"], flags["reason"], flags["expires"])
		if err != nil {
			return err
		}
		return write(p)
	case "explain":
		item, err := desk.Explain(id)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(item)
	case "retest":
		later, err := requiredRunID("desk retest", map[string]string{"run": flags["target"]})
		if err != nil {
			return fmt.Errorf("desk retest requires --target <later-run-id>")
		}
		item, plan, err := service.Retest(desk, id, later, date, flags["revision"])
		if err != nil {
			return err
		}
		if flags["out"] != "" {
			if err := write(plan); err != nil {
				return err
			}
		}
		return json.NewEncoder(os.Stdout).Encode(item)
	}
	return fmt.Errorf("unexpected desk operation")
}

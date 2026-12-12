package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/review"
)

// checkExit indicates that a verdict has already been emitted. Other
// commands continue to use the ordinary stderr and nonzero error contract.
type checkExit int

func (c checkExit) Error() string { return fmt.Sprintf("release check exited %d", int(c)) }

func emitCheckError(err error) error {
	if writeErr := json.NewEncoder(os.Stdout).Encode(struct {
		Version int    `json:"version"`
		Verdict string `json:"verdict"`
		Error   string `json:"error"`
	}{1, report.ReleaseError, normalize.Redact(err.Error())}); writeErr != nil {
		return writeErr
	}
	return checkExit(1)
}

func cmdCheck(args []string, global map[string]string) error {
	result, format, err := evaluateCheck(args, global)
	if err != nil {
		return emitCheckError(err)
	}
	if format == "markdown" || format == "md" {
		_, err = io.WriteString(os.Stdout, report.ReleaseMarkdown(result))
	} else {
		err = json.NewEncoder(os.Stdout).Encode(result)
	}
	if err != nil {
		return err
	}
	switch result.Verdict {
	case report.ReleasePass:
		return nil
	case report.ReleaseRegression:
		return checkExit(2)
	case report.ReleaseIncomplete:
		return checkExit(3)
	default:
		return checkExit(1)
	}
}

func evaluateCheck(args []string, global map[string]string) (report.ReleaseResult, string, error) {
	var result report.ReleaseResult
	if err := validateFlags(args, "base target contract format out", "read-only re-eval", 0); err != nil {
		return result, "", err
	}
	flags, _ := parseFlags(args)
	format := flags["format"]
	if format != "" && format != "json" && format != "md" && format != "markdown" {
		return result, "", fmt.Errorf("check --format must be json or markdown")
	}
	if _, ok := flags["read-only"]; ok && !boolFlag(flags, "read-only") {
		return result, "", fmt.Errorf("check always uses a read-only database")
	}
	base, err := strconv.ParseInt(flags["base"], 10, 64)
	if err != nil || base <= 0 {
		return result, "", fmt.Errorf("check requires --base <positive run id>")
	}
	target, err := strconv.ParseInt(flags["target"], 10, 64)
	if err != nil || target <= 0 || base == target {
		return result, "", fmt.Errorf("check requires a distinct --target <positive run id>")
	}
	if flags["contract"] == "" {
		return result, "", fmt.Errorf("check requires --contract <file.json>")
	}
	c, err := config.LoadReleaseContract(flags["contract"])
	if err != nil {
		return result, "", err
	}
	db, _, err := openDBMode(global, true)
	if err != nil {
		return result, "", err
	}
	defer db.Close()
	reEval := boolFlag(flags, "re-eval")
	result, err = (review.Service{DB: db, Reevaluate: reEval}).Check(base, target, c, time.Now())
	if err != nil {
		return result, "", err
	}
	if out := strings.TrimSpace(flags["out"]); out != "" {
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return result, "", fmt.Errorf("create decision file: %w", err)
		}
		writeErr := json.NewEncoder(f).Encode(result)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(out)
			if writeErr != nil {
				return result, "", writeErr
			}
			return result, "", closeErr
		}
	}
	return result, format, nil
}

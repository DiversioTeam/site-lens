package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/adapter"
	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/listings"
	"github.com/DiversioTeam/site-lens/internal/parity"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/review"
)

type reviewOutput struct {
	Title, Domain, Kind string
	PanelHash           string
	Run                 int64
	Data                any
	Summary             string
	Details             template.HTML
}

func cmdReview(args []string, globalFlags map[string]string) error {
	if err := validateFlags(args, "run questions file format out", "read-only", 1); err != nil {
		return fmt.Errorf("review: %w", err)
	}
	flags, pos := parseFlags(args)
	if len(pos) != 1 || pos[0] != "claims" && pos[0] != "intent" && pos[0] != "outcomes" && pos[0] != "answers" && pos[0] != "profile" && pos[0] != "desk" && pos[0] != "parity" && pos[0] != "listings" {
		return fmt.Errorf("review expects claims, intent, outcomes, answers, profile, listings, parity or desk")
	}
	if _, ok := flags["read-only"]; ok && !boolFlag(flags, "read-only") {
		return fmt.Errorf("review always opens the evidence database read-only")
	}
	if (pos[0] == "answers") != (flags["questions"] != "") {
		return fmt.Errorf("--questions is required exclusively for review answers")
	}
	id, err := requiredRunID("review "+pos[0], flags)
	if err != nil {
		return err
	}
	format := strings.ToLower(flags["format"])
	if format == "" {
		format = "markdown"
		if flags["out"] != "" {
			format = "all"
		}
	}
	if format != "json" && format != "html" && format != "markdown" && format != "md" && format != "all" {
		return fmt.Errorf("review expects markdown, html, json or all")
	}
	if (format == "all") != (flags["out"] != "") {
		return fmt.Errorf("use --format all with --out <new-directory>, or choose one format for stdout")
	}
	if flags["file"] == "" {
		return fmt.Errorf("review requires a local --file plan")
	}
	raw, err := observationFile(flags["file"])
	if err != nil {
		return fmt.Errorf("read review plan: %w", err)
	}
	db, _, err := openDBMode(globalFlags, true)
	if err != nil {
		return err
	}
	defer db.Close()
	service := review.Service{DB: db}
	snap, err := service.Run(id)
	if err != nil {
		return err
	}
	v := reviewOutput{Domain: snap.BaseDomain, Run: id, Kind: pos[0]}
	switch v.Kind {
	case "listings":
		a, err := listings.Review(snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Local listing evidence"
		v.Data = a
		if format != "json" {
			v.Summary = listings.Markdown(a)
			v.Details = listings.HTML(a)
		}

	case "parity":
		a, err := parity.Review(db, snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Recorded channel parity"
		v.Data = a
		if format != "json" {
			v.Summary = parity.Markdown(a)
			v.Details = parity.HTML(a)
		}

	case "profile":
		profile, err := config.ParseProfile(raw)
		if err != nil {
			return err
		}
		a, err := adapter.AuditProfile(snap, profile)
		if err != nil {
			return err
		}
		v.Title = "Site profile"
		v.Data = a
		if format != "json" {
			v.Summary = report.ProfileMarkdown(a)
			v.Details = report.ProfileHTML(a)
		}
	case "desk":
		a, err := service.Build(snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Release review"
		v.Data = a
		if format != "json" {
			v.Summary = review.Markdown(a)
			v.Details = review.HTML(a)
		}

	case "answers":
		panel, err := observationFile(flags["questions"])
		if err != nil {
			return fmt.Errorf("read frozen panel: %w", err)
		}
		a, err := adapter.AuditAnswers(db, snap, panel, raw)
		if err != nil {
			return err
		}
		v.Title = "Answer evidence"
		v.PanelHash = a.PanelHash
		v.Data = a
		if format != "json" {
			v.Summary = report.AnswersMarkdown(a)
			v.Details = report.AnswersHTML(a)
		}
	case "claims":
		a, err := adapter.AuditClaims(db, snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Dated claims"
		v.Data = a
		if format != "json" {
			v.Summary = report.ClaimsMarkdown(a)
			v.Details = report.ClaimsHTML(a)
		}
	case "intent":
		a, err := adapter.AuditIntent(db, snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Search intent"
		v.Data = a
		if format != "json" {
			v.Summary = report.IntentMarkdown(a)
			v.Details = report.IntentHTML(a)
		}
	case "outcomes":
		a, err := adapter.AuditOutcomes(db, snap, raw)
		if err != nil {
			return err
		}
		v.Title = "Release outcomes"
		v.Data = a
		if format != "json" {
			v.Summary = report.OutcomesMarkdown(a)
			v.Details = report.OutcomesHTML(a)
		}
	}
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v.Data)
	case "markdown", "md":
		_, err = fmt.Print(v.Summary)
		return err
	case "html":
		return reviewDocument.Execute(os.Stdout, v)
	default:
		return writeReviewBundle(flags["out"], v, raw)
	}
}

// The destination must be new and private. Write the manifest last so an
// interrupted export cannot look complete. Never copy the plan or database.
func writeReviewBundle(path string, v reviewOutput, raw []byte) error {
	var html strings.Builder
	if err := reviewDocument.Execute(&html, v); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0700); err != nil {
		return fmt.Errorf("review requires a new directory: %w", err)
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	hashes := map[string]string{}
	write := func(name string, value any) error {
		f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		h := sha256.New()
		w := io.MultiWriter(f, h)
		if content, ok := value.(string); ok {
			_, err = io.WriteString(w, content)
		} else {
			err = json.NewEncoder(w).Encode(value)
		}
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			hashes[name] = fmt.Sprintf("%x", h.Sum(nil))
		}
		return err
	}
	if err = write("review.json", v.Data); err != nil {
		return err
	}
	if err = write("review.html", html.String()); err != nil {
		return err
	}
	if err = write("summary.md", v.Summary); err != nil {
		return err
	}
	manifest := map[string]any{"version": 1, "kind": v.Kind, "run_id": v.Run, "plan_sha256": fmt.Sprintf("%x", sha256.Sum256(raw)), "files_sha256": hashes}
	if v.PanelHash != "" {
		manifest["panel_sha256"] = v.PanelHash
		manifest["recording_sha256"] = manifest["plan_sha256"]
		delete(manifest, "plan_sha256")
	}
	if err = write("manifest.json", manifest); err != nil {
		return err
	}
	fmt.Printf("Private %s review for run %d · %s\n", v.Kind, v.Run, path)
	return nil
}

var reviewDocument = template.Must(template.New("review").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>{{.Title}} · {{.Domain}} · Site Lens</title>
<style>
:root{color-scheme:light;--ink:#163932;--sub:#465f5b;--line:#c7d5cc;--accent:#006053}
*{box-sizing:border-box}body{margin:0;background:#f5f6f0;color:var(--ink);font:16px/1.55 system-ui,sans-serif}
main{max-width:78rem;margin:auto;padding:clamp(14px,4vw,52px);overflow-wrap:anywhere}
header{border-top:5px solid var(--accent);padding-top:16px}
header small,footer{font-size:.84rem;color:var(--sub)}
h1{font:500 clamp(2rem,5vw,3.6rem)/1.08 Georgia,serif;letter-spacing:-.035em;margin:.45em 0 .2em}
h2{border-top:1px solid var(--line);margin:22px 0 12px;padding-top:18px;font-size:1.32rem}h3{margin:1.6rem 0 .6rem}
p{margin:.65em 0}ul{padding-left:1.3em}section{margin-bottom:24px}
bdi,code{overflow-wrap:anywhere}code{font-size:.92em}
table{border-collapse:collapse;background:white;width:100%;font-size:.9rem;margin:8px 0;min-width:40rem}
th,td{border-bottom:1px solid var(--line);padding:11px 12px;text-align:left;vertical-align:top;min-width:6rem}
th{background:#dfebe5;font-size:.82rem}summary{cursor:pointer;color:var(--accent);font-weight:600}
summary:focus-visible{outline:3px solid #99420f;outline-offset:4px}details{margin:.65em 0}
.muted{color:var(--sub)}.notice{border-left:4px solid #b17c28;background:#fff7e6;padding:12px}
footer{border-top:1px solid var(--line);margin-top:24px;padding-top:16px}
@media(max-width:690px){table{display:block;overflow-x:auto;min-width:0}td,th{min-width:8rem}h2{font-size:1.15rem}}
@media print{body{background:white}main{padding:0}table{min-width:0;font-size:10pt}td,th{min-width:0;padding:5px}tr{break-inside:avoid}}
</style></head><body>
<main><header><small>Site Lens · Private offline review · Run {{.Run}}</small><h1><bdi>{{.Domain}}</bdi></h1></header>
{{.Details}}
<footer>Keep this report private. It can include source excerpts, page addresses or aggregated measurements. Reviews leave stored crawl findings and release decisions unchanged.</footer></main></body></html>`))

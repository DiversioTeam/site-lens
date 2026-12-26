package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// This is an allowlist, independent of the private report wire format. Keep
// every free-text field local. Even map keys and rule codes can be user input.
type shareMetric struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type shareSummary struct {
	Version  string        `json:"version"`
	Limited  bool          `json:"limited"`
	Coverage []shareMetric `json:"coverage"`
	Findings []shareMetric `json:"findings"`
}

func shareView(data ReportData) shareSummary {
	// Use only built-in page rules and their known severity. Never export a
	// stored category, provider identity or custom title as a group label.
	totals := map[seo.IssueSeverity]int{}
	for _, group := range data.IssueGroups {
		if rule, ok := extract.IssueRuleDefinition(group.Code); ok && subjectScope(rule.Code) == "page" && group.Scope == "page" {
			severity := rule.Severity
			switch group.Severity {
			case seo.IssueError, seo.IssueWarning, seo.IssueInfo:
				severity = group.Severity // This run can treat a finding as a note.
			}
			hints := min(max(0, group.InfoPages), group.Count)
			if severity == seo.IssueInfo {
				hints = 0
			}
			totals[severity] += group.Count - hints
			totals[seo.IssueInfo] += hints
		}
	}
	return shareSummary{
		Version: "site-lens-share-v1",
		Limited: data.Health.Overall == nil || data.Health.UnavailableReason != "",
		Coverage: []shareMetric{
			{"observed_urls", "Observed URLs", data.Coverage.ObservedURLs},
			{"saved_html_pages", "Saved HTML pages", data.Coverage.SavedHTMLPages},
			{"redirected_urls", "Redirected URLs", data.Coverage.RedirectURLCount},
			{"broken_urls", "Broken URLs", data.Coverage.BrokenURLCount},
			{"noindex_pages", "HTML pages with noindex", data.Coverage.NoindexPages},
			{"nosnippet_pages", "HTML pages with nosnippet", data.Coverage.NoSnippetPages},
		},
		Findings: []shareMetric{
			{"error", "Errors", totals[seo.IssueError]},
			{"warning", "Warnings", totals[seo.IssueWarning]},
			{"info", "Informational", totals[seo.IssueInfo]},
		},
	}
}

func (s shareSummary) markdown() []byte {
	var b bytes.Buffer
	b.WriteString("# Site Lens · Redacted audit summary\n\n")
	if s.Limited {
		b.WriteString("**Limited evidence.** Missing checks remain unknown.\n\n")
	}
	for _, section := range []struct {
		name string
		rows []shareMetric
	}{{"Crawl coverage", s.Coverage}, {"Built-in page findings", s.Findings}} {
		fmt.Fprintf(&b, "## %s\n\n| Measure | Count |\n|---|---:|\n", section.name)
		for _, row := range section.rows {
			fmt.Fprintf(&b, "| %s | %d |\n", row.Label, row.Count)
		}
		b.WriteString("\n")
	}
	b.WriteString("Counts describe this sample. A page can have multiple findings.\n")
	return b.Bytes()
}

var shareTemplate = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Site Lens · Redacted audit summary</title>
<style>
body{margin:0;background:#faf9f5;color:#153933;font:1rem/1.55 system-ui,sans-serif}
main{max-width:46rem;margin:auto;padding:clamp(1rem,5vw,3rem)}
header{border-bottom:2px solid;padding-bottom:1rem}header strong{color:#016a57;letter-spacing:.08em}
h1{font:500 clamp(2rem,7vw,3.5rem)/1.08 Georgia,serif;margin:.4em 0}
p{max-width:58ch}aside{border-left:4px solid #a44311;padding:.5rem 1rem;margin-top:1.5rem}
table{border-collapse:collapse;width:100%;font-variant-numeric:tabular-nums}
caption{text-align:left;font-size:1.25rem;font-weight:bold;padding:1.5rem 0 .5rem}
th,td{border-bottom:1px solid #c3d3cb;padding:.6rem 0}th{text-align:left;font-weight:400}
td{text-align:right;font-size:1.15rem;font-weight:600}
</style></head>
<body><main><header><strong>SITE LENS</strong><h1>Redacted audit summary</h1>
<p>Counts describe this sample. A page can have multiple findings.</p></header>
{{if .Limited}}<aside><strong>Limited evidence.</strong> Missing checks remain unknown.</aside>{{end}}
<table><caption>Crawl coverage</caption><tbody>{{template "rows" .Coverage}}</tbody></table>
<table><caption>Built-in page findings</caption><tbody>{{template "rows" .Findings}}</tbody></table>
</main></body></html>
{{define "rows"}}{{range .}}<tr><th scope="row">{{.Label}}</th><td>{{.Count}}</td></tr>{{end}}{{end}}`))

// WriteShareable writes only the three public formats. A newly created
// directory prevents stale private files mixing with a shareable bundle.
func WriteShareable(data ReportData, dir string) error {
	view := shareView(data)
	raw, err := json.MarshalIndent(view, "", "  ")
	if err != nil {
		return err
	}
	var page bytes.Buffer
	if err := shareTemplate.Execute(&page, view); err != nil {
		return err
	}
	dir = filepath.Clean(dir)
	parent, name := filepath.Dir(dir), filepath.Base(dir)
	if strings.TrimSpace(dir) == "" || !filepath.IsLocal(name) || name == "." {
		return errors.New("choose a new directory")
	}
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() {
		return errors.New("choose an existing parent directory without a symlink")
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return errors.New("cannot open output parent directory")
	}
	defer root.Close()
	if err := root.Mkdir(name, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("output already exists. Choose a new directory")
		}
		return errors.New("cannot create output directory")
	}
	output, err := root.OpenRoot(name)
	if err != nil {
		return errors.New("cannot open new output directory")
	}
	defer output.Close()
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"summary.json", append(raw, '\n')},
		{"summary.md", view.markdown()},
		{"index.html", page.Bytes()},
	} {
		if err := createReportFile(output, file.name, file.data); err != nil {
			return fmt.Errorf("incomplete export. Could not write %s", file.name)
		}
	}
	return nil
}

// The file name is a built-in constant or an internally generated temporary
// name. Exclusive creation never truncates an existing file through a link.
func createReportFile(dir *os.Root, name string, content []byte) error {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(content)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = dir.Remove(name)
		return err
	}
	return nil
}

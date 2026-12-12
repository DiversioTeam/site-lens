package parity

import (
	"fmt"
	"html/template"
	"strings"
)

const scopeNote = "This opt-in comparison checks submitted samples against eligible stored passages. A match cannot establish complete equivalence, agent support, search visibility or whether any provider used the channel."

func cell(s string) string {
	return "`" + strings.NewReplacer("`", "%60", "|", "%7C", "<", "%3C", ">", "%3E", "\r", " ", "\n", " ").Replace(s) + "`"
}

func details(row Row) string {
	fields := []string{row.Channel, row.RecordedAt}
	if row.Status > 0 {
		fields = append(fields, fmt.Sprintf("HTTP %d", row.Status))
	}
	if row.ContentType != "" {
		fields = append(fields, row.ContentType)
	}
	if row.Query != "" {
		fields = append(fields, "query "+row.Query)
		if row.Rank > 0 {
			fields = append(fields, fmt.Sprintf("rank %d", row.Rank))
		}
	}
	if row.Relation != "" {
		fields = append(fields, "relation "+row.Relation)
	}
	if row.Vary != "" {
		fields = append(fields, "Vary "+row.Vary)
	}
	return strings.Join(fields, " · ")
}

func Markdown(r *Result) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Agent channel samples · run %d\n\n%s\n\nCrawl %s · recording SHA-256 %s\n", r.RunID, scopeNote, cell(r.CrawledAt), cell(r.RecordingHash))
	for _, row := range r.Rows {
		fmt.Fprintf(&b, "\n- %s · %s\n  - Source %s · target %s · locale %s · HTML language %s\n", cell(details(row)), cell(row.State), cell(row.Source), cell(row.URL), cell(row.Locale), cell(row.HTMLLanguage))
		if row.Canonical != "" {
			fmt.Fprintf(&b, "  - Recorded canonical %s · HTML canonical %s\n", cell(row.Canonical), cell(row.HTMLCanonical))
		}
		if len(row.Reasons) > 0 {
			fmt.Fprintf(&b, "  - Review %s\n", cell(strings.Join(row.Reasons, ", ")))
		}
		if row.Blocks > 0 {
			fmt.Fprintf(&b, "  - Matched %d/%d blocks · %d eligible passages · %d links verified\n", row.Matched, row.Blocks, row.Eligible, row.MatchedLinks)
		}
		if len(row.Unmatched) > 0 {
			fmt.Fprintf(&b, "  - Unmatched blocks %v\n", row.Unmatched)
		}
		for _, target := range row.UnmatchedLinks {
			fmt.Fprintf(&b, "  - Unverified link %s\n", cell(target))
		}
		for _, w := range row.Witnesses {
			fmt.Fprintf(&b, "  - Block %d · passage %d · %s · SHA-256 %s\n", w.Block, w.Passage, cell(w.Text), cell(w.PassageHash))
		}
	}
	b.WriteByte('\n')
	return b.String()
}

var view = template.Must(template.New("parity").Funcs(template.FuncMap{"scope": func() string { return scopeNote }, "details": details, "join": strings.Join}).Parse(`
<h2>Agent channel samples · run {{.RunID}}</h2>
<p>{{scope}}</p>
<p>Crawl {{.CrawledAt}} · record times appear below in UTC.</p>
<ul>{{range $channel,$states:=.Counts}}<li><strong>{{$channel}}</strong>{{range $state,$n:=$states}} · {{$state}} {{$n}}{{end}}</li>{{end}}</ul>
<div style="overflow:auto"><table><thead><tr><th scope="col">Recorded input</th><th scope="col">Saved HTML</th><th scope="col">Result and evidence</th></tr></thead>
<tbody>{{range .Rows}}<tr><td><bdi>{{details .}}</bdi><p><bdi>{{.Source}}</bdi></p>Locale {{.Locale}}{{with .Canonical}}<br>Canonical <bdi>{{.}}</bdi>{{end}}</td>
<td><bdi>{{.URL}}</bdi>{{with .HTMLLanguage}}<br>Language {{.}}{{end}}{{with .HTMLCanonical}}<br>Canonical <bdi>{{.}}</bdi>{{end}}</td>
<td><strong>{{.State}}</strong>{{with .Reasons}} · {{join . ", "}}{{end}}
{{if .Blocks}}<p>Matched {{.Matched}}/{{.Blocks}} blocks · {{.Eligible}} eligible passages · {{.MatchedLinks}} links verified.</p>{{end}}
{{with .Unmatched}}<p>Unmatched blocks {{.}}</p>{{end}}
{{range .UnmatchedLinks}}<p>Unverified link <bdi>{{.}}</bdi></p>{{end}}
{{with .Witnesses}}<details><summary>Passage examples · {{len .}}</summary>{{range .}}<p>Block {{.Block}} · passage {{.Passage}}{{with .SourceDate}} · source dated {{.}}{{end}}<br><bdi>{{.Text}}</bdi><br><code>{{.PassageHash}}</code></p>{{end}}</details>{{end}}
</td></tr>{{end}}</tbody></table></div>
<p>Recording SHA-256 <code>{{.RecordingHash}}</code></p>`))

func HTML(r *Result) template.HTML {
	if r == nil {
		return ""
	}
	var b strings.Builder
	if err := view.Execute(&b, r); err != nil {
		return "<p>Agent channel comparison unavailable.</p>"
	}
	return template.HTML(b.String())
}

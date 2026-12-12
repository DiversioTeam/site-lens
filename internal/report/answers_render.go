package report

import (
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const answerCaveat = "A verified span is a text match on an approved page. Human correctness and citation judgments are reported separately. Simulations cannot establish observed visibility."
const intentCaveat = "Bounds count each recorded intent once. The lower end requires every recorded trial to verify a span or abstain as expected. The upper end also allows unresolved trials when there is no known miss. Wholly unrecorded intents are excluded."

func answerScope(g AnswerScope) string {
	return strings.Join([]string{g.Kind, g.Provider, g.Surface, g.Model, g.Mode, g.Source, g.Locale, g.Split, g.Day + " UTC"}, " · ")
}

func answerRank(n int) string {
	if n == 0 {
		return "—"
	}
	return strconv.Itoa(n)
}

func answerLabels(m map[string]int) string {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, fmt.Sprintf("%s %d", name, m[name]))
	}
	if len(parts) == 0 {
		return "none recorded"
	}
	return strings.Join(parts, " · ")
}

func answerSummary(g AnswerGroup) []string {
	c := g.Counts
	cost := fmt.Sprintf("%d known micro-USD · %d of %d trials priced", c.KnownCostUSDMicros, c.CostKnown, c.Trials)
	if c.TotalCostUSDMicros == nil {
		cost += " · total unknown"
	}
	lines := []string{
		fmt.Sprintf("%d of %d panel wordings recorded · %d trials · %d answered · %d abstained · %d failed", g.RecordedWordings, g.PanelWordings, c.Trials, c.Answered, c.Abstained, c.Failed),
		fmt.Sprintf("Primary URL cited %d · approved URL cited %d · verified spans in %d trials · expected abstentions %d of %d", c.PrimaryCited, c.AcceptedCited, c.Verified, c.CorrectAbstentions, c.ExpectedAbstentions),
		"Reported mentions · " + answerLabels(c.Mentions),
		"Human correctness · " + answerLabels(c.Correctness),
		"Human citation support · " + answerLabels(c.Support),
		fmt.Sprintf("Review %d responses · %s", c.Review, cost),
	}
	if c.Failed > 0 {
		lines = append(lines, "Failures · "+answerLabels(c.FailureReasons))
	}
	b := g.IntentBounds
	if b.Lower != nil && b.Upper != nil {
		lines = append(lines, fmt.Sprintf("Consistency bounds %.1f–%.1f%% · %d recorded intents · %d consistent · %d unresolved", *b.Lower*100, *b.Upper*100, b.Intents, b.Consistent, b.Unresolved))
	}
	return lines
}

func answerVariation(i AnswerIntent) string {
	return fmt.Sprintf("%s · %d wordings · %d trials · %d failed · %d verified · %d expected abstentions · %d misses · %d unresolved · %d wordings repeated successfully · %d varied in text, %d in sources, %d in evidence", i.Intent, i.Wordings, i.Trials, i.Failed, i.Verified, i.Abstentions, i.Misses, i.Unknown, i.Repeated, i.VariableText, i.VariableSources, i.VariableEvidence)
}

func answerResult(t AnswerAssessment) string {
	if t.Status == "failed" {
		return "failed · " + t.Failure
	}
	return fmt.Sprintf("%s · %s · mention %s · primary rank %s · approved rank %s · span rank %s", t.Status, t.Outcome, t.Mention, answerRank(t.PrimaryRank), answerRank(t.AcceptedRank), answerRank(t.EvidenceRank))
}

func answerBaseline(b AnswerBaseline) string {
	if !b.Available {
		return b.Method + " unavailable"
	}
	if b.NoResults {
		return b.Method + " · no results"
	}
	return fmt.Sprintf("%s · approved rank %s · evidence rank in top three %s", b.Method, answerRank(b.ApprovedRank), answerRank(b.TopThreeEvidenceRank))
}

func answerSource(s CitationAssessment) string {
	label := fmt.Sprintf("Citation %d · %s · %s", s.Rank, s.URL, s.Status)
	if s.Start != nil && s.End != nil {
		label += fmt.Sprintf(" · passage %d · bytes [%d,%d) · SHA-256 %s", s.Passage, *s.Start, *s.End, s.PassageHash)
	}
	if s.SourceDate != "" {
		label += " · source dated " + s.SourceDate
	}
	return label
}

func answerDecision(a *seo.AnswerAdjudication) string {
	return fmt.Sprintf("Reviewed by %s · %s · correctness %s · support %s · %s", a.Reviewer, a.ReviewedAt, a.Correctness, a.Support, a.Reason)
}

func AnswersMarkdown(a *AnswerAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Answer evidence · run %d\n\n%s\n\n%s\n\n%d eligible passages · %d excluded · %d pages with unknown coverage · %d truncated\n", a.RunID, answerCaveat, intentCaveat, a.Coverage.Indexed, a.Coverage.Excluded, a.Coverage.Unknown, a.Coverage.Truncated)
	for _, g := range a.Groups {
		fmt.Fprintf(&b, "\n### %s\n\n", indexCell(answerScope(g.AnswerScope)))
		for _, line := range answerSummary(g) {
			fmt.Fprintf(&b, "- %s\n", line)
		}
		b.WriteString("\n#### Independent intents\n\n")
		for _, i := range g.Intents {
			fmt.Fprintf(&b, "- %s\n", indexCell(answerVariation(i)))
		}
		b.WriteString("\n#### Trials\n\n")
		for _, t := range g.Trials {
			fmt.Fprintf(&b, "- %s · %s · repeat %d · %s · %s\n", indexCell(t.ID), indexCell(t.Query), t.Repeat, indexCell(t.RecordedAt), indexCell(answerResult(t)))
			if t.Answer != "" {
				fmt.Fprintf(&b, "  - Answer %s\n", indexCell(t.Answer))
			}
			for _, s := range t.Citations {
				fmt.Fprintf(&b, "  - %s · claim %s · submitted quote %s\n", indexCell(answerSource(s)), indexCell(s.Claim), indexCell(s.Span))
			}
			for _, base := range t.Baselines {
				fmt.Fprintf(&b, "  - %s\n", indexCell(answerBaseline(base)))
			}
			if t.Adjudication != nil {
				fmt.Fprintf(&b, "  - %s\n", indexCell(answerDecision(t.Adjudication)))
			}
			if len(t.Review) > 0 {
				fmt.Fprintf(&b, "  - Review %s\n", indexCell(strings.Join(t.Review, ", ")))
			}
		}
	}
	fmt.Fprintf(&b, "\nPanel SHA-256 %s · recording SHA-256 %s\n", indexCell(a.PanelHash), indexCell(a.RecordingHash))
	return b.String()
}

var answerTemplate = template.Must(template.New("answers").Funcs(template.FuncMap{
	"scope": answerScope, "summary": answerSummary, "variation": answerVariation, "result": answerResult, "baseline": answerBaseline, "source": answerSource, "human": answerDecision,
	"join": strings.Join, "notice": func() string { return answerCaveat }, "bounds": func() string { return intentCaveat },
}).Parse(`
<h2>Answer evidence · run {{.RunID}}</h2>
<p>{{notice}}</p><p>{{bounds}}</p>
<p>{{.Coverage.Indexed}} eligible passages · {{.Coverage.Excluded}} excluded · {{.Coverage.Unknown}} pages with unknown coverage · {{.Coverage.Truncated}} truncated.</p>
{{range .Groups}}<section>
<h3><bdi>{{scope .AnswerScope}}</bdi></h3>
<ul>{{range summary .}}<li>{{.}}</li>{{end}}</ul>
<h4>Independent intents</h4>
<ul>{{range .Intents}}<li><bdi>{{variation .}}</bdi></li>{{end}}</ul>
<h4>Trials and supporting passages</h4>
<div style="overflow-x:auto"><table><thead><tr><th scope="col">Question</th><th scope="col">Evidence and review</th><th scope="col">Recorded answer and source checks</th></tr></thead><tbody>
{{range .Trials}}<tr>
<td><strong>{{.ID}}</strong> · repeat {{.Repeat}}<p><bdi>{{.Query}}</bdi></p>{{.RecordedAt}}<br>{{if .CostUSDMicros}}{{.CostUSDMicros}} micro-USD{{else}}Cost unknown{{end}}</td>
<td>{{result .}}{{with .Review}}<p>Review · {{join . ", "}}</p>{{end}}{{with .Adjudication}}<p><bdi>{{human .}}</bdi></p>{{end}}
<details><summary>Local baselines</summary>{{range .Baselines}}<p>{{baseline .}}</p>{{end}}</details></td>
<td>{{with .Answer}}<bdi>{{.}}</bdi>{{end}}
{{range .Citations}}<details><summary>Citation {{.Rank}} · {{.Status}}</summary><p><bdi>{{source .}}</bdi></p><p>Claim · <bdi>{{.Claim}}</bdi></p><p>Submitted quote · <bdi>{{.Span}}</bdi></p></details>{{end}}</td>
</tr>{{end}}
</tbody></table></div></section>{{end}}
<details><summary>File digests</summary><p>Panel SHA-256 <code>{{.PanelHash}}</code></p><p>Recording SHA-256 <code>{{.RecordingHash}}</code></p>
{{with .Worker}}<p>Worker {{.Version}} · prompt SHA-256 <code>{{.PromptSHA256}}</code> · log SHA-256 <code>{{.LogSHA256}}</code></p>{{end}}</details>`))

func AnswersHTML(a *AnswerAudit) template.HTML {
	if a == nil {
		return ""
	}
	var b strings.Builder
	if err := answerTemplate.Execute(&b, a); err != nil {
		return "<p>Answer review unavailable.</p>"
	}
	return template.HTML(b.String())
}

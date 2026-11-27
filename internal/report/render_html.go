package report

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
)

var htmlFuncs = template.FuncMap{
	"signedDelta": signedDelta,
	"scoreColor": func(score int) string {
		switch {
		case score >= 85:
			return "#10B981"
		case score >= 65:
			return "#F59E0B"
		default:
			return "#E11D48"
		}
	},
	"sevClass": func(sev any) string {
		s := strings.ToLower(fmt.Sprint(sev))
		switch s {
		case "error":
			return "badge-error"
		case "warning":
			return "badge-warn"
		default:
			return "badge-info"
		}
	},
	"priorityClass": func(p string) string {
		switch p {
		case "P0":
			return "badge-error"
		case "P1":
			return "badge-warn"
		default:
			return "badge-info"
		}
	},
	"statusLabel": func(code *int, errType string) string {
		if code != nil {
			return fmt.Sprintf("HTTP %d", *code)
		}
		if errType != "" {
			return errType
		}
		return "unknown"
	},
	"pct": func(v float64) string {
		return fmt.Sprintf("%.1f%%", v)
	},
	"pct2": func(v float64) string {
		return fmt.Sprintf("%.2f%%", v*100.0)
	},
	"join": strings.Join,
	"trendSVG": func(points []TrendPoint) template.HTML {
		return buildTrendSVG(points)
	},
}

var stakeholderTmpl = template.Must(template.New("stakeholder").Funcs(htmlFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Site Lens Stakeholder Report — {{.Site.BaseDomain}}</title>
<style>
  :root {
    --bg: #131313; --surface: #1c1b1b; --raised: #242423; --border: #343A40;
    --text: #e5e2e1; --muted: #a1a1aa; --fact: #3B82F6; --ai: #8B5CF6;
    --warn: #F59E0B; --ok: #10B981; --err: #E11D48;
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); font-family: -apple-system, BlinkMacSystemFont, "IBM Plex Sans", "Segoe UI", Roboto, sans-serif; line-height: 1.5; }
  .wrap { max-width: 1120px; margin: 0 auto; padding: 32px 20px 64px; }
  header { border-bottom: 1px solid var(--border); padding-bottom: 20px; margin-bottom: 24px; display: flex; flex-wrap: wrap; justify-content: space-between; gap: 16px; }
  h1 { margin: 0 0 6px; font-size: 24px; font-weight: 600; }
  h2 { margin: 28px 0 12px; font-size: 17px; font-weight: 600; display: flex; align-items: center; gap: 10px; }
  .mono { font-family: ui-monospace, SFMono-Regular, "IBM Plex Mono", Menlo, monospace; font-size: 12px; }
  .muted { color: var(--muted); }
  .pill { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; letter-spacing: 0.03em; text-transform: uppercase; }
  .pill-fact { background: rgba(59,130,246,0.16); color: #93c5fd; border: 1px solid rgba(59,130,246,0.35); }
  .pill-rule { background: rgba(245,158,11,0.16); color: #fcd34d; border: 1px solid rgba(245,158,11,0.35); }
  .pill-ai { background: rgba(139,92,246,0.18); color: #d8b4fe; border: 1px solid rgba(139,92,246,0.35); }
  .grid { display: grid; gap: 14px; }
  .grid-5 { grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); }
  .grid-3 { grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); }
  .grid-2 { grid-template-columns: repeat(auto-fit, minmax(340px, 1fr)); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: 8px; padding: 16px; }
  .score-val { font-size: 32px; font-weight: 700; line-height: 1.1; margin: 6px 0; }
  .bar { height: 6px; background: var(--raised); border-radius: 999px; overflow: hidden; margin-top: 8px; }
  .bar > span { display: block; height: 100%; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; background: var(--surface); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
  th, td { text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border); vertical-align: top; }
  th { background: var(--raised); color: var(--muted); font-weight: 600; font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; }
  tr:last-child td { border-bottom: none; }
  .badge-error { background: rgba(225,29,72,0.18); color: #fda4af; }
  .badge-warn { background: rgba(245,158,11,0.18); color: #fde68a; }
  .badge-info { background: rgba(59,130,246,0.18); color: #bfdbfe; }
  .kv { display: flex; justify-content: space-between; padding: 6px 0; border-bottom: 1px solid rgba(255,255,255,0.06); font-size: 13px; }
  .kv:last-child { border-bottom: none; }
  ul.clean { margin: 6px 0 0; padding-left: 18px; color: var(--muted); font-size: 12px; }
  footer { margin-top: 40px; padding-top: 16px; border-top: 1px solid var(--border); font-size: 12px; color: var(--muted); display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <div>
      <div class="mono muted">SITE LENS &middot; STAKEHOLDER EXECUTIVE REPORT</div>
      <h1>{{.Site.BaseDomain}}</h1>
      <div class="mono muted">Project: {{.Project.Name}} ({{.Project.Slug}}) &middot; Run #{{.Run.ID}} ({{.Run.State}}) &middot; {{.Run.CreatedAt}}</div>
    </div>
    <div style="display:flex;align-items:flex-start;gap:8px;flex-wrap:wrap">
      <span class="pill pill-fact">Observed Crawl Facts</span>
      <span class="pill pill-rule">Deterministic Rules: {{.Provenance.RuleVersion}}</span>
    </div>
  </header>

  <section class="grid grid-5">
    <div class="card">
      <div class="mono muted">OVERALL HEALTH</div>
      <div class="score-val" style="color:{{scoreColor .Health.Overall}}">{{.Health.Overall}}<span class="muted" style="font-size:14px">/100</span></div>
      {{if .Diff}}<div class="mono muted">vs Run #{{.Diff.BaseRunID}}: {{signedDelta .Diff.OverallScoreDelta}}</div>{{end}}
      <div class="bar"><span style="width:{{.Health.Overall}}%;background:{{scoreColor .Health.Overall}}"></span></div>
    </div>
    <div class="card">
      <div class="mono muted">SEO</div>
      <div class="score-val" style="color:{{scoreColor .Health.SEO}}">{{.Health.SEO}}</div>
      {{if .Diff}}<div class="mono muted">Delta: {{signedDelta .Diff.SEOScoreDelta}}</div>{{end}}
      <div class="bar"><span style="width:{{.Health.SEO}}%;background:{{scoreColor .Health.SEO}}"></span></div>
    </div>
    <div class="card">
      <div class="mono muted">TECHNICAL</div>
      <div class="score-val" style="color:{{scoreColor .Health.Technical}}">{{.Health.Technical}}</div>
      <div class="mono muted">Broken URLs: {{.Coverage.BrokenURLCount}}</div>
      <div class="bar"><span style="width:{{.Health.Technical}}%;background:{{scoreColor .Health.Technical}}"></span></div>
    </div>
    <div class="card">
      <div class="mono muted">ACCESSIBILITY</div>
      <div class="score-val" style="color:{{scoreColor .Health.Accessibility}}">{{.Health.Accessibility}}</div>
      {{if .Diff}}<div class="mono muted">Delta: {{signedDelta .Diff.A11yScoreDelta}}</div>{{end}}
      <div class="bar"><span style="width:{{.Health.Accessibility}}%;background:{{scoreColor .Health.Accessibility}}"></span></div>
    </div>
    <div class="card">
      <div class="mono muted">AI / GEO READINESS</div>
      <div class="score-val" style="color:{{scoreColor .Health.AIGEO}}">{{.Health.AIGEO}}</div>
      {{if .Diff}}<div class="mono muted">Delta: {{signedDelta .Diff.AIGEOScoreDelta}}</div>{{end}}
      <div class="bar"><span style="width:{{.Health.AIGEO}}%;background:{{scoreColor .Health.AIGEO}}"></span></div>
    </div>
  </section>

  <h2>Crawl Coverage &amp; Domain Snapshot <span class="pill pill-fact">Observed Facts</span></h2>
  <section class="grid grid-3">
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">CRAWL COVERAGE</div>
      <div class="kv"><span>HTML Pages Saved</span><strong>{{.Coverage.SavedHTMLPages}}</strong></div>
      <div class="kv"><span>URLs Attempted</span><strong>{{.Run.Attempted}}</strong></div>
      <div class="kv"><span>Broken URLs (4xx/5xx/err)</span><strong>{{.Coverage.BrokenURLCount}}</strong></div>
      <div class="kv"><span>Redirect Targets (3xx)</span><strong>{{.Coverage.RedirectURLCount}}</strong></div>
      <div class="kv"><span>Median Word Count</span><strong>{{.Coverage.MedianWordCount}}</strong></div>
    </div>
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">AI / GEO SIGNALS</div>
      <div class="kv"><span>Valid JSON-LD Coverage</span><strong>{{pct .AIGEO.StructuredDataCoverage}}</strong></div>
      <div class="kv"><span>Invalid JSON-LD Pages</span><strong>{{.AIGEO.InvalidJSONLDPages}}</strong></div>
      <div class="kv"><span>Raw Shortcode / Markup Pollution</span><strong>{{.AIGEO.RawMarkupPollutionPages}}</strong></div>
      <div class="kv"><span>Weak Answer Structure</span><strong>{{.AIGEO.WeakAnswerReadiness}}</strong></div>
      {{if .AIGEO.SiteCheck}}
      <div class="kv"><span>/llms.txt Status</span><strong>HTTP {{.AIGEO.SiteCheck.LLMSTxtStatus}} ({{.AIGEO.SiteCheck.LLMSTxtBytes}} B)</strong></div>
      {{end}}
    </div>
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">ACCESSIBILITY SIGNALS</div>
      <div class="kv"><span>Missing H1 / Multiple H1</span><strong>{{.Accessibility.MissingH1}} / {{.Accessibility.MultipleH1}}</strong></div>
      <div class="kv"><span>Missing &lt;html lang&gt;</span><strong>{{.Accessibility.MissingHTMLLang}}</strong></div>
      <div class="kv"><span>Images Missing alt</span><strong>{{.Accessibility.MissingImageAlt}}</strong></div>
      <div class="kv"><span>Empty / Unlabelled Links</span><strong>{{.Accessibility.EmptyAnchorText}} / {{.Accessibility.UnlabelledLinks}}</strong></div>
      <div class="kv"><span>Missing &lt;main&gt; / Heading Skips</span><strong>{{.Accessibility.MissingMainLandmark}} / {{.Accessibility.HeadingLevelSkips}}</strong></div>
    </div>
  </section>

  {{if gt (len .Trend) 1}}
  <h2>Longitudinal Health Trend <span class="pill pill-fact">Across {{len .Trend}} Runs</span></h2>
  <div class="card">
    {{trendSVG .Trend}}
  </div>
  {{end}}

  {{if and .Analytics .Analytics.Latest}}
  <h2>Search, Web &amp; AI Referral Performance <span class="pill pill-ai">Analytics Snapshot</span></h2>
  <div class="card">
    <div class="mono muted" style="margin-bottom:10px">Window: {{.Analytics.Latest.PeriodStart}} to {{.Analytics.Latest.PeriodEnd}} &middot; Source: {{.Analytics.Latest.Source}} &middot; {{.Analytics.SnapshotCount}} snapshots tracked</div>
    <div class="grid grid-5">
      <div><div class="mono muted">GSC CLICKS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Clicks}}</div></div>
      <div><div class="mono muted">GSC IMPRESSIONS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Impressions}}</div></div>
      <div><div class="mono muted">EXT. BACKLINKS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.ExternalBacklinks}}</div></div>
      <div><div class="mono muted">WEB VIEWS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Views}}</div></div>
      <div><div class="mono muted">AI REFERRAL SESSIONS</div><div class="score-val" style="font-size:24px;color:#d8b4fe">{{.Analytics.Latest.Metrics.AIReferralSessions}}</div><div class="mono muted">Key Events: {{.Analytics.Latest.Metrics.AIReferralKeyEvents}} ({{pct2 .Analytics.Latest.Metrics.AIReferralConvRate}})</div></div>
    </div>
  </div>
  {{end}}

  <h2>Top Priority Remediation Actions <span class="pill pill-rule">Deterministic Controls</span></h2>
  {{if .PriorityFixes}}
  <table>
    <thead>
      <tr><th>Priority</th><th>Control</th><th>Category</th><th>Affected</th><th>Why It Matters &amp; Action</th></tr>
    </thead>
    <tbody>
      {{range .PriorityFixes}}
      <tr>
        <td><span class="pill {{priorityClass .Priority}}">{{.Priority}}</span></td>
        <td><strong>{{.Title}}</strong><div class="mono muted">{{.Code}}</div></td>
        <td>{{.Category}}</td>
        <td class="mono">{{.Affected}} ({{pct .AffectedPct}})</td>
        <td>
          <div>{{.WhyItMatters}}</div>
          {{if .HowToFix}}<ul class="clean">{{range .HowToFix}}<li>{{.}}</li>{{end}}</ul>{{end}}
        </td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <div class="card muted">No deterministic issues detected in this run.</div>
  {{end}}

  <footer>
    <span class="mono">Generated by {{.Provenance.GeneratorVersion}} &middot; Rule Set {{.Provenance.RuleVersion}} &middot; Score Model {{.Provenance.ScoreModel}}</span>
    <span class="mono">Generated At: {{.Provenance.GeneratedAt}}</span>
  </footer>
</div>
</body>
</html>`))

var technicalTmpl = template.Must(template.New("technical").Funcs(htmlFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Site Lens Technical Action Plan — {{.Site.BaseDomain}}</title>
<style>
  :root {
    --bg: #131313; --surface: #1c1b1b; --raised: #242423; --border: #343A40;
    --text: #e5e2e1; --muted: #a1a1aa; --fact: #3B82F6; --warn: #F59E0B; --err: #E11D48;
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); font-family: -apple-system, BlinkMacSystemFont, "IBM Plex Sans", "Segoe UI", Roboto, sans-serif; line-height: 1.5; }
  .wrap { max-width: 1240px; margin: 0 auto; padding: 28px 20px 64px; }
  header { border-bottom: 1px solid var(--border); padding-bottom: 18px; margin-bottom: 20px; }
  h1 { margin: 0 0 6px; font-size: 22px; }
  h2 { margin: 28px 0 12px; font-size: 16px; }
  .mono { font-family: ui-monospace, SFMono-Regular, "IBM Plex Mono", Menlo, monospace; font-size: 12px; }
  .muted { color: var(--muted); }
  .toolbar { display: flex; flex-wrap: wrap; gap: 10px; margin-bottom: 14px; }
  input, select { background: var(--surface); color: var(--text); border: 1px solid var(--border); border-radius: 6px; padding: 7px 10px; font-size: 13px; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; background: var(--surface); border: 1px solid var(--border); }
  th, td { text-align: left; padding: 9px 11px; border-bottom: 1px solid var(--border); vertical-align: top; }
  th { background: var(--raised); color: var(--muted); font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; }
  .pill { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; text-transform: uppercase; }
  .badge-error { background: rgba(225,29,72,0.2); color: #fda4af; }
  .badge-warn { background: rgba(245,158,11,0.2); color: #fde68a; }
  .badge-info { background: rgba(59,130,246,0.2); color: #bfdbfe; }
  details { margin-top: 6px; }
  summary { cursor: pointer; color: #93c5fd; font-size: 12px; }
  .ex-list { margin: 6px 0 0; padding-left: 16px; font-size: 12px; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: 6px; padding: 14px; }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <div class="mono muted">SITE LENS &middot; TECHNICAL ENGINEERING ACTION PLAN</div>
    <h1>{{.Site.BaseDomain}} — Run #{{.Run.ID}}</h1>
    <div class="mono muted">State: {{.Run.State}} &middot; Discovered: {{.Run.Discovered}} &middot; Attempted: {{.Run.Attempted}} &middot; Saved HTML: {{.Coverage.SavedHTMLPages}} &middot; Broken: {{.Coverage.BrokenURLCount}} &middot; Rules: {{.Provenance.RuleVersion}}</div>
  </header>

  {{if .Diff}}
  <h2>Run-over-Run Diff (Run #{{.Diff.BaseRunID}} &rarr; Run #{{.Diff.TargetRunID}})</h2>
  <div class="card mono" style="margin-bottom:16px">
    Pages: {{signedDelta .Diff.SavedPagesDelta}} &middot; Broken: {{signedDelta .Diff.BrokenURLsDelta}} &middot; Issues: {{signedDelta .Diff.TotalIssuesDelta}} &middot; Overall: {{signedDelta .Diff.OverallScoreDelta}} &middot; SEO: {{signedDelta .Diff.SEOScoreDelta}} &middot; A11y: {{signedDelta .Diff.A11yScoreDelta}} &middot; AI/GEO: {{signedDelta .Diff.AIGEOScoreDelta}}
  </div>
  {{end}}

  <h2>Broken URLs &amp; Referring Internal Pages ({{len .BrokenURLs}})</h2>
  {{if .BrokenURLs}}
  <table>
    <thead><tr><th>Broken URL</th><th>Outcome</th><th>Referring Pages</th><th>Sample Internal Referrers</th></tr></thead>
    <tbody>
      {{range .BrokenURLs}}
      <tr>
        <td class="mono">{{.URL}}</td>
        <td class="mono">{{statusLabel .StatusCode .ErrorType}}</td>
        <td class="mono">{{.ReferringCount}}</td>
        <td class="mono muted">{{join .ReferringPages ", "}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <div class="card muted">No broken URLs detected.</div>
  {{end}}

  <h2>Deterministic Issue Controls ({{len .IssueGroups}} active controls)</h2>
  <div class="toolbar">
    <input id="q" type="search" placeholder="Filter by code, title, or URL..." oninput="filterRows()">
    <select id="cat" onchange="filterRows()">
      <option value="">All Categories</option>
      <option value="SEO">SEO</option>
      <option value="AI/GEO">AI/GEO</option>
      <option value="Accessibility">Accessibility</option>
      <option value="Content">Content</option>
      <option value="Technical">Technical</option>
      <option value="Mobile">Mobile</option>
      <option value="Social">Social</option>
      <option value="Performance">Performance</option>
    </select>
    <select id="sev" onchange="filterRows()">
      <option value="">All Severities</option>
      <option value="error">Error</option>
      <option value="warning">Warning</option>
      <option value="info">Info</option>
    </select>
  </div>
  <table id="issues-table">
    <thead><tr><th>Severity</th><th>Category</th><th>Control</th><th>Count</th><th>Remediation &amp; Evidence</th></tr></thead>
    <tbody>
      {{range .IssueGroups}}
      <tr data-cat="{{.Category}}" data-sev="{{.Severity}}">
        <td><span class="pill {{sevClass .Severity}}">{{.Severity}}</span></td>
        <td>{{.Category}}</td>
        <td><strong>{{.Title}}</strong><div class="mono muted">{{.Code}}</div></td>
        <td class="mono">{{.Count}} ({{pct .AffectedPct}})</td>
        <td>
          <div>{{.Summary}}</div>
          {{if .HowToFix}}<ul class="ex-list">{{range .HowToFix}}<li>{{.}}</li>{{end}}</ul>{{end}}
          {{if .EvidenceFields}}<div class="mono muted" style="margin-top:4px">Evidence: {{join .EvidenceFields ", "}}</div>{{end}}
          {{if .Examples}}
          <details>
            <summary>Sample affected URLs ({{len .Examples}})</summary>
            <ul class="ex-list mono">
              {{range .Examples}}<li>{{.URL}}{{if .Details}} — <span class="muted">{{.Details}}</span>{{end}}</li>{{end}}
            </ul>
          </details>
          {{end}}
        </td>
      </tr>
      {{end}}
    </tbody>
  </table>
</div>
<script>
function filterRows() {
  var q = document.getElementById('q').value.toLowerCase();
  var cat = document.getElementById('cat').value;
  var sev = document.getElementById('sev').value;
  var rows = document.querySelectorAll('#issues-table tbody tr');
  for (var i = 0; i < rows.length; i++) {
    var r = rows[i];
    var okCat = !cat || r.getAttribute('data-cat') === cat;
    var okSev = !sev || r.getAttribute('data-sev') === sev;
    var okQ = !q || r.textContent.toLowerCase().indexOf(q) !== -1;
    r.style.display = (okCat && okSev && okQ) ? '' : 'none';
  }
}
</script>
</body>
</html>`))

// RenderStakeholderHTML produces a self-contained single-file executive report.
func RenderStakeholderHTML(data ReportData) (string, error) {
	var buf bytes.Buffer
	if err := stakeholderTmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("render stakeholder HTML: %w", err)
	}
	return buf.String(), nil
}

// RenderTechnicalHTML produces a self-contained single-file engineering action plan.
func RenderTechnicalHTML(data ReportData) (string, error) {
	var buf bytes.Buffer
	if err := technicalTmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("render technical HTML: %w", err)
	}
	return buf.String(), nil
}

func buildTrendSVG(points []TrendPoint) template.HTML {
	if len(points) < 2 {
		return ""
	}
	const (
		width  = 960
		height = 180
		padL   = 44
		padR   = 20
		padT   = 18
		padB   = 32
	)
	plotW := float64(width - padL - padR)
	plotH := float64(height - padT - padB)

	polyline := func(scoreOf func(TrendPoint) int) string {
		coords := make([]string, 0, len(points))
		for i, pt := range points {
			x := float64(padL) + (plotW * float64(i) / float64(len(points)-1))
			y := float64(padT) + plotH*(1.0-float64(scoreOf(pt))/100.0)
			coords = append(coords, fmt.Sprintf("%.1f,%.1f", x, y))
		}
		return strings.Join(coords, " ")
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" width="100%%" height="180" role="img" aria-label="Longitudinal health scores chart">`, width, height)
	for _, yVal := range []int{0, 50, 100} {
		y := float64(padT) + plotH*(1.0-float64(yVal)/100.0)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#2d3138" stroke-dasharray="3,3"/>`, padL, y, width-padR, y)
		fmt.Fprintf(&b, `<text x="8" y="%.1f" fill="#a1a1aa" font-size="11" font-family="monospace">%d</text>`, y+4, yVal)
	}
	fmt.Fprintf(&b, `<polyline fill="none" stroke="#3B82F6" stroke-width="2.5" points="%s"/>`, polyline(func(p TrendPoint) int { return p.Health.Overall }))
	fmt.Fprintf(&b, `<polyline fill="none" stroke="#10B981" stroke-width="1.8" points="%s"/>`, polyline(func(p TrendPoint) int { return p.Health.Accessibility }))
	fmt.Fprintf(&b, `<polyline fill="none" stroke="#8B5CF6" stroke-width="1.8" points="%s"/>`, polyline(func(p TrendPoint) int { return p.Health.AIGEO }))
	for i, pt := range points {
		x := float64(padL) + (plotW * float64(i) / float64(len(points)-1))
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#a1a1aa" font-size="10" font-family="monospace">%s</text>`, x, height-8, template.HTMLEscapeString(pt.Date))
	}
	b.WriteString(`<text x="640" y="14" fill="#3B82F6" font-size="11" font-family="monospace">— Overall</text>`)
	b.WriteString(`<text x="730" y="14" fill="#10B981" font-size="11" font-family="monospace">— Accessibility</text>`)
	b.WriteString(`<text x="850" y="14" fill="#8B5CF6" font-size="11" font-family="monospace">— AI/GEO</text>`)
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

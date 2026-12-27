package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"strings"
	"time"
)

const priorityGuide = "P0 · Fix first. These are errors or broken key pages. Key pages are the starting page and pages given a positive priority in the inventory. P1 · Plan a fix for warnings and other broken pages. P2 · Review these notes when useful."

var htmlFuncs = template.FuncMap{
	"routeCounts":    routeCounts,
	"webAddress":     webAddress,
	"startAddress":   startAddress,
	"addressName":    addressName,
	"groupCrawlers":  groupCrawlers,
	"uncountedWords": uncountedWords,
	"priorityLabel": func(p string) string {
		return map[string]string{"P0": "Fix first", "P1": "Plan a fix", "P2": "Review"}[p]
	},
	"readableDate": func(raw string) string {
		d, err := time.Parse(time.DateOnly, raw[:min(len(raw), 10)])
		if err != nil {
			return raw
		}
		return d.Format("2 January 2006")
	},
	"changeLines":    changeLines,
	"containsGuide":  func(note string) bool { return strings.Contains(note, "/llms.txt") },
	"findings":       plainFindings,
	"siteProfile":    ProfileHTML,
	"overlap":        OverlapHTML,
	"graph":          GraphHTML,
	"parity":         ParityHTML,
	"experience":     ExperienceHTML,
	"localeAudit":    LocaleHTML,
	"entities":       EntitiesHTML,
	"providerPolicy": ProviderPolicyHTML,
	"policySummary":  policyView,
	"routeReasons":   func(reasons []string) string { return strings.ReplaceAll(strings.Join(reasons, ", "), "_", " ") },
	"signedDelta":    signedDelta,
	"outsideStart":   outsideStart,
	"closedPages":    closedPages,
	"oldAddressNote": oldAddressNote,
	"firstURLs":      firstURLs,
	"emptyPages":     func(d ReportData) bool { return d.SampleHealth.UnavailableReason == scriptOnlyReason },
	"scoreDelta":     scoreDelta,
	"score":          FormatScore,
	"crawlerPath":    crawlerPath,
	"scoreTone": func(score *int) string {
		if score == nil {
			return "muted"
		}
		switch {
		case *score >= 85:
			return "ok"
		case *score >= 65:
			return "warn"
		default:
			return "err"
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
	"statusLabel": statusLabel,
	"indexing":    IndexingHTML,
	"pct": func(v float64) string {
		return fmt.Sprintf("%.1f%%", v)
	},
	"pct2": func(v float64) string {
		return fmt.Sprintf("%.2f%%", v*100.0)
	},
	"join":         strings.Join,
	"reportScript": func() template.JS { return reportScript },
	"scriptPolicy": scriptPolicy,
	"trendSVG": func(points []TrendPoint) template.HTML {
		return buildTrendSVG(points)
	},
}

var stakeholderTmpl = template.Must(template.New("stakeholder").Funcs(htmlFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Website review — {{.Site.BaseDomain}}</title>
<style>
  :root {
    --bg:#f6f8fa; --surface:#ffffff; --raised:#e9eef3; --border:#c4ced7;
    --text:#17212b; --muted:#465664; --link:#174d97;
    --warn:#804300; --ok:#006040; --err:#a31939;
  }
  @media screen and (prefers-color-scheme: dark) {
    :root {
      --bg:#131313; --surface:#1c1b1b; --raised:#242423; --border:#434a51;
      --text:#e5e2e1; --muted:#b7bdc5; --link:#93c5fd;
      --warn:#fde68a; --ok:#53d9a5; --err:#fda4af;
    }
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); font-family: -apple-system, BlinkMacSystemFont, "IBM Plex Sans", "Segoe UI", Roboto, sans-serif; line-height: 1.5; }
  .wrap { max-width: 1120px; margin: 0 auto; padding: 32px 20px 64px; }
  header { border-bottom: 1px solid var(--border); padding-bottom: 20px; margin-bottom: 24px; display: flex; flex-wrap: wrap; justify-content: space-between; gap: 16px; }
  h1 { margin: 0 0 6px; font-size: 24px; font-weight: 600; }
  h2 { margin: 28px 0 12px; font-size: 17px; font-weight: 600; display: flex; align-items: center; gap: 10px; }
  .mono { font-family: ui-monospace, SFMono-Regular, "IBM Plex Mono", Menlo, monospace; font-size: 12px; }
  .muted { color: var(--muted); }
  .pill { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; letter-spacing: 0.03em; white-space: nowrap; border:1px solid currentColor; background:var(--raised); }
  .grid { display: grid; gap: 14px; }
  .grid-5 { grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); }
  .grid-3 { grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: 8px; padding: 16px; }
  .score-val { font-size: 32px; font-weight: 700; line-height: 1.1; margin: 6px 0; }
  .bar { height: 6px; background: var(--raised); border-radius: 999px; overflow: hidden; margin-top: 8px; }
  .bar > span { display: block; height: 100%; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; background: var(--surface); border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
  th, td { text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border); vertical-align: top; }
  th { background: var(--raised); color: var(--muted); font-weight: 600; font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; overflow-wrap: normal; }
  tr:last-child td { border-bottom: none; }
  .badge-error { color:var(--err); }
  .badge-warn { color:var(--warn); }
  .badge-info { color:var(--link); }
  .kv { display: flex; gap:12px; justify-content: space-between; padding: 6px 0; border-bottom: 1px solid var(--border); font-size: 13px; }
  .kv:last-child { border-bottom: none; }
  ul.clean { margin: 6px 0 0; padding-left: 18px; color: var(--muted); font-size: 12px; }
  footer { margin-top: 40px; padding-top: 16px; border-top: 1px solid var(--border); font-size: 12px; color: var(--muted); display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; }
  .wrap { overflow-wrap:anywhere; }
  a { color:var(--link); text-underline-offset:3px; }
  table { overflow-wrap:anywhere; }
  @media screen and (max-width:740px) {
    .wrap { padding:18px 12px 32px; }
    table { display:block; overflow-x:auto; }
    th,td { min-width:115px; }
    .grid-3, .grid-5 {grid-template-columns:1fr;}
    h2 {flex-wrap:wrap;}
    .kv {flex-wrap:wrap;}
  }
  @media print {
    @page { margin:15mm; }
    header,footer { margin:0; padding:8px 0; }
    .card { margin-bottom:8px; padding:8px; }
    p { margin:5px 0; }
    body { font-size:10pt; background:white; line-height:1.35; }
    .score-val { font-size:18pt; }
    .wrap { padding:0; max-width:none; }
    .grid { gap:8px; }
    .grid-5 { grid-template-columns:repeat(2,1fr); }
    .grid-5 .card:first-child { grid-column:1/-1; }
    .grid-3 { grid-template-columns:repeat(3,1fr); }
    .kv { flex-wrap:wrap; gap:4px; }
    .bar { display:none; }
    table { display:table; overflow:visible; }
    tr,.card { break-inside:avoid; }
    th,td { min-width:0; padding:6px; }
    h2 { break-after:avoid; }
  }
</style>
</head>
<body>
<div class="wrap">
  {{$rows := findings .}}
  <header>
    <div>
      <div class="mono muted">SITE LENS &middot; WEBSITE REVIEW &middot; {{readableDate .Run.CreatedAt}}</div>
      <h1>{{with startAddress .}}<a href="{{.}}" rel="noreferrer noopener">{{addressName .}}</a>{{else}}{{.Site.BaseDomain}}{{end}}</h1>
      {{if eq .Run.State "paused"}}<strong>Unfinished report</strong>{{end}}
      <p>{{if emptyPages .}}We opened {{.Coverage.PageCount}} {{if eq .Coverage.PageCount 1}}page{{else}}pages{{end}} but found too little content to review.{{else}}We reviewed {{.Coverage.PageCount}} {{if eq .Coverage.PageCount 1}}page{{else}}pages{{end}}.{{end}}
      {{with $rows}}{{with index . 0}}<strong>First request for the website team</strong> &mdash; {{.Request}}.{{end}}
      {{else}}{{if .Coverage.SavedHTMLPages}}These checks found no problems.{{else}}Check the starting address and try again.{{end}}{{end}}</p>
    </div>
  </header>
  {{$scores := .Health}}
  {{if and (not .Health.Overall) .SampleHealth.Overall}}
  {{$scores = .SampleHealth}}
  <h2>Score of the {{.Coverage.PageCount}} {{if eq .Coverage.PageCount 1}}page{{else}}pages{{end}} read. {{if or .Run.Waiting (eq .Run.CompletionReason "budget")}}The site has more.{{else}}We could not check the whole site.{{end}}</h2>
  {{if index .Coverage.DispositionCounts "rate_limited"}}<p>The site limited requests. Try again later.</p>{{end}}
  {{end}}
  {{if or $scores.Overall $scores.Accessibility}}
  {{if not $scores.Overall}}<p>No overall score. {{or .SampleHealth.UnavailableReason .Health.UnavailableReason}}. The other scores are out of 100.</p>{{end}}
  <section class="grid grid-5">
    {{if $scores.Overall}}<div class="card">
      <div class="mono muted">OVERALL HEALTH</div>
      <div class="score-val" style="color:var(--{{scoreTone $scores.Overall}})">{{score $scores.Overall}}{{if $scores.Overall}}<span class="muted" style="font-size:14px">/100</span>{{end}}</div>
      {{if and .Diff .Diff.OverallScoreDelta}}<div class="mono muted">Since the earlier review: {{scoreDelta .Diff.OverallScoreDelta}}</div>{{end}}
      <p>Each score is out of 100. It depends on how serious each finding is and on the share of pages it affects.</p>
      {{range index $scores.Causes "overall"}}<div>{{.}}</div>{{end}}
      {{if $scores.Overall}}<div class="bar"><span style="width:{{$scores.Overall}}%;background:var(--{{scoreTone $scores.Overall}})"></span></div>{{end}}
    </div>{{end}}
    {{if $scores.SEO}}<div class="card">
      <div class="mono muted">SEARCH</div>
      <div class="score-val" style="color:var(--{{scoreTone $scores.SEO}})">{{score $scores.SEO}}</div>
      {{if and .Diff .Diff.SEOScoreDelta}}<div class="mono muted">Change: {{scoreDelta .Diff.SEOScoreDelta}}</div>{{end}}
      <p>We checked what search engines can read about each page.</p>
      {{range index $scores.Causes "seo"}}<div>{{.}}</div>{{end}}
      {{if $scores.SEO}}<div class="bar"><span style="width:{{$scores.SEO}}%;background:var(--{{scoreTone $scores.SEO}})"></span></div>{{end}}
    </div>{{end}}
    <div class="card">
      <div class="mono muted">SITE RELIABILITY</div>
      <div class="score-val" style="color:var(--{{scoreTone $scores.Technical}})">{{score $scores.Technical}}</div>
      {{if and .Diff .Diff.TechnicalScoreDelta}}<div class="mono muted">Change: {{scoreDelta .Diff.TechnicalScoreDelta}}</div>{{end}}
      <div>Broken addresses: {{.Coverage.BrokenURLCount}} of the {{.Coverage.ObservedURLs}} we opened</div>
      <p>We checked these addresses and the settings for phone screens. We did not open every link on the pages.</p>
      {{range index $scores.Causes "technical"}}<div>{{.}}</div>{{end}}
      {{if $scores.Technical}}<div class="bar"><span style="width:{{$scores.Technical}}%;background:var(--{{scoreTone $scores.Technical}})"></span></div>{{end}}
    </div>
    <div class="card">
      <div class="mono muted">ACCESSIBILITY</div>
      <div class="score-val" style="color:var(--{{scoreTone $scores.Accessibility}})">{{score $scores.Accessibility}}</div>
      {{if and .Diff .Diff.A11yScoreDelta}}<div class="mono muted">Change: {{scoreDelta .Diff.A11yScoreDelta}}</div>{{end}}
      <p>We checked for barriers such as buttons that a screen reader cannot name.</p>
      {{range index $scores.Causes "accessibility"}}<div>{{.}}</div>{{end}}
      {{if $scores.Accessibility}}<div class="bar"><span style="width:{{$scores.Accessibility}}%;background:var(--{{scoreTone $scores.Accessibility}})"></span></div>{{end}}
    </div>
    {{if $scores.AIGEO}}<div class="card">
      <div class="mono muted">AI SEARCH</div>
      <div class="score-val" style="color:var(--{{scoreTone $scores.AIGEO}})">{{score $scores.AIGEO}}</div>
      {{if and .Diff .Diff.AIGEOScoreDelta}}<div class="mono muted">Change: {{scoreDelta .Diff.AIGEOScoreDelta}}</div>{{end}}
      <p>We checked which assistants the site lets in and how it labels key details.</p>
      {{range index $scores.Causes "ai_geo"}}<div>{{.}}</div>{{end}}
      {{if $scores.AIGEO}}<div class="bar"><span style="width:{{$scores.AIGEO}}%;background:var(--{{scoreTone $scores.AIGEO}})"></span></div>{{end}}
    </div>{{end}}
  </section>
  {{else}}<div class="card">No score. {{if eq .Run.State "paused"}}The review is paused. Resume it to finish the checks.{{else if not .Coverage.SavedHTMLPages}}There were no pages to check.{{else}}{{or .SampleHealth.UnavailableReason .Health.UnavailableReason}}.{{end}}</div>{{end}}


  {{with .Diff}}{{with changeLines .}}
  <section class="card"><h2>What changed</h2>
  {{range .}}<p>{{.}}</p>{{end}}
  </section>{{end}}{{if and .ScoreUnavailableReason .A11yScoreDelta}}<p>We cannot compare the overall and search scores with the ones before. The pages open to search changed, or there were none.</p>{{else if and .ScoreUnavailableReason .TechnicalScoreDelta}}<p>We cannot compare the overall and accessibility scores with the ones before. A script or a style may now name a control that had no name. Check it in a browser.</p>{{else if .ScoreUnavailableReason}}<p>We cannot compare this score with the one before. The two reviews differ in their pages, settings or checks, or one is unfinished.</p>{{end}}{{end}}
 <h2>What we checked</h2>
  <p>We read each page as the server sent it, before any scripts ran. We did not test speed, forms, payments or how the pages look.</p>
  <section class="grid grid-3">
    <div class="card">
      <div class="mono muted">PAGES AND LINKS</div>
      <div class="kv"><span>Addresses read</span><strong>{{.Run.Read}}</strong></div>
      <div class="kv"><span>Pages reviewed</span><strong>{{.Coverage.PageCount}}</strong></div>
      <div class="kv"><span>Addresses that failed</span><strong>{{.Run.Failed}}</strong></div>
      {{with .Run.Elsewhere}}<div class="kv"><span>Addresses that lead to another site</span><strong>{{.}}</strong></div>{{end}}{{with .Run.Limited}}<div class="kv"><span>Addresses that our own limit cut short</span><strong>{{.}}</strong></div>{{end}}
      {{with .Run.ReadLater}}<div class="kv"><span>Addresses the site asked us to read later</span><strong>{{.}}</strong></div>{{end}}
      {{with .Run.Closed}}<div class="kv"><span>Addresses that need a sign-in or refused us</span><strong>{{.}}</strong></div>{{end}}
      <div class="kv"><span>Addresses the site asked us to skip</span><strong>{{.Run.NotAllowed}}</strong></div>
 <p>We count each page once. An address can also lead to a copy, to another page or to a file, such as a PDF.</p>
 {{with outsideStart .}}<p>{{.}}</p>{{end}}
 {{with closedPages .}}<div>These pages ask search engines not to list them. That is right for a basket or an old archive. A page that customers look for should be open.</div>
 <ul class="clean">{{range .}}<li>{{if webAddress .}}<a href="{{.}}" rel="noreferrer noopener">{{.}}</a>{{else}}{{.}}{{end}}</li>{{end}}</ul>{{end}}
 {{with .ClosedURLs}}<div>These addresses need a sign-in or refused our program. That is right for a members’ area. Open them in a private window if every visitor should see them.</div>
 <ul class="clean">{{range firstURLs . 5}}<li>{{if webAddress .}}<a href="{{.}}" rel="noreferrer noopener">{{.}}</a>{{else}}{{.}}{{end}}</li>{{end}}</ul>{{if gt (len .) 5}}<p>The technical report lists all {{len .}}.</p>{{end}}{{end}}
 {{with oldAddressNote .Run}}<p>{{.}}</p>{{end}}
 {{if .Run.OtherFormLinks}}<p>The pages link to {{.Run.OtherFormLinks}} {{if eq .Run.OtherFormLinks 1}}address{{else}}addresses{{end}} at {{.Run.OtherForm}}, the other form of this address. {{if eq .Run.OtherFormLinks 1}}We did not read it.{{else}}We did not read them.{{end}} Start the review there.</p>{{end}}
 {{if .Run.LeftOut}}<p>{{.Run.LeftOut}} {{if eq .Run.LeftOut 1}}address{{else}}addresses{{end}} left out because of the limit on requests.</p>{{end}}
 {{with .Run.Waiting}}<p>The site names at least {{.}} more {{if eq . 1}}address{{else}}addresses{{end}}. {{with $.Coverage.PageCount}}This report covers the first {{.}} {{if eq . 1}}page{{else}}pages{{end}}.{{end}}</p>{{end}}
      {{with .Coverage.DispositionCounts}}
      {{if or (index . "session_limit") (index . "calendar_limit") (index . "query_family_limit") (index . "template_limit")}}<p>Some addresses were left out to avoid checking too many similar pages.</p>{{end}}
      {{if index . "sign_in"}}<p>We left out links that may contain private sign-in details.</p>{{end}}
      {{end}}
      {{with .Discovery}}{{if .InventoryCount}}<p>Inventory supplied by the site team. {{.InventoryCount}} addresses.</p>{{end}}
      {{if .SampleOnly}}<p>We read only part of the site’s list of pages. That is enough for a sample.</p>{{else if .Partial}}<p>We could not check the full list of pages.</p>{{end}}{{range .Faults}}<p>{{.}}</p>{{end}}{{with .OtherSites}}<p>The file robots.txt also lists {{.}} {{if eq . 1}}sitemap{{else}}sitemaps{{end}} of other websites. Check whether they belong there.</p>{{end}}{{end}}
    </div>
    <div class="card">
      <div class="mono muted">READING AND NAVIGATION</div>
      <div class="kv"><span>Words per page, with menus and hidden text (median, rounded)</span><strong>{{with .Coverage.MedianWordCount}}{{.}}{{else}}{{uncountedWords .Coverage}}{{end}}</strong></div>
      <div class="kv"><span>Pages without a readable main heading in the code</span><strong>{{.Accessibility.MissingH1}}</strong></div>
      <div class="kv"><span>Pages with images that have no text description in the code</span><strong>{{.Accessibility.MissingImageAlt}}</strong></div>
      <p>We do not count images that the code marks as decoration. Check that they show nothing important.</p>
      <p>Automated checks can miss barriers. Try the site with a keyboard and a screen reader.</p>
    </div>
    <div class="card">
      <div class="mono muted">WHO CAN READ THESE PAGES AUTOMATICALLY</div>
      {{with .AIGEO.SiteCheck}}
      {{range groupCrawlers .Crawlers}}
      <div class="kv"><span>{{.Name}}{{if eq .Name "Collectors of training text"}}<br>Your choice, no fault.{{end}}</span>{{if .State}}<strong>{{.State}}</strong>{{end}}</div>
      {{if not .State}}<details><summary>Access varies by service</summary>{{range .Members}}<div class="kv"><span>{{.UserAgent}}</span><strong>{{.AccessSummary}}</strong></div>{{end}}</details>{{end}}
      {{end}}
      {{if .RobotsHasHTML}}<p>The address /robots.txt opens a web page or includes part of one. Ask the site team to serve only crawler instructions there.</p>{{end}}
      {{if eq .LLMSTxtKind "html"}}<p>The optional guide at /llms.txt opens a web page. Check that address if you meant to publish a text guide.</p>{{else if .DocumentNotes}}{{range .DocumentNotes}}{{if containsGuide .}}<p>{{.}}</p>{{end}}{{end}}{{end}}
      {{else with .AIGEO.PausedAccess}}<p>Access in robots.txt for the pages saved so far</p>
      {{range groupCrawlers .}}<div>{{.Name}}{{if eq .Name "Collectors of training text"}} (Your choice, no fault.){{end}} — {{if .State}}{{.State}}{{else}}{{range .Members}}{{.UserAgent}} {{.AccessSummary}} {{end}}{{end}}</div>{{end}}
      {{else}}{{if eq .Run.State "paused"}}<p>We have not checked access yet. Resume the review to check it.</p>{{else}}<p>We could not check access for these services.</p>{{end}}{{end}}
    </div>
  </section>
  <h2>What to ask the site team</h2>
  {{with $rows}}
  <table>
    <thead><tr><th>Priority</th><th>What we found</th><th>Why it matters</th><th>What to ask for</th></tr></thead>
    <tbody>
    {{range .}}
      <tr>
        <td><span class="pill {{priorityClass .Priority}}">{{priorityLabel .Priority}}</span></td>
        <td><strong>{{.Problem}}</strong><div>{{.Scope}}</div>
          <ul class="clean">{{range .Examples}}<li>{{if webAddress .}}<a href="{{.}}" rel="noreferrer noopener">{{.}}</a>{{else}}{{.}}{{end}}</li>{{end}}</ul>
          {{with .Element}}<div class="muted">In the code: <code>{{.}}</code></div>{{end}}
        </td>
        <td>{{.Impact}}</td>
        <td>{{.Request}}.{{with .Term}}<div class="muted">Name in the code: <code>{{.}}</code></div>{{end}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{else}}<div class="card muted">{{if .Coverage.SavedHTMLPages}}These checks found no problems.{{else}}There were no pages to check.{{end}}</div>{{end}}

  <footer>Site Lens</footer>
</div>
</body>
</html>`))

// reportScript is the only script the content security policy of the report allows.
const reportScript = `
document.querySelectorAll('table').forEach(function(table) {
  if (!table.tHead) return;
  var titles = table.tHead.rows[0].cells;
  table.querySelectorAll('tbody tr').forEach(function(row) {
    Array.from(row.cells).forEach(function(cell, i) {
      if (titles[i]) cell.dataset.title = titles[i].textContent;
    });
  });
  table.classList.add('stackable');
});
function filterRoutes() {
  var query = document.getElementById('route-q').value.toLowerCase();
  var state = document.getElementById('route-state').value;
  var visible = 0;
  document.querySelectorAll('#routes tbody tr').forEach(function(row) {
    var match = state === 'owner' ? row.dataset.owner === 'yes' : !state || row.dataset.state === state;
    row.hidden = !match || row.textContent.toLowerCase().indexOf(query) < 0;
    if (!row.hidden) visible++;
  });
  document.getElementById('route-count').textContent = visible + ' shown';
}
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
[['route-q', filterRoutes], ['route-state', filterRoutes], ['q', filterRows], ['cat', filterRows], ['sev', filterRows]].forEach(function(field) {
  var element = document.getElementById(field[0]);
  if (element) element.addEventListener(element.tagName === 'SELECT' ? 'change' : 'input', field[1]);
});
`

var technicalTmpl = template.Must(template.New("technical").Funcs(htmlFuncs).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{scriptPolicy}}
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
  @media (max-width:740px) {
    .stackable thead {position:absolute; width:1px; height:1px; overflow:hidden; clip-path:inset(50%);}
    table.stackable, .stackable tbody, .stackable tr:not([hidden]), .stackable td {display:block; width:100%;}
    .stackable tr {padding:6px 0; border-top:2px solid var(--border);}
    .stackable td {border:0; padding:6px 12px; font-size:14px;}
    .stackable td::before {content:attr(data-title); display:block; color:var(--muted); font:600 11px/1.6 ui-monospace,monospace; text-transform:uppercase;}
    .toolbar input {max-width:100%;}
  }
  nav {display:flex; flex-wrap:wrap; gap:10px 22px; font-size:14px; margin-bottom:20px;}
  .route-conflict {color:#fda4af;}
  .route-unknown {color:#fde68a;}
  .route-consistent {color:#6ee7b7;}
  .toolbar { display: flex; flex-wrap: wrap; gap: 10px; margin-bottom: 14px; }
  input, select { background: var(--surface); color: var(--text); border: 1px solid var(--border); border-radius: 6px; padding: 7px 10px; font-size: 13px; }
  table { width: 100%; border-collapse: collapse; font-size: 13px; background: var(--surface); border: 1px solid var(--border); }
  th, td { text-align: left; padding: 9px 11px; border-bottom: 1px solid var(--border); vertical-align: top; }
  th { background: var(--raised); color: var(--muted); font-size: 11px; text-transform: uppercase; letter-spacing: 0.04em; overflow-wrap: normal; }
  .pill { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; text-transform: uppercase; white-space: nowrap; }
  #issues-table th, #issues-table td:nth-child(1), #issues-table td:nth-child(2), #issues-table td:nth-child(4) { white-space: nowrap; overflow-wrap: normal; }
  .badge-error { background: rgba(225,29,72,0.2); color: #fda4af; }
  .badge-warn { background: rgba(245,158,11,0.2); color: #fde68a; }
  .badge-info { background: rgba(59,130,246,0.2); color: #bfdbfe; }
  details { margin-top: 6px; }
  summary { cursor: pointer; color: #93c5fd; font-size: 12px; }
  .ex-list { margin: 6px 0 0; padding-left: 16px; font-size: 12px; }
  .card { background: var(--surface); border: 1px solid var(--border); border-radius: 6px; padding: 14px; }
  .wrap { overflow-wrap:anywhere; }
  a { color:#93c5fd; text-underline-offset:3px; }
  table { overflow-wrap:anywhere; }
  @media (max-width:740px) {
    .wrap { padding:18px 12px 32px; }
    table { display:block; overflow-x:auto; }
    th,td { min-width:115px; }
    .grid-3, .grid-5 {grid-template-columns:1fr;}
    h2 {flex-wrap:wrap;}
    .kv {flex-wrap:wrap;}
  }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <div class="mono muted">SITE LENS &middot; TECHNICAL ENGINEERING ACTION PLAN</div>
    <h1>{{.Site.BaseDomain}} — Run #{{.Run.ID}}</h1>
    <p>` + priorityGuide + `</p>
    <div class="mono muted">{{if eq .Run.State "paused"}}Unfinished report. {{end}}State: {{.Run.State}} &middot; Discovered: {{.Run.Discovered}} &middot; Attempted: {{.Run.Attempted}} &middot; Saved HTML: {{.Coverage.SavedHTMLPages}} &middot; Broken: {{.Coverage.BrokenURLCount}} &middot; Rules: {{.Provenance.RuleVersion}}</div>
  </header>
  <nav aria-label="Report sections">
   <a href="#broken">Fetch failures</a>
   {{if .Discovery}}<a href="#inventory">Route inventory</a>{{end}}
   {{if .ProviderPolicy}}<a href="#policy">Provider policy</a>{{end}}
   {{if .Indexing}}<a href="#indexing">Indexing</a>{{end}}
   {{if .Locale}}<a href="#locales">Locales</a>{{end}}
   {{if .Profile}}<a href="#profile">Site profile</a>
   {{end}}{{if .Graph}}<a href="#graph">Internal links</a>{{end}}
   {{if .Overlap}}<a href="#overlap">Content overlap</a>{{end}}
   {{if .Entities}}<a href="#entities">Entities</a>{{end}}
   {{if .Experience}}<a href="#experience">Experience</a>{{end}}
   {{if .Rendering}}<a href="#rendering">Rendered pages</a>{{end}}
   <a href="#issues">Issue controls</a>
  </nav>

  {{range .Run.Notices}}<p>{{.}}</p>{{end}}
  {{if .Run.CompletionReason}}<p>Completion reason <strong>{{.Run.CompletionReason}} · {{.Run.Waiting}} waiting</strong></p>{{end}}
  {{with .Coverage.UnreadOmitted}}<p>{{.}} unread addresses left out of the report. The database keeps the full list.</p>{{end}}
  {{if .Coverage.ValidatorsCaptured}}<p>Stored validators · {{.Coverage.ValidatorsCaptured}}. Conditional attempts · {{.Coverage.ConditionalRequests}}. Reused after HTTP 304 · {{.Coverage.RevalidatedPages}}. Full retries requested · {{.Coverage.ValidationRetries}}. Status totals describe effective responses.</p>{{end}}
  {{if .Health.UnavailableReason}}<p>Site score unavailable. {{.Health.UnavailableReason}}.</p>{{end}}
  {{if .Diff}}
  <h2>Run-over-Run Diff (Run #{{.Diff.BaseRunID}} &rarr; Run #{{.Diff.TargetRunID}})</h2>
  <div class="card mono" style="margin-bottom:16px">
    {{if .Diff.IncompatibleReason}}Comparison unavailable. {{.Diff.IncompatibleReason}}.{{else}}
    {{with .Diff.DiscoveryNote}}<p>{{.}}</p>{{end}}
    {{with .Diff.Totals}}<p>Pages {{.BasePages}} → {{.TargetPages}} · Issues {{.BaseIssues}} → {{.TargetIssues}}</p>{{end}}
    Changes in totals · Pages {{signedDelta .Diff.SavedPagesDelta}} &middot; Broken: {{signedDelta .Diff.BrokenURLsDelta}} &middot; Issues: {{signedDelta .Diff.TotalIssuesDelta}} &middot; Overall: {{scoreDelta .Diff.OverallScoreDelta}} &middot; SEO: {{scoreDelta .Diff.SEOScoreDelta}} · Technical: {{scoreDelta .Diff.TechnicalScoreDelta}} &middot; A11y: {{scoreDelta .Diff.A11yScoreDelta}} &middot; AI/GEO: {{scoreDelta .Diff.AIGEOScoreDelta}}
    {{if .Diff.ScoreUnavailableReason}}<p>{{if or .Diff.A11yScoreDelta .Diff.TechnicalScoreDelta}}Some score{{else}}Score{{end}} changes unavailable. {{.Diff.ScoreUnavailableReason}}.</p>{{end}}
    <p>{{.Diff.ComparablePages}} shared HTML addresses · {{.Diff.URLCounts.FixedBroken}} broken URLs fixed · {{.Diff.URLCounts.StillBroken}} still broken · {{.Diff.URLCounts.UnobservedBroken}} broken URLs unobserved · {{.Diff.URLCounts.Moved}} moved URLs{{with .Diff.NowClosedURLs}} · {{$.Diff.URLCounts.NowClosed}} now ask for a sign-in or refuse the crawl: {{range $i, $u := .}}{{if lt $i 3}}{{if $i}}, {{end}}{{$u}}{{end}}{{end}}{{end}}</p>
    {{if .Diff.CountsTargets}}<p>Issue totals group findings. Changes count individual links and other affected items separately.</p>{{end}}
    {{with .Diff.FindingCounts}}<p>New {{index . "introduced"}} · Fixed {{index . "fixed"}} · Still there {{index . "still_failing"}} · Not looked at again {{index . "unobserved"}} · Excluded from search {{index . "excluded_from_search"}} · First seen {{index . "first_seen"}} · Moved {{index . "moved"}} · Withdrawn {{index . "withdrawn"}}</p>{{end}}
    {{end}}
  </div>
  {{end}}

  <h2>Observed indexing and snippet restrictions</h2>
  <div class="card mono">
    HTML · {{.Coverage.NoindexPages}} noindex · {{.Coverage.NoSnippetPages}} nosnippet · {{.Coverage.HTMLWithHeaderEvidence}} of {{.Coverage.Content}} pages with header evidence
    {{if .Coverage.NonHTMLWithHeaderEvidence}}<br>Non-HTML · {{.Coverage.NoindexNonHTML}} noindex · {{.Coverage.NoSnippetNonHTML}} nosnippet · {{.Coverage.NonHTMLWithHeaderEvidence}} resources with header evidence{{end}}
  </div>
  <h2 id="broken">Broken URLs &amp; Referring Internal Pages ({{len .BrokenURLs}})</h2>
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
  <div class="card muted">{{if .Coverage.SavedHTMLPages}}No broken URLs detected.{{else}}No pages to check. Review the saved attempts.{{end}}</div>
  {{end}}
  {{with .ClosedURLs}}
  <h2 id="closed">Sign-in or access refused ({{len .}})</h2>
  <p>Not counted as broken. Check in a private window whether visitors should see these pages.</p>
  <table>
    <thead><tr><th>URL</th><th>Outcome</th><th>Referring Pages</th><th>Sample Internal Referrers</th></tr></thead>
    <tbody>
      {{range .}}
      <tr>
        <td class="mono">{{.URL}}</td>
        <td class="mono">{{statusLabel .StatusCode .ErrorType}}</td>
        <td class="mono">{{.ReferringCount}}</td>
        <td class="mono muted">{{join .ReferringPages ", "}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{end}}
  {{with oldAddressNote .Run}}<p>{{.}}</p>{{end}}

  {{with .Discovery}}
  <h2 id="inventory">Inventory, sitemaps and preferred URLs</h2>
  {{if .InventoryCount}}<p>Owner inventory · {{.InventoryCount}} routes · {{routeCounts .InventoryCounts}}</p>{{end}}
  <p>All routes · {{routeCounts .Counts}}</p>
  {{if .Partial}}<p><strong>Incomplete discovery.</strong> Missing entries cannot be confirmed.</p>{{end}}
  {{range .Manifests}}{{if .LocationErrors}}<p>{{.URL}} {{range .LocationErrors}}{{.}} {{end}}</p>{{end}}{{if or .PartialReason .InvalidLastmod}}<p class="mono">{{.URL}} · {{.PartialReason}}{{if .InvalidLastmod}} · Invalid lastmod{{end}}</p>{{end}}{{end}}
  <div class="toolbar">
   <input type="search" id="route-q" aria-label="Search routes" placeholder="Find a URL or family">
   <select id="route-state" aria-label="Route selection">
    <option value="">All displayed routes</option>
    {{if .InventoryCount}}<option value="owner">Owner inventory</option>{{end}}
    <option value="conflict">Conflicts</option><option value="unknown">Unknown</option><option value="consistent">Consistent</option>
   </select>
   <span id="route-count" class="muted" role="status" aria-live="polite"></span>
  </div>
  <table id="routes"><thead><tr><th>URL and family</th><th>Outcome</th><th>Observed evidence</th><th>Preferred and final destinations</th></tr></thead>
  <tbody>{{range $i,$r:=.Rows}}{{if lt $i 100}}
  <tr data-state="{{.Disposition}}" data-owner="{{if .Intent}}yes{{end}}"><td class="mono">{{.URL}}{{with .Intent}}<br>{{.Family}} · {{.Visibility}} · priority {{.Priority}}{{end}}</td>
  <td><strong class="route-{{.Disposition}}">{{.Disposition}}</strong><br>{{routeReasons .Reasons}}{{if .RestrictedProducts}}<br>{{join .RestrictedProducts ", "}}{{end}}</td>
  <td>{{.Observed}}{{if .Status}} · HTTP {{.Status}}{{end}}<br>Source entries {{len .Memberships}} · Referring pages {{.InternalSources}}</td>
  <td class="mono">{{if .Canonical}}Canonical {{.Canonical}}<br>{{end}}{{if .FinalURL}}Final {{.FinalURL}}{{end}}{{with .Intent}}{{if .MigrationTarget}}<br>Expected {{.MigrationTarget}}{{end}}{{end}}</td></tr>
  {{end}}{{end}}</tbody></table>
  {{if gt (len .Rows) 100}}<p>Filters cover the first 100 rows. The report includes {{len .Rows}} route examples.</p>{{end}}
  {{end}}
  {{if .ProviderPolicy}}<section id="policy">{{providerPolicy .ProviderPolicy}}</section>{{end}}
  {{if .Indexing}}<section id="indexing">{{indexing .Indexing}}</section>{{end}}
  {{if .Locale}}<section id="locales">{{localeAudit .Locale}}</section>{{end}}
  {{if .Profile}}<section id="profile">{{siteProfile .Profile}}</section>
  {{end}}{{if .Graph}}<section id="graph">{{graph .Graph}}</section>{{end}}
  {{if .Overlap}}<section id="overlap">{{overlap .Overlap}}</section>{{end}}
  {{if .Entities}}<section id="entities">{{entities .Entities}}</section>{{end}}
  {{if .Experience}}<section id="experience">{{experience .Experience}}</section>{{end}}
  {{if .Rendering}}<section id="rendering">{{parity .Rendering}}</section>{{end}}
  <details class="card">
  <summary>Coverage, access, scores and trends</summary>
  <p>Deterministic Rules: {{.Provenance.RuleVersion}} · Score Model {{.Provenance.ScoreModel}} · {{.Provenance.GeneratorVersion}} · {{.Provenance.GeneratedAt}}</p>
  <p>{{.Accessibility.Scope}}</p>
  <h2>Crawl Coverage &amp; Domain Snapshot <span class="pill pill-fact">Observed Facts</span></h2>
  <section class="grid grid-3">
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">CRAWL COVERAGE</div>
      <div class="kv"><span>HTML Pages Saved</span><strong>{{.Coverage.SavedHTMLPages}}</strong></div>
      {{range .Run.Notices}}<p>{{.}}</p>{{end}}
  {{if .Run.CompletionReason}}<div class="kv"><span>Completion reason</span><strong>{{.Run.CompletionReason}} · {{.Run.Waiting}} waiting</strong></div>{{end}}
      <div class="kv"><span>Addresses checked</span><strong>{{.Coverage.ObservedURLs}}</strong></div>
      <div class="kv"><span>URLs Attempted</span><strong>{{.Run.Attempted}}</strong></div>
      <div class="kv"><span>Broken URLs (4xx/5xx/err)</span><strong>{{.Coverage.BrokenURLCount}}</strong></div>
      <div class="kv"><span>Redirected requests</span><strong>{{.Coverage.RedirectURLCount}}</strong></div>
      <div class="kv"><span>HTML noindex / nosnippet</span><strong>{{.Coverage.NoindexPages}} / {{.Coverage.NoSnippetPages}}</strong></div>
      <div class="kv"><span>HTML header evidence</span><strong>{{.Coverage.HTMLWithHeaderEvidence}} / {{.Coverage.Content}}</strong></div>
      {{if .Coverage.NonHTMLWithHeaderEvidence}}<div class="kv"><span>Non-HTML noindex / nosnippet</span><strong>{{.Coverage.NoindexNonHTML}} / {{.Coverage.NoSnippetNonHTML}}</strong></div>{{end}}
      <div class="kv"><span>Median Word Count</span><strong>{{with .Coverage.MedianWordCount}}{{.}}{{else}}{{uncountedWords .Coverage}}{{end}}</strong></div>
    </div>
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">AI / GEO SIGNALS</div>
      <div class="kv"><span>Typed JSON-LD Coverage</span><strong>{{if .Coverage.Content}}{{pct .AIGEO.StructuredDataCoverage}}{{else}}No pages read{{end}}</strong></div>
      <div class="kv"><span>Invalid JSON-LD Pages</span><strong>{{.AIGEO.InvalidJSONLDPages}}</strong></div>
      <div class="kv"><span>Raw Shortcode / Markup Pollution</span><strong>{{.AIGEO.RawMarkupPollutionPages}}</strong></div>
      <div class="kv"><span>Weak Answer Structure</span><strong>{{.AIGEO.WeakAnswerReadiness}}</strong></div>
      {{if .AIGEO.SiteCheck}}
      {{range .AIGEO.SiteCheck.DocumentNotes}}<p class="notice">{{.}}</p>{{end}}
      {{range .AIGEO.SiteCheck.Crawlers}}<div class="kv"><span>{{.UserAgent}}{{if not .Pages}} on {{crawlerPath .}}{{end}}</span><strong>{{.AccessSummary}}</strong></div>{{end}}
      <div class="kv"><span>/llms.txt Status</span><strong>{{if .AIGEO.SiteCheck.LLMSTxtStatus}}HTTP {{.AIGEO.SiteCheck.LLMSTxtStatus}}{{if .AIGEO.SiteCheck.LLMSTxtBytes}} ({{.AIGEO.SiteCheck.LLMSTxtBytes}} B){{end}}{{else}}unknown{{end}}</strong></div>
      {{end}}
    </div>
    <div class="card">
      <div class="mono muted" style="margin-bottom:8px">ACCESSIBILITY SIGNALS</div>
      <div class="kv"><span>Pages missing H1 / with several H1</span><strong>{{.Accessibility.MissingH1}} / {{.Accessibility.MultipleH1}}</strong></div>
      <div class="kv"><span>Pages missing &lt;html lang&gt;</span><strong>{{.Accessibility.MissingHTMLLang}}</strong></div>
      <div class="kv"><span>Pages with images missing alt</span><strong>{{.Accessibility.MissingImageAlt}}</strong></div>
      {{with .Accessibility.UnnamedButtons}}<div class="kv"><span>Unnamed buttons, on all pages</span><strong>{{.}}</strong></div>{{end}}
      {{with .Accessibility.UnlabelledFields}}<div class="kv"><span>Fields without a label, on all pages</span><strong>{{.}}</strong></div>{{end}}
      <div class="kv"><span>Pages with empty / unlabelled links</span><strong>{{.Accessibility.EmptyAnchorText}} / {{.Accessibility.UnlabelledLinks}}</strong></div>
      <div class="kv"><span>Pages missing &lt;main&gt; / with heading skips</span><strong>{{.Accessibility.MissingMainLandmark}} / {{.Accessibility.HeadingLevelSkips}}</strong></div>
    </div>
  </section>

  {{if or .Locale .Entities .Rendering .Experience .Graph .Overlap .Profile}}
  <h2>Additional observations</h2>
  <div class="card">
    {{with .Profile}}<div class="kv"><span>Site profile · {{.ProfileID}}</span><strong>{{.Status}} · {{index .Counts "fail"}} failed · {{index .Counts "unknown"}} unknown</strong></div>
    {{end}}{{with .Locale}}<div class="kv"><span>Languages and alternates</span><strong>{{index .Counts "conflict"}} conflicts · {{index .Counts "review"}} reviews · {{index .Counts "unknown"}} unknown</strong></div>{{end}}
    {{with .Overlap}}<div class="kv"><span>Content pairs for review</span><strong>{{.Exact}} exact · {{.Near}} similar · {{.Eligible}} pages eligible</strong></div>{{end}}
    {{with .Graph}}<div class="kv"><span>Reachable from the starting page</span><strong>{{.Reachable}} of {{.Pages}} reachable · {{.Bottlenecks}} bottlenecks{{if .Incomplete}} · limited sample{{end}}</strong></div>{{end}}
    {{with .Entities}}<div class="kv"><span>Pages for structured data review</span><strong>{{.Coverage.Review}} of {{.Coverage.Pages}} · {{.Coverage.VisibleConflicts}} with conflicting passages</strong></div>{{end}}
    {{with .Rendering}}<div class="kv"><span>Browser comparison</span><strong>{{.Observed}} observed · {{.Changed}} changed · {{.Unknown}} unknown</strong></div>{{end}}
    {{with .Experience}}<div class="kv"><span>Experience samples</span><strong>{{len .Field}} field · {{len .Lab}} lab · {{len .Scans}} accessibility scans</strong></div>{{end}}
  </div>
  {{end}}
  {{with .Discovery}}
  <h2>Inventory and discovery</h2>
  {{if .InventoryCount}}<p>Owner inventory · {{.InventoryCount}} routes · {{routeCounts .InventoryCounts}}</p>{{end}}
  <p>All routes · {{routeCounts .Counts}}</p>
  {{if .Partial}}<p>Incomplete discovery sources. Check the technical report before drawing conclusions about missing URLs.</p>{{end}}
  {{end}}
  {{with .ProviderPolicy}}
  {{with policySummary .}}
  <h2>Provider access by purpose</h2>
  <p>{{len .Decisions}} simulated decisions · {{if .Specified}}{{.Unexpected}} current or preview mismatches{{else}}No owner intent supplied{{end}} · {{.Unknown}} unknown current states. Review the policy evidence in the technical report.</p>
  {{end}}
  {{end}}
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
      {{if .Analytics.Latest.Metrics.Has "clicks"}}<div><div class="mono muted">GSC CLICKS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Clicks}}</div></div>{{end}}
      {{if .Analytics.Latest.Metrics.Has "impressions"}}<div><div class="mono muted">GSC IMPRESSIONS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Impressions}}</div></div>{{end}}
      {{if .Analytics.Latest.Metrics.Has "external_backlinks"}}<div><div class="mono muted">EXT. BACKLINKS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.ExternalBacklinks}}</div></div>{{end}}
      {{if .Analytics.Latest.Metrics.Has "views"}}<div><div class="mono muted">WEB VIEWS</div><div class="score-val" style="font-size:24px">{{.Analytics.Latest.Metrics.Views}}</div></div>{{end}}
      {{if .Analytics.Latest.Metrics.Has "ai_referral_sessions"}}<div><div class="mono muted">AI REFERRAL SESSIONS</div><div class="score-val" style="font-size:24px;color:#d8b4fe">{{.Analytics.Latest.Metrics.AIReferralSessions}}</div>{{if .Analytics.Latest.Metrics.Has "ai_referral_key_events"}}<div class="mono muted">Key Events: {{.Analytics.Latest.Metrics.AIReferralKeyEvents}}{{if .Analytics.Latest.Metrics.AIReferralSessions}} ({{pct2 .Analytics.Latest.Metrics.AIReferralConvRate}}){{end}}</div>{{end}}</div>{{end}}
    </div>
  </div>
  {{end}}

  </details>
  <h2 id="issues">Deterministic Issue Controls ({{len .IssueGroups}} active controls)</h2>
  <div class="toolbar">
    <input id="q" aria-label="Search issues" type="search" placeholder="Filter by code, title, or URL...">
    <select id="cat" aria-label="Issue category">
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
    <select id="sev" aria-label="Severity">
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
        <td class="mono">{{if .EligibleCount}}{{.Count}} of {{.EligibleCount}} ({{pct .AffectedPct}}){{else}}{{.Count}}{{end}}</td>
        <td>
          <div>{{.Summary}}</div><div>{{.WhyItMatters}}</div>
          {{if .TemplateElement}}<div>Check <code>{{.TemplateElement}}</code> in the template. It appears on {{.TemplatePages}} of {{.Count}} affected pages.</div>{{end}}
          {{if .HowToFix}}<ul class="ex-list">{{range .HowToFix}}<li>{{.}}</li>{{end}}</ul>{{end}}
          {{if .EvidenceFields}}<div class="mono muted" style="margin-top:4px">Evidence: {{join .EvidenceFields ", "}}</div>{{end}}
          {{if .Examples}}
          <details>
            <summary>Sample affected URLs ({{len .Examples}})</summary>
            <ul class="ex-list mono">
              {{range .Examples}}<li>{{.URL}}{{if .Details}} — <span class="muted">{{.Details}}</span>{{end}}{{range .Elements}}<div><code>{{.}}</code></div>{{end}}</li>{{end}}
            </ul>
          </details>
          {{end}}
        </td>
      </tr>
      {{end}}
    </tbody>
  </table>
</div>
<script>{{reportScript}}</script>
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

// scriptPolicy lets the browser run reportScript and nothing else, even if
// text of a crawled page ever reached the report as markup.
func scriptPolicy() template.HTML {
	sum := sha256.Sum256([]byte(reportScript))
	return template.HTML(`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">`)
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

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %d %d" width="100%%" height="180" role="img" aria-label="Longitudinal health scores chart">`, width, height)
	for _, yVal := range []int{0, 50, 100} {
		y := float64(padT) + plotH*(1.0-float64(yVal)/100.0)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#2d3138" stroke-dasharray="3,3"/>`, padL, y, width-padR, y)
		fmt.Fprintf(&b, `<text x="8" y="%.1f" fill="#a1a1aa" font-size="11" font-family="monospace">%d</text>`, y+4, yVal)
	}
	// Unavailable runs split the series. Never interpolate across a missing
	// observation or a change of rules or URL identity.
	series := func(color string, width float64, value func(HealthScores) *int) {
		var coords []string
		flush := func() {
			if len(coords) > 0 {
				fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="%.1f" points="%s"/>`, color, width, strings.Join(coords, " "))
				coords = coords[:0]
			}
		}
		for i, pt := range points {
			v := value(pt.Health)
			if v == nil || pt.BreakReason != "" {
				flush()
			}
			if v == nil {
				continue
			}
			x := float64(padL) + plotW*float64(i)/float64(len(points)-1)
			y := float64(padT) + plotH*(1.0-float64(*v)/100.0)
			coords = append(coords, fmt.Sprintf("%.1f,%.1f", x, y))
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="2.5" fill="%s"/>`, x, y, color)
		}
		flush()
	}
	series("#3B82F6", 2.5, func(h HealthScores) *int { return h.Overall })
	series("#10B981", 1.8, func(h HealthScores) *int { return h.Accessibility })
	series("#8B5CF6", 1.8, func(h HealthScores) *int { return h.AIGEO })

	for i, pt := range points {
		x := float64(padL) + (plotW * float64(i) / float64(len(points)-1))
		if pt.Health.Overall == nil {
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#a1a1aa" font-size="11"><title>%s</title>No score</text>`, x, height/2, template.HTMLEscapeString(pt.Health.UnavailableReason))
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%d" text-anchor="middle" fill="#a1a1aa" font-size="10" font-family="monospace">%s</text>`, x, height-8, template.HTMLEscapeString(pt.Date))
	}
	b.WriteString(`<text x="640" y="14" fill="#3B82F6" font-size="11" font-family="monospace">— Overall</text>`)
	b.WriteString(`<text x="730" y="14" fill="#10B981" font-size="11" font-family="monospace">— Accessibility</text>`)
	b.WriteString(`<text x="850" y="14" fill="#8B5CF6" font-size="11" font-family="monospace">— AI/GEO</text>`)
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

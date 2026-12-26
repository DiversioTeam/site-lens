package report

import (
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func LocaleMarkdown(a *seo.LocaleAudit) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Languages and regional variants\n\nRequested %s · %d documents · %d conflicts · %d reviews · %d unknown\n\n", discoveryCode(a.AcceptLanguage), len(a.Rows), a.Counts["conflict"], a.Counts["review"], a.Counts["unknown"])
	for _, r := range a.Rows[:min(len(a.Rows), 20)] {
		fmt.Fprintf(&b, "- %s · %s · lang %s · dir %s · text %s (%s) · %s · %d alternates", discoveryCode(r.URL), r.Disposition, discoveryCode(r.Declared), discoveryCode(r.Direction), r.Detected, r.Confidence, r.Segmentation, len(r.Alternates))
		if len(r.Reasons) > 0 {
			fmt.Fprint(&b, " · ", strings.Join(r.Reasons, ", "))
		}
		b.WriteByte('\n')
	}
	if len(a.Rows) > 20 {
		fmt.Fprintf(&b, "\n%d additional documents in JSON.\n", len(a.Rows)-20)
	}
	b.WriteByte('\n')
	return b.String()
}

var localeTemplate = template.Must(template.New("locales").Funcs(template.FuncMap{"join": strings.Join}).Parse(`
<h2>Languages and regional variants</h2>
<p>{{.Profile}} · Accept-Language <code>{{.AcceptLanguage}}</code>. The table shows up to 40 documents, conflicts first. The JSON includes all alternates.</p>
<table><thead><tr><th>Document</th><th>Declared and served</th><th>Text evidence</th><th>Variants</th></tr></thead><tbody>
{{range .Rows}}<tr><td><bdi>{{.URL}}</bdi>{{if .UnicodeURL}}<br><bdi>{{.UnicodeURL}}</bdi>{{end}}</td>
<td>lang <bdi>{{.Declared}}</bdi> · dir <bdi>{{.Direction}}</bdi>{{if .ContentLanguage}}<br>HTTP <bdi>{{join .ContentLanguage ", "}}</bdi>{{end}}</td>
<td>{{.Detected}} · {{.Confidence}} · {{.Script}}<br>{{if .Words}}{{.Words}} words{{else}}Word count unavailable{{end}} · {{.Segmentation}}</td>
<td>{{len .Alternates}} alternate declarations<br><strong>{{.Disposition}}</strong> {{join .Reasons ", "}}</td></tr>{{end}}
</tbody></table>`))

func LocaleHTML(a *seo.LocaleAudit) template.HTML {
	if a == nil {
		return ""
	}
	view := *a
	view.Rows = view.Rows[:min(len(view.Rows), 40)]
	var b strings.Builder
	if err := localeTemplate.Execute(&b, view); err != nil {
		return "<p>Locale evidence unavailable</p>"
	}
	return template.HTML(b.String())
}

func LocaleComparisonMarkdown(c *seo.LocaleComparison) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Regional response comparison\n\nRun %d %s → run %d %s\n\n", c.BaseRunID, discoveryCode(c.BaseLanguage), c.TargetRunID, discoveryCode(c.TargetLanguage))
	if c.DiscoveryNote != "" {
		fmt.Fprintln(&b, c.DiscoveryNote+"\n")
	}
	for _, r := range c.Rows {
		fmt.Fprintf(&b, "- %s · %s → %s · %s\n", discoveryCode(r.URL), discoveryCode(r.Before), discoveryCode(r.After), strings.Join(r.Changes, ", "))
	}
	return b.String()
}

// CompareLocales permits a change in requested language only. A profile
// comparison describes served responses, never score or ranking changes.
func CompareLocales(base, target RunSnapshot) (*seo.LocaleComparison, error) {
	if base.Locale == nil || target.Locale == nil || base.Locale.AcceptLanguage == "" || target.Locale.AcceptLanguage == "" || base.Locale.AcceptLanguage == target.Locale.AcceptLanguage {
		return nil, fmt.Errorf("locale comparison requires two distinct observed request language profiles")
	}
	if base.SiteID != target.SiteID || !strings.EqualFold(base.BaseDomain, target.BaseDomain) || base.NormalizationVersion != target.NormalizationVersion {
		return nil, fmt.Errorf("locale comparison requires the same site and URL identity version")
	}
	bc, bok := profile(base.ConfigJSON)
	tc, tok := profile(target.ConfigJSON)
	for _, cfg := range []map[string]any{bc, tc} {
		delete(cfg, "locale_profile")
		delete(cfg, "accept_language")
		if plan, ok := cfg["render"].(map[string]any); ok {
			delete(plan, "locale")
		}
	}
	reason, note := compareProfiles(bc, tc, bok && tok)
	if reason != "" {
		return nil, errors.New(reason)
	}
	diff := &seo.LocaleComparison{DiscoveryNote: note, BaseRunID: base.RunID, TargetRunID: target.RunID, BaseLanguage: base.Locale.AcceptLanguage, TargetLanguage: target.Locale.AcceptLanguage}
	type response struct {
		final    string
		page     PageFact
		loc      seo.LocaleRow
		observed bool
	}
	collect := func(run RunSnapshot) map[string]response {
		rows := map[string]seo.LocaleRow{}
		for _, r := range run.Locale.Rows {
			rows[r.URL] = r
		}
		e := indexRun(run)
		out := map[string]response{}
		for key, a := range e.attempts {
			final := a.FinalURL
			if final == "" {
				final = key
			}
			r, ok := rows[final]
			out[key] = response{final: final, page: e.pages[final], loc: r, observed: ok && e.observedSuccess(key)}
		}
		return out
	}
	before, after := collect(base), collect(target)
	var urls []string
	for u := range before {
		urls = append(urls, u)
	}
	for u := range after {
		if _, ok := before[u]; !ok {
			urls = append(urls, u)
		}
	}
	slices.Sort(urls)
	for _, u := range urls {
		old, current := before[u], after[u]
		r := seo.LocaleChange{URL: u, Before: old.loc.Declared, After: current.loc.Declared, BeforeFinal: old.final, AfterFinal: current.final}
		if !old.observed || !current.observed {
			r.Changes = []string{"unobserved"}
		} else {
			if old.final != current.final {
				r.Changes = append(r.Changes, "destination")
			}
			if !strings.EqualFold(r.Before, r.After) {
				r.Changes = append(r.Changes, "html_language")
			}
			if !slices.Equal(old.loc.ContentLanguage, current.loc.ContentLanguage) {
				r.Changes = append(r.Changes, "content_language")
			}
			if old.loc.Direction != current.loc.Direction {
				r.Changes = append(r.Changes, "direction")
			}
			if old.page.TextHash != current.page.TextHash {
				r.Changes = append(r.Changes, "text")
			}
			if old.page.CanonicalURL != current.page.CanonicalURL {
				r.Changes = append(r.Changes, "canonical")
			}
			if old.page.NoIndex != current.page.NoIndex {
				r.Changes = append(r.Changes, "indexing")
			}
			if len(r.Changes) == 0 {
				r.Changes = []string{"unchanged"}
			}
		}
		diff.Rows = append(diff.Rows, r)
	}
	return diff, nil
}

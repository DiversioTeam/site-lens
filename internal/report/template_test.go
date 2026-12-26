package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/extract"
)

func TestSharedBrokenElement(t *testing.T) {
	const bad = "https://site.test/bad"
	run := sampledRun(1, "https://site.test/a", "https://site.test/b", "https://site.test/c")
	run.Attempts = append(run.Attempts, AttemptFact{URL: bad, StatusCode: new(404)})
	for j, p := range run.Pages {
		html := `<a href="/bad" class="nav item">Menu</a>`
		if j == 2 {
			html = `<a class="item nav" href="/bad">Help</a>`
		}
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(html))
		if err != nil {
			t.Fatal(err)
		}
		run.Pages[j].Accessible = doc.Accessibility
		run.Links = append(run.Links, LinkFact{SourceURL: p.URL, TargetURL: bad, IsInternal: true})
		run.Issues = append(run.Issues, finding(p.URL, "broken_internal_link"))
	}
	g := Build(run, BuildOptions{}).IssueGroups[0]
	if g.TemplatePages != 3 || g.TemplateElement != "a.item.nav" {
		t.Error(g)
	}
}

// One shared element can be a part of the cause or all of it.
func TestSharedLayoutPromise(t *testing.T) {
	build := func(body func(i int) string) PlainFinding {
		run := sampledRun(1, "https://site.test/a", "https://site.test/b", "https://site.test/c")
		for i, p := range run.Pages {
			doc, err := extract.NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(body(i)))
			if err != nil {
				t.Fatal(err)
			}
			run.Pages[i].Accessible = doc.Accessibility
			run.Issues = append(run.Issues, finding(p.URL, "unnamed_button"))
		}
		return plainFindings(Build(run, BuildOptions{}))[0]
	}
	const search = `<button class="search big"></button>`
	if row := build(func(int) string { return search }); !strings.Contains(row.Scope, "The same element on all of them. One change") || !strings.Contains(row.Element, `class="search big"`) {
		t.Error(row.Scope, row.Element)
	}
	row := build(func(i int) string { return fmt.Sprintf(`<button class="own%d"></button>`, i) + search })
	if strings.Contains(row.Scope, "fix them all") || !strings.Contains(row.Scope, "One element repeats on all of them") || !strings.Contains(row.Element, `class="search big"`) {
		t.Error(row.Scope, row.Element)
	}
}

// A broken link without a class is an unknown cause beside the shared one.
func TestSharedLinkPromise(t *testing.T) {
	run := sampledRun(1, "https://site.test/a", "https://site.test/b", "https://site.test/c")
	for _, bad := range []string{"https://site.test/gone", "https://site.test/also-gone"} {
		run.Attempts = append(run.Attempts, AttemptFact{URL: bad, StatusCode: new(404)})
	}
	for i, p := range run.Pages {
		doc, err := extract.NewHTMLExtractor().Extract(t.Context(), p.URL, []byte(`<a class="footer" href="/gone">Old</a><a href="/also-gone">Older</a>`))
		if err != nil {
			t.Fatal(err)
		}
		run.Pages[i].Accessible = doc.Accessibility
		for _, bad := range []string{"https://site.test/gone", "https://site.test/also-gone"} {
			run.Links = append(run.Links, LinkFact{SourceURL: p.URL, TargetURL: bad, IsInternal: true})
		}
		run.Issues = append(run.Issues, finding(p.URL, "broken_internal_link"))
	}
	for _, row := range plainFindings(Build(run, BuildOptions{})) {
		if strings.Contains(row.Scope, "fix them all") {
			t.Error(row.Scope)
		}
	}
}

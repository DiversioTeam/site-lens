package report

import (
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

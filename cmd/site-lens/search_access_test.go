package main

import (
	"encoding/json"
	"fmt"
	"github.com/DiversioTeam/site-lens/internal/report"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestSearchAccess(t *testing.T) {
	t.Chdir(t.TempDir())
	hits := 0
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			hits++
			fmt.Fprint(w, "User-agent: Googlebot\nUser-agent: Bingbot\nDisallow: /\nUser-agent: GPTBot\nUser-agent: OAI-SearchBot\nDisallow: /p\n")
		case "/":
			fmt.Fprint(w, "<html>")
			for i := range 11 {
				fmt.Fprintf(w, "<a href='/p%d'>link</a>", i)
			}
		case "/llms.txt":
			http.NotFound(w, r)
		default:
			fmt.Fprint(w, "<html>Page</html>")
		}
	})
	ordinaryCLI(t, "audit", "https://site.test", "--no-sitemaps", "--delay", "0", "--out", "rep")
	html, _ := os.ReadFile("rep/stakeholder.html")
	raw, _ := os.ReadFile("rep/report.json")
	var d report.ReportData
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if hits != 1 || strings.Count(string(html), "blocked on 11 of 12 pages") < 2 {
		t.Error(hits, "wrong path counts")
	}
	found := false
	for _, g := range d.IssueGroups {
		if g.Code == "search_crawler_blocked" && g.Severity == "error" && strings.Contains(g.Examples[0].Details, "12 of 12") {
			found = true
		}
		if g.Code == "ai_training_crawler_blocked" {
			t.Error("training choice")
		}
	}
	if !found || d.Health.SEO == nil || *d.Health.SEO >= 100 {
		t.Error("missing search penalty")
	}
}

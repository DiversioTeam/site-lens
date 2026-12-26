package main

import (
	"fmt"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"net/http"
	"os"
	"strings"
	"testing"
)

func mustRun(t *testing.T, line string) string {
	t.Helper()
	interruptRun(t)
	out, err := command(t, strings.Fields(line)...)
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", line, err, out)
	}
	return out
}
func mustWrite(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryCountsRobotsRequests(t *testing.T) {
	t.Chdir(t.TempDir())
	requests := 0
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, "User-agent: *\nDisallow: /deny\n")
		case "/":
			html(w, 200, `<a href="/deny1">1</a><a href="/deny2">2</a><a href="/deny3">3</a><a href="/deny4">4</a><a href="/kept">News</a><a href="/last">Visit</a>`)
		default:
			html(w, 200, "<h1>Updates</h1>")
		}
	})
	mustWrite(t, "config.json", `{"crawl":{"max_requests":10,"delay":0,"retries":0}}`)
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Conn().Exec("CREATE TRIGGER refuse BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/last' BEGIN SELECT RAISE(ABORT,'stop here'); END"); err != nil {
		t.Fatal(err)
	}
	interruptRun(t)
	if _, err := command(t, "--config", "config.json", "crawl", "run", "http://127.0.0.1:9011/"); err == nil || !strings.Contains(err.Error(), "stop here") {
		t.Fatalf("expected fixture failure: %v", err)
	}
	pages := func() int {
		_, n, _, err := db.AttemptPageStats(1)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := pages()
	if before != 2 || requests != 10 {
		t.Fatalf("unexpected starting point %d pages %d requests", before, requests)
	}
	if _, err := db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	interruptRun(t)
	_, resumeErr := command(t, "--config", "config.json", "crawl", "resume", "--run", "1")
	if after := pages(); after < before || requests > 10 {
		t.Errorf("resume %v, saved pages %d -> %d, requests %d/10", resumeErr, before, after, requests)
	}
}

func TestRestockNoticeIsNoStock(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, `<script type="application/ld+json">{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","availability":"https://schema.org/InStock"}}</script><main><h1>Kayak</h1><p>Out of stock</p><button>Notify me when this item is back in stock</button></main>`)
	})
	mustWrite(t, "shop.json", `{"version":1,"id":"shop","revision":"1","owner":"Store","effective":"2020-01-01","expires":"2099-01-01","templates":[{"id":"kayak","path":"/","intent":"public","checks":["entity_types","visible_fields"],"evidence":{"entity_types":["Offer"],"visible_fields":["Offer.availability"]}}]}`)
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	out := mustRun(t, "review profile --run 1 --file shop.json --format markdown")
	if !strings.Contains(out, "Offer.availability") {
		t.Fatal("no availability check", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Offer.availability") && strings.Contains(line, "\x60pass\x60") {
			t.Error(line)
		}
	}
}

func TestObservationsImportAgainAfterAForward(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Host == "bay.example" {
			http.Redirect(w, r, "https://www.bay.example/", 301)
			return
		}
		html(w, 200, "<h1>Boats</h1>")
	})
	mustWrite(t, "source.json", `{"version":1,"revision":1,"source":"inspection","property_id":"https://bay.example/","scope":"indexed","type":"index","grain":"page","inspection_url":"https://bay.example/","period_start":"2026-01-10","period_end":"2026-01-10","timezone":"UTC","retrieved_at":"2026-01-11T12:00:00Z","completeness":"complete","rows":[{"page":"https://bay.example/","inspection":{"verdict":"PASS"}}]}`)
	importSet := "analytics import-observations --site bay.example --file source.json"
	mustRun(t, "project init --slug bay-example --url https://bay.example/")
	mustRun(t, importSet)
	out := mustRun(t, "crawl run https://bay.example/ --delay 0")
	if !strings.Contains(out, "www.bay.example") {
		t.Fatal(out)
	}
	mustRun(t, importSet)
}

func TestHalfRepairedCopiesAreNotResolved(t *testing.T) {
	t.Chdir(t.TempDir())
	changed := false
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/a">East</a><a href="/b">West</a>`)
		case "/a", "/b":
			name, one, two := "Kayaks", "", ""
			if changed {
				name += r.URL.Path
				one = ` alt="{{ boat.name }}"`
				if r.URL.Path == "/b" {
					one = ` alt="Red kayak"`
					two = ` alt="{{ pier.name }}"`
				}
			}
			html(w, 200, "<main><h1>"+name+"</h1><p>Learn about the places where our boat tours start and the routes we take on the lake in the summer and the winter.</p></main>"+`<img src="/1.png"`+one+`><img src="/2.png"`+two+`>`)
		default:
			http.NotFound(w, r)
		}
	})
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	changed = true
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	mustRun(t, "report generate --run 2 --compare 1 --out evidence")
	data, err := os.ReadFile("evidence/stakeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	const claim = "Resolved since the last review — “An image lacks a text description.”"
	if strings.Contains(string(data), claim) {
		t.Errorf("Neither copy has two verified descriptions: %s", claim)
	}
}

// Naming one link and removing the other solves the problem.
func TestRemovedLinkLeavesNothingOpen(t *testing.T) {
	t.Chdir(t.TempDir())
	links := `<a href="/a"></a><a href="/b"></a>`
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, "<main><h1>Boats</h1>"+links+"</main>")
		case "/a", "/b":
			html(w, 200, "<h1>Tour "+r.URL.Path+"</h1>")
		default:
			http.NotFound(w, r)
		}
	})
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	links = `<a href="/a">East tour</a>`
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	mustRun(t, "report generate --run 2 --compare 1 --out evidence")
	data, err := os.ReadFile("evidence/stakeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Resolved since the last review") {
		t.Error("the repair is missing")
	}
}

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
	_, resumeErr := command(t, "--config", "config.json", "crawl", "resume", "--run", "1", "--read-again")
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

func tryRun(t *testing.T, line string) (string, error) {
	t.Helper()
	interruptRun(t)
	return command(t, strings.Fields(line)...)
}

func TestResumeKeepsPagesWhenRobotsMoved(t *testing.T) {
	t.Chdir(t.TempDir())
	var hits []string
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/robots.txt":
			http.Redirect(w, r, "/rules.txt", 301)
		case "/rules.txt":
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "User-agent: *\nDisallow: /deny\n")
		case "/":
			html(w, 200, `<a href="/deny0">A</a><a href="/deny1">B</a><a href="/deny2">C</a><a href="/deny3">D</a><a href="/entry">Hours</a><a href="/pending">News</a>`)
		case "/entry", "/pending":
			html(w, 200, "<h1>Opening hours</h1>")
		default:
			http.NotFound(w, r)
		}
	})
	mustWrite(t, "cfg.json", `{"crawl":{"max_requests":20,"delay":0,"retries":0}}`)
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Conn().Exec(`CREATE TRIGGER refuse BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/pending' BEGIN SELECT RAISE(ABORT,'write error'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = tryRun(t, "--config cfg.json crawl run http://127.0.0.1:9011/"); err == nil || !strings.Contains(err.Error(), "write error") {
		t.Fatal("fixture failed", err, hits)
	}
	pages := func() int {
		_, n, _, err := db.AttemptPageStats(1)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	before, used := pages(), len(hits)
	if before != 2 || used != 17 {
		t.Fatal(before, used, hits)
	}
	if _, err = db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	_, err = tryRun(t, "--config cfg.json crawl resume --run 1")
	if after := pages(); after < before || len(hits) > 20 {
		t.Errorf("resume error %v, saved pages %d -> %d, requests %d -> %d (limit 20), replay %v", err, before, after, used, len(hits), hits[used:])
	}
}

func TestStockLabelIsNoAnswer(t *testing.T) {
	for _, details := range []string{"<dl><dt>In stock</dt><dd>No</dd></dl>", "<dl><dt><div>In stock</div></dt><dd>No</dd></dl>", "<table><thead><tr><td></td><th>In stock</th></tr></thead><tbody><tr><th>Kayak</th><td>No</td></tr></tbody></table>", "<table><tr><td>Product</td><td>In stock</td></tr><tr><td>Kayak</td><td>No</td></tr></table>", "<table><tr><th>In stock</th><td>No</td><th>Price</th><td>USD 8.99</td></tr></table>", "<div><div>In stock</div><div>No</div></div>", "<div><div>In stock</div><div>×</div></div>", "<table><tr><th>Spec</th><th>In stock</th></tr><tr><td>Availability</td><td>No</td></tr></table>"} {
		stockLabel(t, details)
	}
}

func stockLabel(t *testing.T, details string) {
	t.Helper()
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, 200, `<script type="application/ld+json">{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","availability":"https://schema.org/InStock"}}</script><main><h1>Kayak</h1>`+details+`</main>`)
	})
	mustWrite(t, "profile.json", `{"version":1,"id":"shop","revision":"1","owner":"Store","effective":"2020-01-01","expires":"2099-01-01","templates":[{"id":"kayak","path":"/","intent":"public","checks":["entity_types","visible_fields"],"evidence":{"entity_types":["Offer"],"visible_fields":["Offer.availability"]}}]}`)
	mustRun(t, "crawl run https://bay.example/ --delay 0")
	out := mustRun(t, "review profile --run 1 --file profile.json --format markdown")
	if !strings.Contains(out, "Offer.availability") {
		t.Fatal("missing check", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Offer.availability") && strings.Contains(line, "`pass`") {
			t.Error("a label with value No confirmed InStock", line)
		}
	}
}

func TestNumbersStayWithTheirOwnSite(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Host == "bay.example" {
			html(w, 200, "<h1>Visit Bay</h1>")
			return
		}
		html(w, 200, "<h1>Our fleet</h1>")
	})
	mustWrite(t, "old.json", `{"source":"gsc","property_id":"https://bay.example/","period_start":"2026-11-01","period_end":"2026-11-30","metrics":{"clicks":88,"impressions":920}}`)
	mustRun(t, "project init --slug bay --url https://bay.example/")
	mustRun(t, "analytics import --site bay.example --file old.json")
	mustRun(t, "crawl run --project bay https://www.bay.example/ --delay 0")
	mustRun(t, "crawl run --project bay https://bay.example/ --delay 0")
	for _, id := range []string{"1", "2"} {
		out := mustRun(t, "report generate --run "+id+" --format markdown")
		if got := strings.Contains(out, "88 clicks"); got != (id == "2") {
			t.Errorf("run %s contains bare-host clicks = %t, report %s", id, got, strings.Split(out, "\n")[0])
		}
	}
}

// A language code triggers the sign-in heuristic. An already saved page
// should survive a pause in the middle of recovery even if its URL is omitted.
func TestResumeKeepsPagesWithSignInNames(t *testing.T) {
	t.Chdir(t.TempDir())
	fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			html(w, 200, `<a href="/catalog">Browse</a>`)
		case "/catalog":
			html(w, 200, `<a href="/products?code=de">Deutsch</a><a href="/more">More</a>`)
		case "/products", "/more":
			html(w, 200, "<h1>Products</h1>")
		default:
			http.NotFound(w, r)
		}
	})
	db, err := storage.Open("run.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Conn().Exec(`CREATE TRIGGER refuse BEFORE INSERT ON url_attempts WHEN NEW.normalized_url LIKE '%/more' BEGIN SELECT RAISE(ABORT,'write error'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = tryRun(t, "crawl run http://127.0.0.1:9011/ --delay 0"); err == nil || !strings.Contains(err.Error(), "write error") {
		t.Fatal("fixture failed", err)
	}
	products := func() int {
		var n int
		err := db.Conn().QueryRow(`SELECT count(*) FROM saved_pages WHERE run_id=1 AND normalized_url LIKE '%/products?%'`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if products() != 1 {
		t.Fatal("fixture did not save the product")
	}
	if _, err = db.Conn().Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	if _, err = tryRun(t, "crawl resume --run 1 --pause-after 1"); err != nil {
		if products() == 0 {
			t.Error("refused resume lost the product")
		}
		return
	}
	mustRun(t, "crawl resume --run 1")
	if products() != 1 {
		t.Error("two successful resumes lost the saved product")
	}
}

// A link that screen readers skip now is no repaired link, wherever it leads
// and even if a named link leads there too.
func TestHiddenLinkIsNoRepair(t *testing.T) {
	const account, footer = `<a href="/account" aria-label="Account"><svg></svg></a>`, `<a href="/cart">View cart</a>`
	for _, target := range []string{"/cart", "/cart#items", "https://social.example/bay", "mailto:boats@bay.example"} {
		for hidden, repaired := range map[string]bool{` aria-hidden="true"`: false, ` style="display:none"`: false, ` aria-label="Cart"`: true} {
			for _, more := range []string{"", footer} {
				t.Chdir(t.TempDir())
				links := `<a href="/account"><svg></svg></a><a href="` + target + `"><svg></svg></a>` + more
				fixtureSite(t, func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/":
						html(w, 200, "<main><h1>Boats</h1>"+links+"</main>")
					case "/account", "/cart":
						html(w, 200, "<h1>Your "+r.URL.Path+"</h1>")
					default:
						http.NotFound(w, r)
					}
				})
				mustRun(t, "crawl run https://bay.example/ --delay 0")
				links = account + `<a href="` + target + `"` + hidden + `><svg></svg></a>` + more
				mustRun(t, "crawl run https://bay.example/ --delay 0")
				mustRun(t, "report generate --run 2 --compare 1 --out evidence")
				data, err := os.ReadFile("evidence/stakeholder.html")
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), "A link has no readable name.”") != repaired {
					t.Error(target, hidden, more != "", "want repaired:", repaired)
				}
			}
		}
	}
}

// Another site can answer at the other form of the address.
func TestImportNeedsTheExactSite(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, "project init --slug bay --url https://www.bay.example/")
	for name, property := range map[string]string{"prefix": "https://bay.example/", "domain": "sc-domain:bay.example", "number": "123456789", "port": "https://www.bay.example:443/"} {
		mustWrite(t, name+".json", `{"source":"gsc","property_id":"`+property+`","period_start":"2026-11-01","period_end":"2026-11-30","metrics":{"clicks":88,"impressions":920}}`)
		if out, err := tryRun(t, "analytics import --site bay.example --file "+name+".json"); err == nil || !strings.Contains(err.Error(), "--site www.bay.example") {
			t.Error(name, out, err)
		}
		mustRun(t, "analytics import --site WWW.bay.example --file "+name+".json")
		mustRun(t, "analytics import --site 1 --file "+name+".json")
	}
	if out, err := tryRun(t, "analytics import-observations --site bay.example --file prefix.json"); err == nil || !strings.Contains(err.Error(), "--site www.bay.example") {
		t.Error(out, err)
	}
	if out := mustRun(t, "analytics summary --site bay.example"); !strings.Contains(out, "88 clicks") {
		t.Error(out)
	}
}

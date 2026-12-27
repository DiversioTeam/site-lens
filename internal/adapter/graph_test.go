package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const graphHome = "https://example.test/"

func graphFixture() report.RunSnapshot {
	r := report.RunSnapshot{State: "completed", RunID: 1, BaseURL: graphHome, ConfigJSON: `{"seed_url":"https://example.test/start"}`, NormalizationVersion: normalize.Version, CompletionReason: "exhausted"}
	for _, path := range []string{"", "a", "b", "c", "finish", "isolated", "off1", "off2"} {
		p := report.PageFact{URL: graphHome + path, StatusCode: 200, ContentType: "text/html", Depth: 0}
		switch path {
		case "a":
			p.CanonicalURL = graphHome + "gone"
		case "b":
			p.CanonicalURL = graphHome + "old"
		case "isolated":
			p.CanonicalURL = graphHome + "a"
		case "off2":
			p.NoIndex = true
		}
		r.Pages = append(r.Pages, p)
	}
	for _, edge := range [][2]string{{"", "b"}, {"", "a"}, {"a", "c"}, {"b", "old"}, {"c", "finish"}, {"finish", "c"}, {"a", "gone"}, {"isolated", "isolated"}, {"off1", "off2"}, {"off2", "off1"}, {"off1", "finish"}} {
		r.Links = append(r.Links, report.LinkFact{SourceURL: graphHome + edge[0], TargetURL: graphHome + edge[1], IsInternal: true, Placement: "body"})
	}
	r.Attempts = []report.AttemptFact{
		{URL: graphHome + "start", FinalURL: graphHome, Redirected: true, StatusCode: new(200)},
		{URL: graphHome + "gone", FinalURL: graphHome + "c", Redirected: true, StatusCode: new(404)},
		{URL: graphHome + "old", FinalURL: graphHome + "c", Redirected: true, StatusCode: new(200)},
	}
	r.Discovery = &seo.Discovery{Version: 1, Memberships: []seo.Membership{{URL: graphHome + "isolated"}}, Inventory: []seo.RouteIntent{{URL: graphHome + "finish", Family: "signup"}}}
	return r
}

func TestGraphDirectedNavigationAndDisclosure(t *testing.T) {
	r := graphFixture()
	a, err := AuditGraph(nil, 1, r)
	if err != nil {
		t.Fatal(err)
	}
	if a.Root != graphHome || a.Pages != 8 || a.Reachable != 5 || a.Unreachable != 3 || a.Bottlenecks != 1 || a.Edges != 9 || a.Incomplete || len(a.Clusters) != 2 || a.AnchorCoverage != "deduplicated" {
		t.Fatalf("audit %+v", a)
	}
	rows := map[string]seo.GraphPage{}
	for _, row := range a.Rows {
		rows[strings.TrimPrefix(row.URL, graphHome)] = row
	}
	if c := rows["c"]; c.Inbound != 3 || c.RequiredBy != 1 || *c.Distance != 2 || c.Predecessor.Source != graphHome+"a" {
		t.Fatalf("c %+v", c)
	}
	if f := rows["finish"]; f.Family != "signup" || f.Inbound != 2 || *f.Distance != 3 || !f.Inventory {
		t.Fatalf("finish %+v", f)
	}
	if rows["a"].CanonicalState != "broken" || rows["a"].Broken != 1 || rows["b"].CanonicalState != "redirect" {
		t.Fatal("canonical or HTTP history ignored")
	}
	if p := rows["isolated"]; p.Distance != nil || p.Inbound != 0 || p.State != "no_observed_inbound" || !p.Manifest || p.CanonicalState != "other_page" {
		t.Fatalf("membership became a link: %+v", p)
	}
	if rows["off1"].Cluster != rows["off2"].Cluster || rows["off1"].Cluster == rows["isolated"].Cluster || !rows["off2"].NoIndex {
		t.Fatal("lost disconnected component or noindex flag")
	}
	slices.Reverse(r.Pages)
	slices.Reverse(r.Links)
	again, err := AuditGraph(nil, 1, r)
	if err != nil || !reflect.DeepEqual(a, again) {
		t.Fatalf("unstable graph, %v", err)
	}
	path, err := report.GraphPath(a, graphHome+"old")
	if err != nil || *path.Distance != 2 || path.Destination != graphHome+"c" || len(path.Steps) != 2 {
		t.Fatalf("alias query: %+v, %v", path, err)
	}
}

func TestGraphCannotConfirmOrphans(t *testing.T) {
	for _, reason := range []string{"partial", "paused", "budget", "depth", "query_family_limit", "calendar_limit", "template_limit", "blocked", "unseen", "legacy", "unobserved_seed"} {
		t.Run(reason, func(t *testing.T) {
			r := graphFixture()
			switch reason {
			case "partial":
				r.Discovery.Partial = true
			case "paused":
				r.State = "paused"
			case "budget":
				r.CompletionReason = "budget"
			case "unseen":
				r.Links = append(r.Links, report.LinkFact{SourceURL: graphHome, TargetURL: graphHome + "missing", IsInternal: true})
			case "legacy":
				r.NormalizationVersion = "url-v1"
			case "unobserved_seed":
				r.ConfigJSON = "{}"
			default:
				r.Dispositions = map[string]string{graphHome + "excluded": reason}
			}
			a, err := AuditGraph(nil, 1, r)
			if err != nil || !a.Incomplete || len(a.Limitations) == 0 {
				t.Fatalf("insufficient coverage %+v, %v", a, err)
			}
			for _, row := range a.Rows {
				if row.Distance == nil && row.State != "no_path_observed" && row.State != "seed_unobserved" {
					t.Fatalf("overstated discovery: %+v", row)
				}
			}
			if reason == "unobserved_seed" && (a.Root != "" || a.Reachable != 0 || len(a.Clusters) != 0) {
				t.Fatal("invented seed")
			}
		})
	}
}

// Compare the directed dominator implementation against removal of each
// potential intermediary in every four-vertex digraph, including cycles,
// bypasses, disconnected components and different-length routes.
func TestGraphDominatorsAllSmallGraphs(t *testing.T) {
	const n = 4
	for mask := 0; mask < 1<<(n*(n-1)); mask++ {
		out, in := make([][]int, n), make([][]int, n)
		k := 0
		for i := range n {
			for j := range n {
				if i == j {
					continue
				}
				if mask&(1<<k) != 0 {
					out[i] = append(out[i], j)
					in[j] = append(in[j], i)
				}
				k++
			}
		}
		walk := func(skip int) [n]bool {
			var visited [n]bool
			q := []int{0}
			for len(q) > 0 {
				v := q[0]
				q = q[1:]
				if visited[v] || skip == v {
					continue
				}
				visited[v] = true
				q = append(q, out[v]...)
			}
			return visited
		}
		full := walk(-1)
		got := graphDominated(0, out, in)
		for i := range n {
			expected := 0
			for j, ok := range walk(i) {
				if j != i && full[j] && !ok {
					expected++
				}
			}
			if got[i] != expected {
				t.Fatalf("out=%v, removing %d lost %d, expected %d", out, i, got[i], expected)
			}
		}
	}
}

func TestGraphReadsRepeatedAnchorsAfterServerStops(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/robots.txt":
			http.NotFound(w, r)
		case "/":
			fmt.Fprint(w, `<nav><a href="/go">Plans</a><a href="/go">Read plans</a></nav><a href="/go">Body</a><footer><a href="/go">Below</a></footer>`)
		case "/go":
			http.Redirect(w, r, "/signup", 302)
		case "/signup":
			fmt.Fprint(w, "<h1>Contact</h1>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	db, err := storage.OpenTemp()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	proj, err := db.CreateProject("graph-test", "Graph", "")
	if err != nil {
		t.Fatal(err)
	}
	site, err := db.CreateSite(proj.ID, server.URL, server.Listener.Addr().String(), "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := seo.RuntimeConfig{SeedURL: server.URL + "/", MaxURLs: 2, MaxDepth: 1, RespectRobots: true, FollowRedirects: true, NormalizationVersion: normalize.Version}
	config, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	run, err := db.CreateRun(site.ID, string(config))
	if err != nil {
		t.Fatal(err)
	}
	s := crawl.NewScheduler(cfg, nil)
	if err = s.AddSeed(cfg.SeedURL, 0); err != nil {
		t.Fatal(err)
	}
	o := crawl.NewOrchestrator(crawl.OrchestratorConfig{Config: cfg, Scheduler: s, Fetcher: crawl.NewFetcher(crawl.DefaultFetcherConfig()), Extractor: extract.NewHTMLExtractor(), Store: NewCrawlStore(db)})
	if _, err = o.Run(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	server.Close()
	snap, err := LoadRunSnapshot(db, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Links) != 3 {
		t.Fatalf("expected three distinct placements: %+v", snap.Links)
	}
	read := func() *seo.GraphAudit {
		a, err := AuditGraph(db, run.ID, snap)
		if err != nil || a == nil || len(a.Rows) != 2 {
			t.Fatalf("graph %+v, %v", a, err)
		}
		return a
	}
	a := read()
	dest := a.Rows[1]
	if a.Edges != 1 || a.AnchorCoverage != "occurrences" || dest.Anchors != 4 || dest.Inbound != 1 || *dest.Distance != 1 || len(dest.Examples) != 4 || dest.Examples[1].Position != 2 || dest.Examples[1].Text != "Read plans" || dest.Examples[1].Placement != "navigation" || dest.Examples[3].Placement != "footer" {
		t.Fatalf("inbound %+v", dest)
	}
	p, err := report.GraphPath(a, server.URL+"/signup")
	if err != nil || p.Steps[0].Target != server.URL+"/go" || p.Steps[0].Position != 1 || !strings.Contains(report.GraphPathMarkdown(p), "redirects to") {
		t.Fatalf("path %+v, %v", p, err)
	}
	if _, err := db.Conn().Exec("DROP TABLE link_occurrences"); err != nil {
		t.Fatal(err)
	}
	a = read()
	if a.AnchorCoverage != "deduplicated" || a.Rows[1].Anchors != 3 || a.Rows[1].Examples[0].Position != 0 || a.Rows[1].Inbound != 1 {
		t.Fatal("invented old occurrences or lost navigation")
	}
}

// Benchmark only navigation analysis using saved facts. Exclude SQLite,
// network and synthetic input generation from memory and timing totals.
func BenchmarkGraphSavedDocuments(b *testing.B) {
	for _, n := range []int{1000, 10000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r := report.RunSnapshot{State: "completed", RunID: 1, ConfigJSON: `{"seed_url":"https://example.test/0"}`, NormalizationVersion: normalize.Version, CompletionReason: "exhausted"}
			r.Pages = make([]report.PageFact, n)
			for i := range n {
				r.Pages[i] = report.PageFact{URL: fmt.Sprintf("%s%d", graphHome, i), ContentType: "text/html", StatusCode: 200}
			}
			// Include a long chain, bypasses and cycles, giving three
			// deterministic outgoing links per saved page.
			r.Links = make([]report.LinkFact, 0, 3*n)
			for i := range n {
				for _, j := range []int{(i + 1) % n, (i + 17) % n, (i + n - 3) % n} {
					r.Links = append(r.Links, report.LinkFact{SourceURL: r.Pages[i].URL, TargetURL: r.Pages[j].URL, IsInternal: true, Placement: "body"})
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				a, err := AuditGraph(nil, 1, r)
				if err != nil || a.Reachable != n || a.Edges != 3*n || a.Bottlenecks != 0 {
					b.Fatalf("unexpected audit %v", err)
				}
			}
		})
	}
}

func TestGraphClusterMinimumEntries(t *testing.T) {
	r := graphFixture()
	// off1 and off2 form a source cycle. A second source links to the
	// same sink. There is one weak component but two separate entries.
	r.Links = append(r.Links,
		report.LinkFact{SourceURL: graphHome + "off2", TargetURL: graphHome + "isolated", IsInternal: true},
		report.LinkFact{SourceURL: graphHome + "other", TargetURL: graphHome + "isolated", IsInternal: true},
	)
	r.Pages = append(r.Pages, report.PageFact{URL: graphHome + "other", StatusCode: 200, ContentType: "text/html"})
	check := func() *seo.GraphAudit {
		a, err := AuditGraph(nil, 1, r)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := check()
	want := []string{graphHome + "off1", graphHome + "other"}
	if len(a.Clusters) != 1 || a.Clusters[0].Pages != 4 || a.MinimumLinks != 2 || !slices.Equal(a.Clusters[0].EntryURLs, want) {
		t.Fatalf("wrong source components %+v", a.Clusters)
	}
	for _, out := range []string{report.GraphMarkdown(a), string(report.GraphHTML(a))} {
		if !strings.Contains(out, "Minimum extra links in the full observed graph · 2") || !strings.Contains(out, want[0]) {
			t.Fatal("missing graph entry evidence")
		}
	}
	slices.Reverse(r.Links)
	if !reflect.DeepEqual(a, check()) {
		t.Fatal("unstable source representatives")
	}
	r.ConfigJSON = "{}"
	unknown := check()
	if unknown.MinimumLinks != 0 || len(unknown.Clusters) != 0 || strings.Contains(report.GraphMarkdown(unknown), "Minimum extra links") || strings.Contains(string(report.GraphHTML(unknown)), "Minimum extra links") {
		t.Fatal("invented entry requirement without a seed")
	}
	r.ConfigJSON = `{"seed_url":"https://example.test/start"}`
	for i, target := range want {
		r.Links = append(r.Links, report.LinkFact{SourceURL: graphHome, TargetURL: target, IsInternal: true})
		if got := check(); got.MinimumLinks != len(want)-i-1 {
			t.Fatalf("added %s, minimum %d", target, got.MinimumLinks)
		}
	}
}

// Verify the strong-component result against an independent enumeration
// of entry subsets for all disconnected directed four-vertex graphs.
func TestGraphEntriesAllSmallGraphs(t *testing.T) {
	const n = 4
	for mask := 0; mask < (1 << (n * (n - 1))); mask++ {
		g := graphBuilder{out: make([][]int, n), in: make([][]int, n), audit: &seo.GraphAudit{Rows: make([]seo.GraphPage, n), Clusters: []seo.GraphCluster{{ID: 1}}, Unreachable: n}}
		k := 0
		for i := range n {
			g.audit.Rows[i] = seo.GraphPage{URL: fmt.Sprint(i), Cluster: 1}
			for j := range n {
				if i == j {
					continue
				}
				if mask&(1<<k) != 0 {
					g.out[i] = append(g.out[i], j)
					g.in[j] = append(g.in[j], i)
				}
				k++
			}
		}
		g.clusterEntries()
		best := n
		covers := func(entries int) bool {
			for range n {
				for i := range n {
					if entries&(1<<i) != 0 {
						for _, j := range g.out[i] {
							entries |= 1 << j
						}
					}
				}
			}
			return entries == 1<<n-1
		}
		for subset := 1; subset < 1<<n; subset++ {
			count := 0
			for i := range n {
				if subset&(1<<i) != 0 {
					count++
				}
			}
			if count < best && covers(subset) {
				best = count
			}
		}
		entries := 0
		for _, u := range g.audit.Clusters[0].EntryURLs {
			entries |= 1 << (u[0] - '0')
		}
		if g.audit.MinimumLinks != best || !covers(entries) {
			t.Fatalf("edges %+v, got %d from %+v, expected %d", g.out, g.audit.MinimumLinks, g.audit.Clusters, best)
		}
	}
}

func TestRateLimitedCoverage(t *testing.T) {
	s := graphFixture()
	s.Dispositions = map[string]string{graphHome + "gone": "rate_limited"}
	s.Attempts[1].StatusCode = new(429)
	audit, err := AuditGraph(nil, 1, s)
	if err != nil || !slices.Contains(audit.Limitations, "incomplete_internal_coverage") || !incompleteProfileEvidence("rate_limited") {
		t.Fatal(err, audit.Limitations)
	}
}

// A start page that forwards by HTML is a step on the way, not a document.
func TestGraphFollowsHTMLRefresh(t *testing.T) {
	r := graphFixture()
	for i := range r.Attempts {
		if r.Attempts[i].URL == graphHome+"start" {
			r.Attempts[i] = report.AttemptFact{URL: graphHome + "start", StatusCode: new(200), ContentType: "text/html"}
		}
	}
	plain, err := AuditGraph(nil, 1, graphFixture())
	if err != nil {
		t.Fatal(err)
	}
	r.Pages = append(r.Pages, report.PageFact{URL: graphHome + "start", StatusCode: 200, ContentType: "text/html", RefreshURL: graphHome})
	a, err := AuditGraph(nil, 1, r)
	if err != nil || a.Root != graphHome || a.Pages != plain.Pages || a.Reachable != plain.Reachable || a.Edges != plain.Edges {
		t.Fatalf("%v %+v", err, a)
	}
}

// The start redirects to a page that forwards by HTML to the home page.
func TestGraphFollowsMixedForwarding(t *testing.T) {
	r := graphFixture()
	for i := range r.Attempts {
		if r.Attempts[i].URL == graphHome+"start" {
			r.Attempts[i].FinalURL = graphHome + "bridge"
		}
	}
	r.Attempts = append(r.Attempts, report.AttemptFact{URL: graphHome + "bridge", StatusCode: new(200), ContentType: "text/html"})
	r.Pages = append(r.Pages, report.PageFact{URL: graphHome + "bridge", StatusCode: 200, ContentType: "text/html", RefreshURL: "https://EXAMPLE.test:443"})
	plain, _ := AuditGraph(nil, 1, graphFixture())
	a, err := AuditGraph(nil, 1, r)
	if err != nil || a.Root != graphHome || a.Pages != plain.Pages || a.Reachable != plain.Reachable || a.Incomplete != plain.Incomplete {
		t.Fatalf("%v %+v", err, a)
	}
}

// A crawl that starts at HTTP can hold a page at both addresses. A link of an
// HTTPS page leads to the HTTPS one, whatever the order of the links.
func TestGraphOldLinksWithBothSchemes(t *testing.T) {
	const plain, secure = "http://example.test/", "https://example.test/"
	link := func(from, to string) report.LinkFact {
		return report.LinkFact{SourceURL: from, TargetURL: to, IsInternal: from[:5] == to[:5], Placement: "body"}
	}
	links := []report.LinkFact{link(plain, plain+"back"), link(plain, plain+"page"), link(plain, secure+"guide"), link(secure+"guide", plain+"page"), link(secure+"guide", plain+"back")}
	links[2].IsInternal = true
	for range 2 {
		slices.Reverse(links)
		for _, external := range []bool{false, true} {
			snap := report.RunSnapshot{State: "completed", RunID: 1, BaseURL: plain, NormalizationVersion: normalize.Version, CompletionReason: "exhausted", Links: slices.Clone(links),
				ConfigJSON: fmt.Sprintf(`{"seed_url":%q,"crawl_external":%t}`, plain, external), Attempts: []report.AttemptFact{{URL: plain + "back", StatusCode: new(404)}}}
			for i := range snap.Links {
				snap.Links[i].AsWritten = external
			}
			for _, u := range []string{plain, plain + "page", secure + "page", secure + "back", secure + "guide"} {
				snap.Pages = append(snap.Pages, report.PageFact{URL: u, StatusCode: 200, ContentType: "text/html"})
			}
			a, err := AuditGraph(nil, 1, snap)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range a.Rows {
				want := map[string]int{plain + "page": 1, secure + "guide": 1, secure + "page": 1, secure + "back": 1}[row.URL]
				if external && strings.HasPrefix(row.URL, secure) && row.URL != secure+"guide" {
					want = 0
				}
				if row.Inbound != want || row.URL == plain && row.Broken != 1 {
					t.Errorf("external %t, %s: %d inbound, %d broken", external, row.URL, row.Inbound, row.Broken)
				}
				if _, err := report.GraphPath(a, row.URL); err != nil {
					t.Errorf("%s: %v", row.URL, err)
				}
			}
		}
	}
}

package extract

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestIndexingCapturesDeclarationsAndExclusionRanges(t *testing.T) {
	doc := `<html><head><base href="https://example.com/articles/">
	<link rel="canonical" href="javascript:alert(1)">
	<link rel="canonical" href="../guide?token=secret">
	<link rel="canonical" href="">
	<link rel="canonical" href="/unrelated" hreflang="en">
	</head><body>Read café <section data-nosnippet="false">Do <span data-nosnippet>not</span> excerpt</section>
	<script data-nosnippet>hidden()</script><p>More text</p><link rel="canonical" href="/late"></body></html>`
	x, err := NewHTMLExtractor().Extract(context.Background(), "https://example.com/", []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	cs := x.Indexing.Canonicals
	if len(cs) != 5 || cs[0].Error != "invalid_target" || cs[1].Error != "" || cs[2].Error != "empty_target" || cs[3].Error != "alternate_attributes" || cs[4].Error != "outside_head" {
		t.Fatalf("canonical declarations = %+v", cs)
	}
	if !strings.HasPrefix(x.CanonicalURL, "https://example.com/guide?token=redacted-") || strings.Contains(cs[1].Raw+cs[1].URL, "secret") {
		t.Fatalf("unredacted target or incorrect base resolution: %+v", cs[1])
	}
	if x.MainText != "Read café Do not excerpt More text" || len(x.Indexing.Exclusions) != 2 {
		t.Fatalf("text=%q, ranges=%+v", x.MainText, x.Indexing.Exclusions)
	}
	for i, want := range []string{"Do not excerpt", "not"} {
		r := x.Indexing.Exclusions[i]
		if got := x.MainText[r.Start:r.End]; got != want || r.Ordinal != i+1 {
			t.Fatalf("exclusion %d text = %q, evidence = %+v", i, got, r)
		}
	}
	short, err := (&HTMLExtractor{MainTextLimit: 5}).Extract(context.Background(), "https://example.com/", []byte(doc))
	if err != nil || !short.MainTextTruncated || !slices.Equal(short.Indexing.Exclusions, x.Indexing.Exclusions) {
		t.Fatalf("truncation changed extraction offsets: %+v, %v", short.Indexing, err)
	}
}

func TestHTTPCanonicals(t *testing.T) {
	values := []string{
		`<../report,a>; title="a,b"; rel="canonical alternate", <https://example.com/other>; rel="next"`,
		`<https://example.com/report,a>; rel=CANONICAL`,
		`<>; rel=canonical, <javascript:test>;rel="canonical", bad; rel=canonical`,
		`<https://example.com/private>; anchor="https://other.example.org/"; rel=canonical`,
	}
	cs := HTTPCanonicals("https://example.com/archive/p.pdf", values)
	if len(cs) != 6 || cs[0].URL != "https://example.com/report,a" || cs[1].URL != cs[0].URL ||
		cs[2].Error != "empty_target" || cs[3].Error != "invalid_target" || cs[4].Error != "invalid_link" || cs[5].Error != "alternate_context" {
		t.Fatalf("unexpected declarations: %+v", cs)
	}
	if got, conflict := UniqueCanonical(cs); got != cs[0].URL || conflict {
		t.Fatalf("equivalent targets = %q, %v", got, conflict)
	}
	cs = append(cs, seo.CanonicalDeclaration{Source: "html", URL: "https://example.com/different"})
	if got, conflict := UniqueCanonical(cs); got != "" || !conflict {
		t.Fatalf("conflicting targets = %q, %v", got, conflict)
	}
	p := completeIssuePage(1, "https://example.com/", "Complete title", "A complete page with valid content.")
	p.Canonicals = cs
	if got := NewIssueRuleEngine().AnalyzePages([]IssuePage{p}); !slices.Equal(issueCodes(got), []string{IssueCodeCanonicalConflict}) {
		t.Fatalf("canonical conflicts must yield just one finding: %+v", got)
	}
}

func TestResolveNamedIndexingAndPreview(t *testing.T) {
	d := seo.IndexingDecision{
		Crawl: "fetched", AsOf: "2026-12-11 12:00:00",
		Directives: DirectiveSources("", []seo.MetaTag{
			{Name: "robots", Content: "index, max-snippet: 80"},
			{Name: "GoogleBot", Content: "all, max-snippet: 20"},
			{Name: "GoogleBot-News", Content: "none"},
			{Name: "BingBot", Content: "index, max-snippet:10, ai-training:allow"},
			{Name: "description", Content: "unrelated nosnippet"},
		}, []string{
			"max-snippet:-1",
			"GOOGLEBOT: max-snippet:50",
			"Bingbot: noarchive, nocache, noindex, ai-training:disallow, ai-grounding:disallowextended, nosnippet",
			"newbot: noindex, nosnippet",
		}),
	}
	ResolveIndexing(&d, true)
	if d.AsOf != "2026-12-11T12:00:00Z" || d.Index != "unrestricted" || d.Preview != "limited" || d.MaxSnippet == nil || *d.MaxSnippet != 80 {
		t.Fatalf("generic controls = %+v", d)
	}
	if len(d.Products) != 3 {
		t.Fatal(d.Products)
	}
	google, news, bing := d.Products[0], d.Products[1], d.Products[2]
	if google.Product != "googlebot" || google.Index != "unrestricted" || google.MaxSnippet == nil || *google.MaxSnippet != 20 || news.Index != "restricted" {
		t.Fatalf("google = %+v, news = %+v", google, news)
	}
	if bing.Product != "bingbot" || bing.Index != "restricted" || bing.Preview != "restricted" || !bing.NoCache || !bing.NoArchive || bing.AITraining != "disallow" || bing.AIGrounding != "disallowextended" {
		t.Fatalf("bing = %+v", bing)
	}
	if d.Directives[0].Source != "meta" || d.Directives[0].Position != 1 || d.Directives[len(d.Directives)-1].Position != 4 {
		t.Fatalf("missing source references: %+v", d.Directives)
	}
}

func TestExpiryUsesRunTimeAndNormalizesZone(t *testing.T) {
	for _, tt := range []struct{ asOf, want string }{
		{"2026-12-11T22:59:59Z", "unrestricted"},
		{"2026-12-11 23:00:00", "restricted"},
		{"2026-12-12", "restricted"},
		{"unknown", "unknown"},
	} {
		d := seo.IndexingDecision{AsOf: tt.asOf, Crawl: "fetched", Directives: DirectiveSources("", nil, []string{
			"googlebot: unavailable_after: 2026-12-15",
			"googlebot: unavailable_after: 11 Dec 2026 15:00:00 PST",
			"unavailable_after: invalid, max-snippet:bad",
		})}
		ResolveIndexing(&d, true)
		if d.Index != "unrestricted" || d.Products[0].Index != tt.want || d.Products[0].ExpiresAt != "2026-12-11T23:00:00Z" || d.Products[2].Index != "unrestricted" {
			t.Errorf("as of %s, got %+v", tt.asOf, d)
		}
		if len(d.Directives) != 4 || d.Directives[2].Error != "invalid_date" || d.Directives[3].Error != "invalid_limit" {
			t.Fatalf("missing parse errors: %+v", d.Directives)
		}
	}
	d := seo.IndexingDecision{AsOf: "2026-12-11T00:00:00Z", Crawl: "fetched",
		Directives: DirectiveSources("", nil, []string{"unavailable_after: Fri, 11 Dec 2026 00:00:00 GMT, nofollow"})}
	ResolveIndexing(&d, true)
	if d.Index != "restricted" || d.Products[0].Index != "restricted" || d.Products[2].Index != "unrestricted" {
		t.Fatal(d)
	}
}

func TestSectionOnlyAndBlockedDecisions(t *testing.T) {
	d := seo.IndexingDecision{Crawl: "fetched", Exclusions: []seo.PassageExclusion{{Element: "section", End: 9}}}
	ResolveIndexing(&d, true)
	if d.Index != "unrestricted" || d.Preview != "partial" || d.Products[0].Preview != "partial" || d.Products[2].Preview != "partial" {
		t.Fatal(d)
	}
	d.Exclusions[0].Element = "aside"
	ResolveIndexing(&d, true)
	if d.Products[0].Preview != "unrestricted" || d.Products[2].Preview != "partial" {
		t.Fatal(d.Products)
	}
	d.Crawl = "blocked"
	ResolveIndexing(&d, true)
	if d.Index != "unknown" || d.Preview != "unknown" || d.Products[0].Index != "unknown" || d.Products[2].Preview != "unknown" {
		t.Fatal(d)
	}
}

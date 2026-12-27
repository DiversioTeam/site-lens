package extract

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func entityFixture(t *testing.T, blocks []string, body string, profiles ...seo.EntityProfile) seo.EntityPage {
	t.Helper()
	page := "https://example.org/plans/"
	doc := `<html lang="en"><head>`
	for _, block := range blocks {
		doc += `<script type="application/ld+json">` + block + `</script>`
	}
	doc += "</head><body><main>" + body + "</main></body></html>"
	raw, err := NewHTMLExtractor().Extract(context.Background(), page, []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return AuditEntityPage(page, "en", raw.Indexing.Markup, raw.JSONLD, raw.Passages, profiles)
}

func entityFinding(p seo.EntityPage, code, key string) *seo.EntityFinding {
	for i, f := range p.Findings {
		if f.Code == code && (key == "" || f.Field == key) {
			return &p.Findings[i]
		}
	}
	return nil
}

func TestEntityGraphAndMultiAuthor(t *testing.T) {
	blocks := []string{"{}", "{bad", `{"@context":{"@vocab":"https://schema.org/","s":"https://schema.org/","titleAlias":"s:headline"},"@graph":[
		{"@id":"#post","@type":["Article","BlogPosting"],"titleAlias":"Team report","author":[{"@id":"#first"},{"@id":"#second"}],"datePublished":"2026-01-02"},
		{"@type":"s:Person","@id":"#first","name":"Robin"},
		{"@type":"Person","@id":"#second","name":"Alex"}
	]}`, `[{"@context":"https://schema.org","@id":"#post","@type":"Article","identifier":"R-17"}]`}
	body := `<h1>Team report</h1><p>Robin and Alex</p><p>Published 2026-01-02</p><p>R-17</p>`
	owner := seo.EntityProfile{Type: "article", Prefix: "/plans", Required: []string{"headline", "author.name", "datePublished", "identifier"}}
	p := entityFixture(t, blocks, body, owner)
	if len(p.Blocks) != 4 || p.Blocks[0].Status != "untyped" || p.Blocks[1].Status != "malformed" || p.Blocks[2].Status != "typed" || p.Blocks[1].SHA256 == "" {
		t.Fatalf("blocks = %+v", p.Blocks)
	}
	if len(p.Nodes) != 3 || len(p.Nodes[0].Types) != 2 || len(p.Nodes[0].References) != 2 || !slices.Equal(p.Nodes[0].Profiles, []string{"article"}) {
		t.Fatalf("nodes = %+v", p.Nodes)
	}
	for _, r := range p.Nodes[0].References {
		if r.Target == "" || r.Property != "author" {
			t.Fatalf("unresolved author %+v", r)
		}
	}
	for _, n := range p.Nodes {
		for _, field := range n.Fields {
			if field.State != "matched" || field.Visible == nil || field.Visible.Hash == "" {
				t.Fatalf("field = %+v", field)
			}
		}
	}
	if len(p.Checks) != 2 || p.Checks[0].State != "fields_observed" || p.Checks[1].Layer != "owner" || p.Checks[1].State != "fields_observed" || len(p.Findings) != 1 || p.Findings[0].Code != "malformed_jsonld" {
		t.Fatalf("checks = %+v findings = %+v", p.Checks, p.Findings)
	}
	if !reflect.DeepEqual(p, entityFixture(t, blocks, body, owner)) {
		t.Fatal("same evidence produced different graph")
	}
}

func TestOfferEvidenceUsesMatchingUnitsAndVisiblePassages(t *testing.T) {
	raw := `{"@context":"https://schema.org","@graph":[
		{"@type":"Product","name":"Basic","offers":{"@id":"#basic"}},
		{"@type":"Offer","@id":"#basic","availability":"https://schema.org/InStock","priceSpecification":{"@id":"#monthly"}},
		{"@id":"#monthly","@type":"UnitPriceSpecification","price":"8.00","priceCurrency":"CAD","unitText":"per month"}]}`
	for _, tc := range []struct{ name, body, code, field string }{
		{"monthly", "Basic CAD 8 monthly in stock", "", ""},
		{"price mismatch", "Basic CAD 18 monthly in stock", "visible_conflict", "price"},
		{"currency mismatch", "Basic USD 8 monthly in stock", "visible_conflict", "priceCurrency"},
		{"availability", "Basic CAD 8 monthly out of stock", "visible_conflict", "availability"},
		{"different period", "Basic CAD 96 per year in stock", "unverified_field", "price"},
		{"unit mismatch", "Basic CAD 8 per year in stock", "visible_conflict", "unitText"},
		{"different subject", "Advanced CAD 18 monthly in stock", "unverified_field", "price"},
		{"qualifier", "Basic starting at CAD 8 monthly in stock", "price_qualifier", "price"},
		{"hidden", "Basic in stock <span hidden>Basic CAD 8 monthly</span>", "unverified_field", "price"},
		{"excluded", "Basic in stock <span data-nosnippet>Basic CAD 8 monthly</span>", "unverified_field", "price"},
		{"split decimal", "Basic CAD 8<b>.00</b> monthly in stock", "", ""},
		{"number in two boxes", "Basic CAD 8 <b>.99</b> monthly in stock", "unverified_field", "price"},
		{"hidden by a style", "Basic in stock <span style=display:none>Basic CAD 18 monthly</span>", "unverified_field", "price"},
		{"hidden by a rule", "<style>.off{display:none}</style>Basic in stock <span class=off>Basic CAD 18 monthly</span>", "unverified_field", "price"},
		{"denied", "Basic CAD 8 monthly is not in stock", "unverified_field", "availability"},
		{"not a denial", "Basic T-shirt CAD 8 monthly in stock", "", ""},
		{"a denial", "Basic CAD 8 monthly isn't in stock", "unverified_field", "availability"},
		{"denied later", "Basic CAD 8 monthly blue in stock, red not in stock", "unverified_field", "availability"},
		{"on a condition", "Basic CAD 8 monthly, order when in stock", "unverified_field", "availability"},
		{"two states", "Basic CAD 8 monthly in stock, blue sold out", "unverified_field", "availability"},
		{"in the next sentence", "Basic was never popular. Basic CAD 8 monthly out of stock", "visible_conflict", "availability"},
		{"whole price and a count", "Basic monthly CAD 18.00 2 left, in stock", "unverified_field", "price"},
		{"no stock", "Basic CAD 8 monthly. In stock: 0", "unverified_field", "availability"},
		{"none left", "Basic CAD 8 monthly, 0 in stock", "unverified_field", "availability"},
		{"stock to come", "Basic CAD 8 monthly, back in stock soon", "unverified_field", "availability"},
		{"back", "Basic CAD 8 monthly. Back in stock", "", ""},
		{"back later", "Basic CAD 8 monthly. Back in stock in May", "unverified_field", "availability"},
		{"a promise", "Basic CAD 8 monthly. Will be in stock on Monday", "unverified_field", "availability"},
		{"no minimum", "Basic CAD 8 monthly. In stock, no minimum order", "", ""},
		{"a question", "Basic CAD 8 monthly. In stock? No.", "unverified_field", "availability"},
		{"an answer elsewhere", "Basic CAD 8 monthly in stock?</p><p>No, sold last week.", "unverified_field", "availability"},
		{"a help link", "Basic CAD 8 monthly <span>In stock</span> <a href=/faq>Need help?</a>", "", ""},
		{"a help link, sold out", "Basic CAD 8 monthly Sold out Which size do I need?", "visible_conflict", "availability"},
		{"a short question", "Basic CAD 8 monthly: in stock\nQuestions?", "", ""},
		{"a question behind a comma", "Basic CAD 8 monthly, in stock, need help?", "", ""},
		{"an answer with more", "Basic CAD 8 monthly. In stock: no, check again in May.", "unverified_field", "availability"},
		{"no longer", "Basic CAD 8 monthly. In stock: no longer available.", "unverified_field", "availability"},
		{"a question in quotes", "Basic CAD 8 monthly. &quot;In stock?&quot; No, closed for winter.", "unverified_field", "availability"},
		{"asked for today", "Basic CAD 8 monthly. In stock today? Ask us.", "unverified_field", "availability"},
		{"no minimum", "Basic CAD 8 monthly, in stock, no minimum order", "", ""},
		{"a notice for later", "Basic CAD 8 monthly. Notify me when this item is back in stock", "unverified_field", "availability"},
		{"alerts", "Basic CAD 8 monthly. Get back in stock alerts", "unverified_field", "availability"},
		{"a day", "Basic CAD 8 monthly. Back in stock Monday", "unverified_field", "availability"},
		{"a long question", "Basic CAD 8 monthly.</p><p>Is Basic in stock in the shop at the harbour?", "unverified_field", "availability"},
		{"an empty cart or a count", "Basic CAD 8 monthly in stock</p><div>0</div><p>", "unverified_field", "availability"},
		{"a hidden answer", "Basic CAD 8 monthly in stock</p><p hidden>No</p><p>", "", ""},
		{"an answer behind a hidden part", "Basic CAD 8 monthly in stock</p><p hidden>Help</p><p>No", "unverified_field", "availability"},
		{"will ship", "Basic CAD 8 monthly, we will ship today, in stock", "", ""},
		{"a question before", "Need a hand? Basic CAD 8 monthly in stock", "", ""},
		{"raised cents", "Basic CAD 8<sup>.00</sup> monthly in stock", "", ""},
		{"price in three parts", "Basic monthly 8<span>.</span><span>95</span> CAD in stock", "unverified_field", "price"},
		{"cents without a mark", "Basic monthly CAD 8<span>99</span> in stock", "unverified_field", "price"},
		{"split mark", "Basic monthly CAD 8<span>.</span><span>99</span> in stock", "unverified_field", "price"},
		{"hidden digit", "Basic monthly CAD 8<span hidden>0</span>.99 in stock", "unverified_field", "price"},
		{"second language", `Basic in stock <span lang="fr">Basic CAD 10 monthly</span>`, "unverified_field", "price"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := entityFixture(t, []string{raw}, "<p>"+tc.body+"</p>")
			if tc.code == "" {
				if len(p.Findings) > 0 {
					t.Fatalf("valid offer flagged: %+v", p.Findings)
				}
				return
			}
			f := entityFinding(p, tc.code, tc.field)
			if f == nil || !strings.HasPrefix(f.Source, "script[1]/@graph/") {
				t.Fatalf("expected %s/%s, got %+v", tc.code, tc.field, p.Findings)
			}
			if tc.code == "visible_conflict" && (f.Visible == nil || f.Visible.Text != tc.body || f.Visible.Hash == "" || f.Visible.Passage == 0 || f.Value == "") {
				t.Fatalf("conflict lacks both sources: %+v", f)
			}
			if tc.code == "unverified_field" && (f.Visible != nil || entityFinding(p, "visible_conflict", "") != nil) {
				t.Fatalf("incomparable prices marked as conflicts: %+v", p.Findings)
			}
		})
	}
}

// A definite answer needs a page that says one clear thing about this product.
func TestStockNeedsOneClearAnswer(t *testing.T) {
	const table = "<table><tr><th>Availability</th><td>In stock</td></tr></table>"
	const related = "</main><aside><a href=/paddle>Wooden paddle</a> <span>Out of stock</span></aside><main>"
	for _, tc := range []struct{ name, body, inStock, outOfStock string }{
		{"one statement", "<p>In stock</p>", "matched", "conflict"},
		{"two that agree", "<p>In stock</p><p>Kayak in stock, ships today</p>", "matched", "unverified"},
		{"sold out twice", "<p>Sold out</p><p>Out of stock</p>", "unverified", "matched"},
		{"both names in one line", "<p>Sold out, out of stock</p>", "conflict", "unverified"},
		{"a size that is sold out", "<div>Small - Available</div><div>Large - Sold out</div>", "conflict", "unverified"},
		{"related product", "<p>In stock</p>" + related, "unverified", "unverified"},
		{"related product and a table", table + related, "unverified", "unverified"},
		{"a count", "<div><p>In stock:</p><p>0</p></div>", "unverified", "unverified"},
		{"a label in a paragraph", "<dl><dt><p>In stock</p></dt><dd>0</dd></dl>", "unverified", "unverified"},
		{"a list", "<ul><li>In stock:<div>0</div></li></ul>", "unverified", "unverified"},
		{"a count before its label", "<div><div>0</div><div>in stock</div></div>", "unverified", "unverified"},
		{"a count with a unit", "<div><div>In stock:</div><div>0 units</div></div>", "unverified", "unverified"},
		{"a count with a unit before its label", "<div><div>0 units</div><div>in stock</div></div>", "unverified", "unverified"},
		{"a question", "<p>In stock</p><p>Is it in stock in the shop?</p>", "unverified", "unverified"},
		{"another product", "<p>In stock</p><h2>Paddle</h2><p>Out of stock</p>", "matched", "conflict"},
	} {
		for state, want := range map[string]string{"InStock": tc.inStock, "OutOfStock": tc.outOfStock} {
			p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","availability":"https://schema.org/` + state + `"}}`}, "<main><h1>Kayak</h1>"+tc.body+"</main>")
			got := ""
			for _, n := range p.Nodes {
				for _, f := range n.Fields {
					if f.Name == "availability" {
						got = f.State
					}
				}
			}
			if got != want {
				t.Errorf("%s, %s: got %q, want %q", tc.name, state, got, want)
			}
		}
	}
}

// A badge can stand beside the price without a space in the source.
func TestBadgeBesideThePrice(t *testing.T) {
	const related = `</main><aside><a href="/paddle">Wooden paddle</a> <span>USD 149.00</span></aside>`
	for _, own := range []string{`USD 899.00<span class="badge">In stock</span>`, `<span>In stock</span><span>USD 899.00</span>`, `In stock<span>USD 899.00</span>`, `899.00 USD<span>In stock</span>`, `899.00 USD<span>in stock</span>`, `USD 899.00&nbsp;<span>In stock</span>`, `<span>In stock</span>&nbsp;USD 899.00`, `<span>In stock.</span>&nbsp;USD 899.00`, `USD 899.00 <a href="/shipping">Shipping policy</a></div><div>In stock</div><div>Standard shipping: USD 25.00`} {
		for price, want := range map[string]string{"899.00": "matched", "500.00": "unverified"} {
			p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"` + price + `","priceCurrency":"USD","availability":"https://schema.org/InStock"}}`}, "<main><h1>Kayak</h1><div>"+own+"</div>"+related)
			got := map[string]string{}
			for _, n := range p.Nodes {
				for _, f := range n.Fields {
					got[f.Name] = f.State
				}
			}
			if got["price"] != want || got["availability"] != "matched" {
				t.Error(own, price, got)
			}
		}
	}
}

// An amount that cannot be read must not leave the word to the shipping cost.
func TestUnclearPriceIsNoConflict(t *testing.T) {
	const more = `<p><a href="/shipping">Standard shipping</a>: USD 25.00</p>`
	for _, own := range []string{`USD 899 <span>2 in stock</span>`, `USD 899&nbsp;<span>2 in stock</span>`, `USD 899&#8201;<span>2 in stock</span>`, `USD 899<span>2 in stock</span>`, `USD 899 <sup>00</sup>`, `<s>Was USD 1,000</s></p><p>USD 899 <b>10% off</b>`} {
		for _, price := range []string{"899.00", "8992", "899.2"} {
			p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"` + price + `","priceCurrency":"USD"}}`}, "<h1>Kayak</h1><p>"+own+"</p>"+more)
			if f := entityFinding(p, "visible_conflict", "price"); f != nil {
				t.Error(own, price, f.Visible.Text)
			}
			for _, n := range p.Nodes {
				for _, f := range n.Fields {
					if f.Name == "price" && f.State == "matched" && price != "899.00" {
						t.Error("invented a price", own, price)
					}
				}
			}
		}
	}
}

// Only an unclear price of this product leaves its price open.
func TestUnclearPriceLeavesOtherChecksAlone(t *testing.T) {
	product := `{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"899.00","priceCurrency":"USD"}}`
	for _, line := range []string{"Updated DEC 25, 2026", "SKU 100 200", "ISO 9001 2015", "TEL 555 1234"} {
		p := entityFixture(t, []string{product}, "<h1>Kayak</h1><p>"+line+"</p><p>USD 1,099.00</p>")
		if entityFinding(p, "visible_conflict", "price") == nil {
			t.Error("a contradiction went missing beside", line)
		}
	}
	p := entityFixture(t, []string{product}, "<h1>Kayak</h1><p>USD 899,50</p><p>Shipping USD 25.00</p>")
	if entityFinding(p, "visible_conflict", "price") != nil {
		t.Error("the shipping cost contradicted an unclear price")
	}
	article := `{"@context":"https://schema.org","@type":"Article","headline":"Guide","datePublished":"2026-01-01"}`
	p = entityFixture(t, []string{article}, "<h1>Guide</h1><p>Published 2026-02-02</p><p>USD 899 2 in stock</p>")
	if entityFinding(p, "visible_conflict", "datePublished") == nil {
		t.Error("a price hid a wrong date")
	}
}

// A hidden label does not cut the line around it, so both amounts stay together.
func TestHiddenLabelKeepsThePriceLine(t *testing.T) {
	const off = `<span style="display:none">`
	for _, tc := range []struct{ line, price, want string }{
		{"<del>USD 999.95</del>" + off + "Sale price</span><ins>USD 899.95</ins>", "999.95", "unverified"},
		{"<del>USD 999.95</del>" + off + "Sale price</span><ins>USD 899.95</ins>", "899.95", "unverified"},
		{"USD 899.95" + off + "or</span> 5 payments of USD 179.99", "179.99", "unverified"},
		{"<span>USD</span>" + off + "$</span><span>899.95</span>", "899.95", "matched"},
		{"<span>USD</span>" + off + "$</span><span>899.95</span>", "500.00", "unverified"},
		{"$899.95 " + off + "USD</span>", "899.95", "unverified"},
		{"Was USD 999.95, now $899.95", "999.95", "unverified"},
		{"$899.95 USD, was $999.95", "899.95", "unverified"},
		{"$899.95 USD", "899.95", "matched"},
		{"$899.95 USD 2 in stock", "899.95", "unverified"},
		{"USD 899.95 incl. 19% VAT", "899.95", "matched"},
		{"<s>$99.95</s>" + off + "Sale price</span><strong>USD 79</strong>", "99.95", "unverified"},
		{"<del>$99 USD</del> <ins>NOW 79</ins>", "99", "unverified"},
		{"<del>USD 100</del> 20% off</p><p>USD 80", "100", "unverified"},
		{"<del>USD 100</del> 20% off</p><p>USD 80", "80", "matched"},
		{"<s>USD 100</s> 20% off</p><p>" + off + "USD $</span>80", "80", "unverified"},
		{"<s>USD 100</s><s style='display:none'>EUR 90</s> 20% off</p><p>USD 80", "100", "unverified"},
		{"Save USD 20 " + off + "EUR 18</span> 20%</p><p>USD 80", "20", "unverified"},
		{"You save USD 20</p><p>USD 80", "20", "unverified"},
		{"You save USD 20</p><p>USD 80", "80", "matched"},
		{"<del>USD 99</del> 20% off <ins>NOW 79</ins>", "99", "unverified"},
		{"$999.95 USD 899.95", "999.95", "unverified"},
		{"<del>USD 999.95</del> <ins>" + off + "USD</span> 899.95</ins>", "999.95", "unverified"},
		{"<del>999.95 USD</del> <ins>NOW 899.95 USD</ins>", "999.95", "unverified"},
		{"<del>999 USD</del> <ins>NOW 899 USD</ins>", "999", "unverified"},
		{"NOW 899 USD <del>999 USD</del>", "999", "unverified"},
		{"<del>USD 999.95</del> <ins>" + off + "USD</span> 899</ins>", "999.95", "unverified"},
		{"₹899.95 " + off + "USD</span>", "899.95", "unverified"},
		{"899.95 € " + off + "USD</span>", "899.95", "unverified"},
		{"USD 899.95</p><p>In stock" + off + "0</span>", "899.95", "matched"},
		{"USD 899" + off + "0</span>.95", "899.95", "unverified"},
	} {
		p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"` + tc.price + `","priceCurrency":"USD"}}`}, "<h1>Kayak</h1><p>"+tc.line+"</p><p>Standard shipping: USD 25.00</p>")
		for _, n := range p.Nodes {
			for _, f := range n.Fields {
				if f.Name == "price" && f.State != tc.want {
					t.Errorf("%s, %s: got %s, want %s", tc.line, tc.price, f.State, tc.want)
				}
			}
		}
	}
}

func TestDollarSignBeforeAnAmountWithItsCode(t *testing.T) {
	ld := `{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"500.00","priceCurrency":"USD"}}`
	p := entityFixture(t, []string{ld}, "<h1>Kayak</h1><p>Regular price $899.95 USD</p>")
	if entityFinding(p, "visible_conflict", "price") == nil {
		t.Error("a wrong price went missing")
	}
}

func TestSoldOutIsOutOfStock(t *testing.T) {
	for state, body := range map[string]string{"OutOfStock": "Kayak sold out", "SoldOut": "Kayak out of stock"} {
		p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","availability":"https://schema.org/` + state + `"}}`}, "<p>"+body+"</p>")
		if f := entityFinding(p, "visible_conflict", ""); f != nil {
			t.Error(state, body, f)
		}
	}
	p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","availability":"https://schema.org/InStock"}}`}, "<p>Kayak sold out</p>")
	if entityFinding(p, "visible_conflict", "availability") == nil {
		t.Error("a contradiction went missing", p.Findings)
	}
}

func TestEntityRequirementsAndVocabularyStayIndependent(t *testing.T) {
	body := `<p>Workshop</p><div itemscope itemtype="https://schema.org/Organization"></div><p typeof="schema:Course">Lesson</p>`
	p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Course","name":"Workshop","description":"A workshop","provider":{"@type":"Organization","name":"Academy"}}`}, body,
		seo.EntityProfile{Prefix: "/plans/", Type: "course", Required: []string{"provider.name", "identifier"}},
		seo.EntityProfile{Prefix: "/not-this-page/", Type: "offer"})
	if !p.Markup.Microdata || !p.Markup.RDFa || len(p.Checks) != 3 {
		t.Fatalf("checks %+v markup %+v", p.Checks, p.Markup)
	}
	if p.Checks[0].Profile != "course" || p.Checks[0].State != "fields_observed" || p.Checks[1].State != "advisory" || p.Checks[2].Layer != "owner" || !slices.Equal(p.Checks[2].Missing, []string{"identifier"}) {
		t.Fatalf("profile checks: %+v", p.Checks)
	}

	p = entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Offer","price":"bad","priceCurrency":"not-code","priceValidUntil":"not-date"}`}, "",
		seo.EntityProfile{Prefix: "/", Type: "article"})
	if entityFinding(p, "invalid_literal", "price") == nil || entityFinding(p, "invalid_literal", "priceValidUntil") == nil || entityFinding(p, "currency_format", "priceCurrency") == nil || entityFinding(p, "missing_fields", "@type") == nil {
		t.Fatal(p.Findings)
	}
}

func TestEntityBoundaryAndLocaleIsolation(t *testing.T) {
	raw := `[{"@id":"#org","@type":"Organization","name":"English firm","url":"https://example.org/"},
	{"@id":"#org","@type":"Organization","name":"Autre entreprise","url":"https://example.org/fr/","inLanguage":"fr"},
	{"@context":"https://example.net/unknown","@type":"Offer","price":"500"},
	{"@type":"BreadcrumbList","itemListElement":[{"@type":"ListItem","position":1,"name":"Home","item":"https://example.org/"},{"@type":"ListItem","position":2,"name":"Plans"}]}]`
	p := entityFixture(t, []string{raw}, "<p>English firm Home Plans</p>")
	if len(p.Nodes) < 4 || p.Nodes[0].Locale == p.Nodes[1].Locale || len(p.Findings) != 1 || p.Findings[0].Code != "unsupported_context" {
		t.Fatalf("unexpected mixed graph: %+v", p)
	}
	for _, c := range p.Checks {
		if c.Profile == "offer" || c.State != "fields_observed" {
			t.Fatalf("incorrect scope %+v", c)
		}
	}
	s, err := json.Marshal(p)
	if err != nil || strings.Contains(string(s), "https://example.net/unknown") {
		t.Fatalf("unexpected context exposure %s", s)
	}
	large := "[" + strings.Repeat(`{"@type":"Article"},`, 120) + "{}]"
	if p = entityFixture(t, []string{large}, ""); !p.Truncated || len(p.Nodes) > 96 || len(p.Findings) > 96 {
		t.Fatalf("limits not applied: %+v", p)
	}
}

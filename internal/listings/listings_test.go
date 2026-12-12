package listings

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/report"
)

func listingFixture(t *testing.T) (report.RunSnapshot, export) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/listings/branches.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := parse(raw, 1)
	if err != nil {
		t.Fatal(err)
	}
	s := report.RunSnapshot{RunID: 1, BaseURL: "https://example.org/", CreatedAt: "2026-12-11 12:00:00", State: "completed", CompletionReason: "exhausted"}
	for _, b := range p.Branches {
		s.Pages = append(s.Pages, report.PageFact{URL: "https://example.org" + b.Path, StatusCode: 200, ContentType: "text/html"})
	}
	return s, p
}

func listingBytes(t *testing.T, data any) []byte {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestListingsStorefrontServiceAndHybrid(t *testing.T) {
	s, p := listingFixture(t)
	raw := listingBytes(t, p)
	a, err := Review(s, raw)
	if err != nil || len(a.Packs) != 2 || len(a.Rows) != 6 || !a.Incomplete || a.Counts["match"] != 2 || a.Counts["review"] != 3 || a.Counts["unknown"] != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	if a.Rows[0].Address != "match" || a.Rows[1].State != "review" || !slices.Equal(a.Rows[1].DifferentFields, []string{"street"}) {
		t.Fatal("street mismatch or case comparison lost")
	}
	if a.Rows[2].Address != "hidden" || a.Rows[2].State != "match" || !slices.Contains(a.Rows[2].Reasons, "phone_alternative_reported") {
		t.Fatal(a.Rows[2])
	}
	if a.Rows[3].PackStatus != "outside_scope" || !slices.Contains(a.Rows[3].Reasons, "listing_not_supplied") {
		t.Fatal(a.Rows[3])
	}
	if a.Rows[4].Website != "absent" || !slices.Contains(a.Rows[4].Reasons, "owner_requires_website") || a.Rows[5].Website != "different" {
		t.Fatal("lost website status")
	}
	for _, text := range []string{Markdown(a), string(HTML(a)), string(listingBytes(t, a))} {
		if strings.Contains(strings.ToLower(text), "sample way") || strings.Contains(text, "Fictional Row") || strings.Contains(text, "X0X") || !strings.Contains(text, "outside_scope") || !strings.Contains(text, "street") {
			t.Fatal("review lost context or exported postal data")
		}
	}
	if again, err := Review(s, raw); err != nil || !reflect.DeepEqual(a, again) {
		t.Fatal("listing replay drift")
	}
}

func TestListingsTemporalPolicyBoundaries(t *testing.T) {
	for _, day := range []struct{ date, state string }{
		{"2026-12-10", "not_yet_effective"}, {"2026-12-11", "active"}, {"2027-06-10", "active"}, {"2027-06-11", "sunset"},
	} {
		s, p := listingFixture(t)
		p.AsOf = day.date
		for i := range p.Listings {
			p.Listings[i].ObservedOn = day.date
		}
		a, err := Review(s, listingBytes(t, p))
		if err != nil {
			t.Fatal(err)
		}
		for _, pack := range a.Packs {
			if pack.Status != day.state || pack.Effective > pack.Reviewed || pack.Reviewed >= pack.Sunset || !strings.HasPrefix(pack.Source, "https://support.") || pack.WebsiteRule == "" || pack.AddressRule == "" {
				t.Fatalf("pack %+v on %s", pack, day.date)
			}
		}
		if day.state != "active" && (a.Rows[0].State != "unknown" || !a.Incomplete || slices.Contains(a.Rows[2].Reasons, "phone_alternative_reported")) {
			t.Fatal("inactive pack applied")
		}
	}
	s, p := listingFixture(t)
	p.Listings[0].ObservedOn = "2026-12-10"
	a, err := Review(s, listingBytes(t, p))
	if err != nil || a.Rows[0].State != "unknown" || a.Rows[0].PackStatus != "observation_predates_pack" {
		t.Fatal(a, err)
	}
}

func TestListingsMissingAndServicePrivacy(t *testing.T) {
	s, p := listingFixture(t)
	p.Listings[2].Visibility = "public"
	r, err := Review(s, listingBytes(t, p))
	if err != nil || !slices.Contains(r.Rows[2].Reasons, "review_service_address_exposure") {
		t.Fatal("exposure missed", err)
	}
	p.Listings[2].Visibility = "hidden"
	p.Listings[2].Phone = nil
	r, err = Review(s, listingBytes(t, p))
	if err != nil || r.Rows[2].State != "unknown" {
		t.Fatal("invented contact channel", err)
	}
	p.Listings[2].Phone = new(false)
	r, err = Review(s, listingBytes(t, p))
	if err != nil || r.Rows[2].State != "review" {
		t.Fatal("missing channel overlooked", err)
	}
	p.Listings = p.Listings[:0]
	// Explicit empty arrays mean no exports. Keep the full expected grid.
	r, err = Review(s, listingBytes(t, p))
	if err != nil || r.Counts["unknown"] != 6 {
		t.Fatal("missing exports lost", err)
	}
	s, p = listingFixture(t)
	s.Pages = nil
	r, err = Review(s, listingBytes(t, p))
	if err != nil || r.Rows[0].Page != "unobserved" || r.Rows[0].State != "unknown" {
		t.Fatal("missing page passed")
	}
	s.Attempts = []report.AttemptFact{{URL: "https://example.org/branches/central/", StatusCode: new(404)}}
	r, err = Review(s, listingBytes(t, p))
	if err != nil || r.Rows[0].State != "review" || r.Rows[0].Page != "http_error" {
		t.Fatal("HTTP error missed")
	}
}

func TestListingsRejectUnsafeOrAmbiguousInputs(t *testing.T) {
	for name, change := range map[string]func(*export){
		"run":                   func(p *export) { p.RunID = 9 },
		"pack":                  func(p *export) { p.Providers[0] = "remote-pack" },
		"duplicate":             func(p *export) { p.Listings = append(p.Listings, p.Listings[0]) },
		"duplicate branch":      func(p *export) { p.Branches[0].ID = p.Branches[1].ID },
		"undeclared":            func(p *export) { p.Listings[0].Branch = "nowhere" },
		"unapproved country":    func(p *export) { p.Branches[0].Address.Country = "XX" },
		"hidden address":        func(p *export) { p.Listings[0].Visibility = "hidden" },
		"service owner street":  func(p *export) { p.Branches[1].Address = p.Branches[0].Address },
		"service export street": func(p *export) { p.Listings[2].Visibility = "public"; p.Listings[2].Address = p.Branches[0].Address },
		"website omitted":       func(p *export) { p.Listings[0].Website = "" },
		"website secret":        func(p *export) { p.Listings[0].Website += "?token=private-example" },
		"website user":          func(p *export) { p.Listings[0].Website = "https://user@example.org/" },
		"website file":          func(p *export) { p.Listings[0].Website = "file:///sample" },
		"branch external":       func(p *export) { p.Branches[0].Path = "//external.example/" },
		"future observation":    func(p *export) { p.Listings[0].ObservedOn = "2027-05-01" },
		"unknown policy":        func(p *export) { p.Listings[0].Visibility = "visible" },
	} {
		t.Run(name, func(t *testing.T) {
			s, p := listingFixture(t)
			change(&p)
			if _, err := Review(s, listingBytes(t, p)); err == nil || strings.Contains(err.Error(), "private-example") || strings.Contains(err.Error(), "Sample Way") {
				t.Fatal("invalid export accepted or exposed", err)
			}
		})
	}
	s, p := listingFixture(t)
	raw := string(listingBytes(t, p))
	for _, value := range []string{raw + "{}", strings.Repeat(" ", 2<<20) + raw, strings.Replace(raw, `"version":1`, `"version":1,"version":1`, 1), strings.Replace(raw, `"version":1`, `"Version":1`, 1), strings.Replace(raw, `"version":1`, `"version":1,"endpoint":"https://example.org"`, 1)} {
		if _, err := Review(s, []byte(value)); err == nil {
			t.Fatal("invalid envelope")
		}
	}
}

func TestListingRenderingEscapes(t *testing.T) {
	a := &Result{Owner: "<script>window.test=1</script>", Rows: []Row{{Path: "</td><img src=x>"}}, Counts: map[string]int{}}
	for _, v := range []string{string(HTML(a)), Markdown(a)} {
		if strings.Contains(v, "<script>") || strings.Contains(v, "<img src=x>") {
			t.Fatal("unescaped markup")
		}
	}
}

func TestListingsUpgradeAndUnverifiedField(t *testing.T) {
	s, p := listingFixture(t)
	s.BaseURL = "http://example.org/"
	s.Attempts = []report.AttemptFact{{URL: s.BaseURL, FinalURL: "https://example.org/", StatusCode: new(200), Redirected: true}}
	p.Listings[0].Address.Region = ""
	p.Listings[0].Address.Street = "19 Sample Way"
	r, err := Review(s, listingBytes(t, p))
	if err != nil || r.Rows[0].State != "unknown" || r.Rows[0].Website != "match" || r.Rows[0].Page != "observed" || !slices.Equal(r.Rows[0].UnverifiedFields, []string{"region"}) {
		t.Fatal(r, err)
	}
	if !strings.Contains(Markdown(r), "unverified region") || !strings.Contains(string(HTML(r)), "unverified region") {
		t.Fatal("missing field omitted")
	}
}

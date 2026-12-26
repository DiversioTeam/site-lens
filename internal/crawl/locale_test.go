package crawl

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLocaleOriginAndPolicy(t *testing.T) {
	const base = "https://bücher.example"
	const ascii = "https://xn--bcher-kva.example"
	const raw = base + "/café/a%2Fb"
	expected := "/caf%C3%A9/a%2Fb"
	origin, _, target, ok := robotsRequestParts(raw)
	if !ok || origin != ascii || target != expected || targetDomainFromURL(raw) != "xn--bcher-kva.example" {
		t.Fatalf("origin=%q target=%q", origin, target)
	}
	s := NewScheduler(seo.RuntimeConfig{SeedURL: base}, nil)
	if err := s.AddSeed(raw, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSeed(ascii+expected, 0); err != nil {
		t.Fatal(err)
	}
	if s.Metrics().Pending != 1 {
		t.Fatal("duplicate IDN requests")
	}
	s.robots.rules[origin] = parseRobotsTxt([]byte("User-agent: OAI-SearchBot\nDisallow: "+expected+"$\n"), time.Unix(1, 0))
	snap, err := s.ProviderPolicy([]string{raw}, nil, seo.ProviderPolicyConfig{Intents: []seo.ProviderIntent{{Prefix: ascii + "/caf%C3%A9", Product: "chatgpt", Purpose: "search", Intent: "wanted"}}}, "2026-12-11")
	if err != nil {
		t.Fatal(err)
	}
	if got := policyRow(t, snap, "chatgpt", "search", ascii); got.Verdict != "unexpected_denial" {
		t.Fatalf("IDN evidence %+v", got)
	}
}

func TestLocaleRequestHeaderAndSameOriginCookie(t *testing.T) {
	const profile = "fr-CA,fr;q=0.9"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantCookie := "locale=other"
		if r.URL.Path == "/start" {
			wantCookie = ""
		}
		if r.Header.Get("Accept-Language") != profile || r.Header.Get("Cookie") != wantCookie {
			t.Errorf("profile request %v", r.Header)
		}
		if r.URL.Path == "/start" {
			http.SetCookie(w, &http.Cookie{Name: "locale", Value: "other"})
			w.Header().Set("Location", "/café/a%2Fb")
			w.WriteHeader(302)
			return
		}
		if r.RequestURI != "/caf%C3%A9/a%2Fb" {
			t.Errorf("request uri %s", r.RequestURI)
		}
		w.Header().Add("Content-Language", "fr-CA")
		w.Header().Add("Content-Language", "en-CA")
		fmt.Fprint(w, "<html>bonjour</html>")
	}))
	defer s.Close()
	cfg := DefaultFetcherConfig()
	cfg.AcceptLanguage = profile
	got := NewFetcher(cfg).Fetch(context.Background(), s.URL+"/start")
	if len(got.Hops) != 2 || !reflect.DeepEqual(got.Hops[1].ContentLanguage, []string{"fr-CA", "en-CA"}) {
		t.Fatalf("response history %+v", got.Hops)
	}
}

func TestLocaleSitemapRelativeReferencesRemainEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<urlset xmlns:xhtml="http://www.w3.org/1999/xhtml"><url><loc>/café/a%2Fb</loc><xhtml:link rel="alternate" hreflang="fr" href="/fr"/></url></urlset>`)
	}))
	defer srv.Close()
	s := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := s.AddSitemap(srv.URL + "/sitemap.xml"); err != nil {
		t.Fatal(err)
	}
	d := s.Discovery()
	if len(d.Memberships) != 1 || d.Memberships[0].URL != srv.URL+"/caf%C3%A9/a%2Fb" || d.Memberships[0].Alternates[0].Error != "relative_target" {
		t.Fatalf("alternates %+v", d)
	}
}

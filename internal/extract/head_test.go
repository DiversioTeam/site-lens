package extract

import "testing"

func TestHeadMetadata(t *testing.T) {
	p, err := NewHTMLExtractor().Extract(t.Context(), "https://a.test/", []byte(`<link rel=canonical href=item><body><div hidden><base href="https://other.test/"></div><svg><title>Icon</title></svg><a href=buy>buy</a>`))
	if err != nil || p.Title != "" || p.CanonicalURL != "https://a.test/item" || p.Links[0].URL != "https://a.test/buy" {
		t.Fatal(p.Title, p.CanonicalURL, p.Links, err)
	}
}

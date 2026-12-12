package extract

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestExtractPassageOrderContextAndExclusions(t *testing.T) {
	doc := `<html lang="en-CA"><head>
	<base href="https://example.org/docs/"><meta property="article:modified_time" content="2026-12-05T00:00:00Z">
	<meta property="article:published_time" content="2026-11-01"></head>
	<body><nav>Navigation</nav><main><h1>Pricing</h1>
	<p>From <strong>CAD 8</strong> per employee <a href="../offer?token=private">monthly</a>.</p>
	<div data-nosnippet><p>Hidden cost</p></div>
	<p lang="fr-CA">Nouveau prix</p><aside hidden>secret</aside>
	<table><tr><th>Tier</th><th>Monthly price</th></tr>
	<tr><td>Standard</td><td>CAD 8</td></tr></table>
	<p>Contact us</p></main></body></html>`
	got, err := NewHTMLExtractor().Extract(context.Background(), "https://example.org/", []byte(doc))
	if err != nil || got.Passages == nil || len(got.Passages.Items) != 7 {
		t.Fatalf("passages = %+v (%v)", got.Passages, err)
	}
	p := got.Passages.Items
	for i, item := range p {
		if item.Order != i+1 || item.SourceDate != "2026-12-05" || !item.Excluded && item.Hash != fmt.Sprintf("%x", sha256.Sum256([]byte(item.Text))) {
			t.Fatalf("metadata = %+v", item)
		}
	}
	if p[1].Section != "Pricing" || p[1].Locale != "en-CA" || !strings.Contains(p[1].Text, "CAD 8 per employee") || len(p[1].Links) != 1 || !strings.HasPrefix(p[1].Links[0], "https://example.org/offer?token=redacted-") {
		t.Fatalf("offer = %+v", p[1])
	}
	if !p[2].Excluded || p[2].Text != "" || p[3].Locale != "fr-CA" || p[5].TableHeader != "Tier Monthly price" || p[5].Text != "Standard CAD 8" || p[6].TableHeader != "" {
		t.Fatalf("passages = %+v", p)
	}
}

func TestPassageTruncationNeverSplitsQuotes(t *testing.T) {
	got, err := (&HTMLExtractor{MainTextLimit: 9}).Extract(context.Background(), "https://example.org/", []byte("<p>Simple</p><p>From CAD 8 per person</p>"))
	if err != nil || !got.Passages.Truncated || len(got.Passages.Items) != 1 || got.Passages.Items[0].Text != "Simple" {
		t.Fatalf("truncation = %+v (%v)", got.Passages, err)
	}
}

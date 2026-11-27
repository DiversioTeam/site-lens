package crawl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestCheckSiteAIReadinessEvaluatesRobotsAndLLMSTxt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(`
User-agent: GPTBot
Disallow: /

User-agent: PerplexityBot
Disallow: /

User-agent: *
Allow: /
`))
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = w.Write([]byte("# Example Site\n\n> Canonical docs and product guides.\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	got, err := CheckSiteAIReadiness(context.Background(), server.URL+"/some/page", server.Client())
	if err != nil {
		t.Fatalf("CheckSiteAIReadiness: %v", err)
	}
	if got.RobotsStatus != http.StatusOK {
		t.Fatalf("RobotsStatus = %d, want 200", got.RobotsStatus)
	}
	if got.LLMSTxtStatus != http.StatusOK || got.LLMSTxtBytes == 0 {
		t.Fatalf("LLMSTxt = status %d bytes %d, want 200 non-empty", got.LLMSTxtStatus, got.LLMSTxtBytes)
	}

	byAgent := make(map[string]seo.AICrawlerPolicy, len(got.Crawlers))
	for _, c := range got.Crawlers {
		byAgent[c.UserAgent] = c
	}
	if byAgent["GPTBot"].Allowed {
		t.Fatalf("expected GPTBot to be disallowed: %+v", byAgent["GPTBot"])
	}
	if byAgent["PerplexityBot"].Allowed {
		t.Fatalf("expected PerplexityBot to be disallowed: %+v", byAgent["PerplexityBot"])
	}
	if !byAgent["OAI-SearchBot"].Allowed {
		t.Fatalf("expected OAI-SearchBot to be allowed: %+v", byAgent["OAI-SearchBot"])
	}
}

func TestCheckSiteAIReadinessHandlesMissingFilesFailOpen(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	got, err := CheckSiteAIReadiness(context.Background(), server.URL, server.Client())
	if err != nil {
		t.Fatalf("CheckSiteAIReadiness: %v", err)
	}
	if got.RobotsStatus != http.StatusNotFound {
		t.Fatalf("RobotsStatus = %d, want 404", got.RobotsStatus)
	}
	if got.LLMSTxtStatus != http.StatusNotFound || got.LLMSTxtBytes != 0 {
		t.Fatalf("LLMSTxt = status %d bytes %d, want 404 / 0", got.LLMSTxtStatus, got.LLMSTxtBytes)
	}
	for _, c := range got.Crawlers {
		if !c.Allowed {
			t.Fatalf("expected %s allowed when robots.txt is 404", c.UserAgent)
		}
	}
}

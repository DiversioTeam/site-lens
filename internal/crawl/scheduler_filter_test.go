package crawl

import (
	"fmt"
	"sync"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func newFilterTestScheduler(t *testing.T, fs filter.FilterSet) *Scheduler {
	t.Helper()

	compiled, err := fs.Compile()
	if err != nil {
		t.Fatalf("compile filter set: %v", err)
	}

	return NewScheduler(seo.RuntimeConfig{}, compiled)
}

func TestScheduler_FilterMatchExcludesPathBeforeScheduling(t *testing.T) {
	scheduler := newFilterTestScheduler(t, filter.FilterSet{
		Exclude: []filter.Rule{
			{Type: filter.RulePath, Pattern: "/private/*"},
		},
	})

	if err := scheduler.AddSeed("https://example.com/private/page", 0); err != nil {
		t.Fatalf("AddSeed private: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/public/page", 0); err != nil {
		t.Fatalf("AddSeed public: %v", err)
	}

	metrics := scheduler.Metrics()
	if metrics.Discovered != 2 {
		t.Fatalf("Discovered = %d, want 2", metrics.Discovered)
	}
	if metrics.Scheduled != 1 {
		t.Fatalf("Scheduled = %d, want 1 because /private/* is filtered", metrics.Scheduled)
	}
	if metrics.Pending != 1 {
		t.Fatalf("Pending = %d, want 1", metrics.Pending)
	}
}

func TestScheduler_DiscoveredCountsUniqueRawURLsBeforeFiltering(t *testing.T) {
	scheduler := newFilterTestScheduler(t, filter.FilterSet{
		Exclude: []filter.Rule{
			{Type: filter.RulePath, Pattern: "/private/*"},
		},
	})

	if err := scheduler.AddSeed("https://example.com/private/page", 0); err != nil {
		t.Fatalf("AddSeed private first: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/private/page", 0); err != nil {
		t.Fatalf("AddSeed private duplicate: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/private/page#section", 0); err != nil {
		t.Fatalf("AddSeed private fragment variant: %v", err)
	}

	metrics := scheduler.Metrics()
	if metrics.Discovered != 2 {
		t.Fatalf("Discovered = %d, want 2 unique raw URLs before filtering", metrics.Discovered)
	}
	if metrics.Scheduled != 0 {
		t.Fatalf("Scheduled = %d, want 0 because both unique URLs are filtered", metrics.Scheduled)
	}
}

func TestScheduler_ResumeStatePreservesDiscoveredSet(t *testing.T) {
	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)
	if err := scheduler.AddSeed("https://example.com/a", 0); err != nil {
		t.Fatalf("AddSeed a: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/a", 0); err != nil {
		t.Fatalf("AddSeed duplicate a: %v", err)
	}

	restored := NewScheduler(seo.RuntimeConfig{}, nil)
	restored.RestoreState(scheduler.ResumeState())
	if err := restored.AddSeed("https://example.com/a", 0); err != nil {
		t.Fatalf("AddSeed duplicate after restore: %v", err)
	}

	if got := restored.Metrics().Discovered; got != 1 {
		t.Fatalf("restored Discovered = %d, want 1 after duplicate", got)
	}
}

func TestScheduler_FilterMatchUsesRawDomainWithoutPort(t *testing.T) {
	scheduler := newFilterTestScheduler(t, filter.FilterSet{
		Exclude: []filter.Rule{
			{Type: filter.RuleDomain, Pattern: "blocked.example.com"},
		},
	})

	if err := scheduler.AddSeed("https://blocked.example.com:8443/page", 0); err != nil {
		t.Fatalf("AddSeed blocked: %v", err)
	}
	if err := scheduler.AddSeed("https://allowed.example.com:8443/page", 0); err != nil {
		t.Fatalf("AddSeed allowed: %v", err)
	}

	if got := scheduler.Metrics().Scheduled; got != 1 {
		t.Fatalf("Scheduled = %d, want 1 because blocked.example.com is filtered", got)
	}
}

func TestScheduler_FilterMatchUsesRawQuery(t *testing.T) {
	scheduler := newFilterTestScheduler(t, filter.FilterSet{
		Exclude: []filter.Rule{
			{Type: filter.RuleQuery, Pattern: "*preview=true*"},
		},
	})

	if err := scheduler.AddSeed("https://example.com/page?preview=true&b=2", 0); err != nil {
		t.Fatalf("AddSeed preview: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/page?published=true", 0); err != nil {
		t.Fatalf("AddSeed published: %v", err)
	}

	if got := scheduler.Metrics().Scheduled; got != 1 {
		t.Fatalf("Scheduled = %d, want 1 because preview query is filtered", got)
	}
}

func TestScheduler_FilterMatchRequiresIncludeWhenConfigured(t *testing.T) {
	scheduler := newFilterTestScheduler(t, filter.FilterSet{
		Include: []filter.Rule{
			{Type: filter.RulePath, Pattern: "/blog/*"},
		},
	})

	if err := scheduler.AddSeed("https://example.com/blog/post", 0); err != nil {
		t.Fatalf("AddSeed blog: %v", err)
	}
	if err := scheduler.AddSeed("https://example.com/docs/page", 0); err != nil {
		t.Fatalf("AddSeed docs: %v", err)
	}

	if got := scheduler.Metrics().Scheduled; got != 1 {
		t.Fatalf("Scheduled = %d, want 1 because only /blog/* is included", got)
	}
}

func TestScheduler_ConcurrentAddSeedAndMetrics(t *testing.T) {
	scheduler := NewScheduler(seo.RuntimeConfig{}, nil)

	const (
		workers       = 8
		uniqueRawURLs = 50
	)

	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < uniqueRawURLs; i++ {
				rawURL := fmt.Sprintf("https://example.com/page-%d", i)
				if err := scheduler.AddSeed(rawURL, 0); err != nil {
					t.Errorf("AddSeed(%q): %v", rawURL, err)
				}
				_ = scheduler.Metrics()
			}
		}()
	}
	wg.Wait()

	metrics := scheduler.Metrics()
	if metrics.Discovered != uniqueRawURLs {
		t.Fatalf("Discovered = %d, want %d", metrics.Discovered, uniqueRawURLs)
	}
	if metrics.Scheduled != uniqueRawURLs {
		t.Fatalf("Scheduled = %d, want %d", metrics.Scheduled, uniqueRawURLs)
	}
	if metrics.Pending != uniqueRawURLs {
		t.Fatalf("Pending = %d, want %d", metrics.Pending, uniqueRawURLs)
	}
}

func TestScheduler_FilterComponents(t *testing.T) {
	path, query, domain, ok := filterComponents("https://Example.com:8443/a%20b?preview=true")
	if !ok {
		t.Fatal("filterComponents returned ok=false")
	}
	if path != "/a%20b" {
		t.Fatalf("path = %q, want /a%%20b", path)
	}
	if query != "preview=true" {
		t.Fatalf("query = %q, want preview=true", query)
	}
	if domain != "example.com" {
		t.Fatalf("domain = %q, want example.com", domain)
	}
}

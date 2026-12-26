package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadNetworkBudgets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		data string
		ok   bool
	}{
		{`{"crawl":{"max_urls":20}}`, true},
		{`{"crawl":{"max_requests":0}}`, false},
		{`{"crawl":{"max_requests_per_origin":-1}}`, false},
		{`{"crawl":{"max_bytes":0}}`, false},
		{`{"crawl":{"max_duration_seconds":9223372037}}`, false},
	} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.data, err)
			continue
		}
		if tc.ok && (cfg.Crawl.MaxRequests != DefaultMaxRequests || cfg.Crawl.MaxRequestsPerOrigin != DefaultMaxRequestsPerOrigin || cfg.Crawl.MaxBytes != DefaultMaxBytes || cfg.Crawl.MaxDurationSeconds != DefaultMaxDurationSeconds) {
			t.Errorf("missing budgets on legacy config: %+v", cfg.Crawl)
		}
	}
}

func TestDefaultGrowth(t *testing.T) {
	g := Default().Crawl.Growth
	if g.MaxQueryVariants != 0 || g.MaxSessionPaths != 5 || g.MaxCalendarPages != 12 {
		t.Fatal(g)
	}
}

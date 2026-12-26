// Package config provides configuration loading, validation, and defaults
// for Site Lens. Configuration can come from config
// files, environment variables, and CLI flags.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/DiversioTeam/site-lens/pkg/filter"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Network budgets are independent of the logical page cap. Retries, redirects
// and auxiliary resources also spend these budgets.
const (
	DefaultMaxRequests                = 20_000
	DefaultMaxRequestsPerOrigin       = 10_000
	DefaultMaxBytes             int64 = 1 << 30
	DefaultMaxDurationSeconds         = 24 * 60 * 60
)

// Config is the top-level configuration structure.
type Config struct {
	MaxURLsSpecified bool                         `json:"-"`
	EntityProfiles   []seo.EntityProfile          `json:"entity_profiles,omitempty"`
	LocaleProfiles   map[string]seo.LocaleProfile `json:"locale_profiles,omitempty"`
	LocaleThresholds []seo.LocaleThreshold        `json:"locale_thresholds,omitempty"`
	ProviderPolicy   seo.ProviderPolicyConfig     `json:"provider_policy,omitempty"`
	// Database path (SQLite file)
	DBPath string `json:"db_path"`

	// Data directory for project output, reports, and run artifacts
	DataDir string `json:"data_dir"`

	// Server settings for admin UI
	Server ServerConfig `json:"server"`

	// Crawl defaults (overridable per-run)
	Crawl CrawlDefaults `json:"crawl"`

	// AI / BAML settings
	AI AIConfig `json:"ai"`

	// External analytics connectors (GSC, GA4, AI referral classification)
	Analytics AnalyticsConfig `json:"analytics"`
}

// AnalyticsConfig holds optional, provider-agnostic configuration for pulling
// Search Console, GA4, and AI/LLM referral snapshots on a recurring schedule.
// All fields default to empty so Site Lens works without any external accounts.
type AnalyticsConfig struct {
	GSCProperty          string            `json:"gsc_property,omitempty"`
	GA4PropertyID        string            `json:"ga4_property_id,omitempty"`
	CredentialsEnv       string            `json:"credentials_env,omitempty"`
	ScheduleCron         string            `json:"schedule_cron,omitempty"`
	AIReferrerHostLabels map[string]string `json:"ai_referrer_host_labels,omitempty"`
}

// ServerConfig holds admin UI server settings.
type ServerConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// CrawlDefaults holds default crawl configuration values.
type CrawlDefaults struct {
	Growth               seo.GrowthLimits `json:"growth,omitzero"`
	Filters              filter.FilterSet `json:"filters,omitempty"`
	MaxRequests          int              `json:"max_requests"`
	MaxRequestsPerOrigin int              `json:"max_requests_per_origin"`
	MaxBytes             int64            `json:"max_bytes"`
	MaxDurationSeconds   int              `json:"max_duration_seconds"`
	MaxDepth             int              `json:"max_depth"`
	MaxURLs              int              `json:"max_urls"`
	Delay                float64          `json:"delay"`
	FollowRedirects      bool             `json:"follow_redirects"`
	CrawlExternal        bool             `json:"crawl_external"`
	UserAgent            string           `json:"user_agent"`
	Timeout              int              `json:"timeout"`
	Retries              int              `json:"retries"`
	RespectRobots        bool             `json:"respect_robots"`
	Concurrency          int              `json:"concurrency"`
	AcceptLanguage       string           `json:"accept_language"`
}

// AIConfig holds AI/GEO analysis and BAML configuration.
type AIConfig struct {
	// BAML source directory (for code generation)
	BAMLDir string `json:"baml_dir"`

	// Generated client output directory
	BAMLGenDir string `json:"baml_gen_dir"`

	// Provider configuration (provider name -> credentials/env var)
	Providers map[string]ProviderConfig `json:"providers"`

	// Default provider to use when not specified
	DefaultProvider string `json:"default_provider"`

	// Default model per provider
	DefaultModels map[string]string `json:"default_models"`

	// Maximum concurrent AI jobs
	MaxConcurrentJobs int `json:"max_concurrent_jobs"`

	// Default timeout per AI job (seconds)
	DefaultTimeoutSecs int `json:"default_timeout_secs"`
}

// ProviderConfig holds configuration for a single AI provider.
type ProviderConfig struct {
	APIKeyEnv  string `json:"api_key_env"`
	BaseURL    string `json:"base_url,omitempty"`
	MaxRetries int    `json:"max_retries"`
}

// Default returns a Config populated with sensible defaults.
func Default() *Config {
	home, _ := os.UserHomeDir()
	dataDir := filepath.Join(home, ".site-lens")
	return &Config{
		DBPath:  filepath.Join(dataDir, "site-lens.db"),
		DataDir: dataDir,
		Server: ServerConfig{
			Host: "127.0.0.1",
			Port: 8842,
		},
		Crawl: CrawlDefaults{
			MaxRequests:          DefaultMaxRequests,
			MaxRequestsPerOrigin: DefaultMaxRequestsPerOrigin,
			MaxBytes:             DefaultMaxBytes,
			MaxDurationSeconds:   DefaultMaxDurationSeconds,
			MaxDepth:             3,
			MaxURLs:              5000,
			Growth:               seo.GrowthLimits{MaxQueryVariants: 5, MaxCalendarPages: 12},
			Delay:                1.0,
			FollowRedirects:      true,
			CrawlExternal:        false,
			UserAgent:            "SiteLens/1.0 (Site Lens)",
			Timeout:              15,
			Retries:              3,
			RespectRobots:        true,
			Concurrency:          5,
			AcceptLanguage:       "en-US,en;q=0.9",
		},
		AI: AIConfig{
			BAMLDir:            "baml",
			BAMLGenDir:         "internal/ai/gen",
			Providers:          make(map[string]ProviderConfig),
			DefaultProvider:    "anthropic",
			DefaultModels:      make(map[string]string),
			MaxConcurrentJobs:  3,
			DefaultTimeoutSecs: 300,
		},
	}
}

// Load reads a JSON config file and merges it over defaults.
func Load(path string) (*Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return nil, fmt.Errorf("expected a configuration object")
	}
	var explicit struct {
		Crawl struct {
			Limit *int `json:"max_urls"`
		}
	}
	if err := json.Unmarshal(data, &explicit); err == nil {
		cfg.MaxURLsSpecified = explicit.Crawl.Limit != nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("expected one configuration object")
	}
	if _, err := cfg.Crawl.Filters.Compile(); err != nil {
		return nil, err
	}
	if err := cfg.validateLocales(); err != nil {
		return nil, err
	}
	if err := seo.ValidateEntityProfiles(cfg.EntityProfiles); err != nil {
		return nil, err
	}
	if err := cfg.ProviderPolicy.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.Crawl.Growth.Validate(); err != nil {
		return nil, err
	}
	c := cfg.Crawl
	if c.MaxRequests <= 0 || c.MaxRequestsPerOrigin <= 0 || c.MaxBytes <= 0 || c.MaxDurationSeconds <= 0 || int64(c.MaxDurationSeconds) > (1<<63-1)/1_000_000_000 {
		return nil, fmt.Errorf("crawl request, byte, and duration budgets must be positive and fit their units")
	}

	return cfg, nil
}

// Save writes the current configuration to a JSON file.
func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

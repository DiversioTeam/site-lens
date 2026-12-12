package config

import (
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestLocaleProfileValidation(t *testing.T) {
	cfg := Default()
	cfg.LocaleProfiles = map[string]seo.LocaleProfile{"fr-ca": {AcceptLanguage: "fr-CA,fr;q=0.9,en;q=0.2"}}
	cfg.LocaleThresholds = []seo.LocaleThreshold{{Template: "article", PathPrefix: "/articles/", Language: "fr", MinWords: 80}}
	var run seo.RuntimeConfig
	if err := cfg.ApplyLocaleProfile(&run, "fr-ca"); err != nil || run.LocaleProfile != "fr-ca" || run.AcceptLanguage != "fr-CA,fr;q=0.9,en;q=0.2" || run.LocaleThresholds[0].MinWords != 80 {
		t.Fatalf("profile %+v %v", run, err)
	}
	if err := cfg.ApplyLocaleProfile(&run, "missing"); err == nil {
		t.Fatal("unknown profile accepted")
	}
	for _, invalid := range []string{"en-CA\r\nCookie: private", "en;q=2.0", "en_US", "en;q=0", ""} {
		cfg.LocaleProfiles["fr-ca"] = seo.LocaleProfile{AcceptLanguage: invalid}
		if cfg.ApplyLocaleProfile(&run, "fr-ca") == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	cfg.LocaleProfiles = nil
	cfg.LocaleThresholds = append(cfg.LocaleThresholds, seo.LocaleThreshold{Template: "other", PathPrefix: "/articles", Language: "FR"})
	if err := cfg.ApplyLocaleProfile(&run, ""); err == nil {
		t.Fatal("duplicate threshold accepted")
	}
}

package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var acceptItem = regexp.MustCompile(`(?i)^[a-z]{1,8}(-[a-z0-9]{1,8})*([ \t]*;[ \t]*q=(0(\.[0-9]{0,3})?|1(\.0{0,3})?))?$`)

func (cfg *Config) validateLocales() error {
	if len(cfg.LocaleProfiles) > 64 || len(cfg.LocaleThresholds) > 128 {
		return fmt.Errorf("too many locale profiles or thresholds")
	}
	for name, p := range cfg.LocaleProfiles {
		header := p.AcceptLanguage
		if !profileName.MatchString(name) || len(header) > 512 || strings.ContainsAny(header, "\r\n") {
			return fmt.Errorf("invalid locale profile name or header")
		}
		for _, part := range strings.Split(header, ",") {
			if !acceptItem.MatchString(strings.TrimSpace(part)) {
				return fmt.Errorf("invalid accept_language for locale profile %q", name)
			}
		}
		tags, _, err := language.ParseAcceptLanguage(header)
		if err != nil || len(tags) == 0 {
			return fmt.Errorf("invalid accept_language for locale profile %q", name)
		}
	}
	seen := map[string]bool{}
	for _, v := range cfg.LocaleThresholds {
		path, err := url.Parse(v.PathPrefix)
		if !profileName.MatchString(v.Template) || v.MinWords < 0 || v.MinWords > 1_000_000 || err != nil || path.Host != "" || !strings.HasPrefix(v.PathPrefix, "/") || strings.ContainsAny(v.PathPrefix, "?#\r\n") {
			return fmt.Errorf("invalid locale threshold template, path_prefix or min_words")
		}
		lang := ""
		if v.Language != "" {
			tag, err := language.Parse(v.Language)
			if err != nil || strings.Contains(v.Language, "_") {
				return fmt.Errorf("invalid locale threshold language")
			}
			lang = tag.String()
		}
		key := strings.TrimSuffix(normalize.PathKey(*path), "/") + "\x00" + lang
		if seen[key] {
			return fmt.Errorf("duplicate locale threshold selector")
		}
		seen[key] = true
	}
	return nil
}

// ApplyLocaleProfile records the effective header and editorial controls with
// the crawl so a later re-evaluation is independent of local configuration.
func (cfg *Config) ApplyLocaleProfile(run *seo.RuntimeConfig, name string) error {
	if err := cfg.validateLocales(); err != nil {
		return err
	}
	if name != "" {
		profile, ok := cfg.LocaleProfiles[name]
		if !ok {
			return fmt.Errorf("unknown locale profile %q", name)
		}
		run.AcceptLanguage = profile.AcceptLanguage
		run.LocaleProfile = name
	}
	run.LocaleThresholds = cfg.LocaleThresholds
	return nil
}

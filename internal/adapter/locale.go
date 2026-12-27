package adapter

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Longest whole path prefix wins. At equal depth prefer an exact language
// match, then a less specific language, then a language-neutral setting.
func templateThreshold(rules []seo.LocaleThreshold, raw, lang string) *seo.LocaleThreshold {
	if len(rules) == 0 {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	path := normalize.PathKey(*u)
	pageTag, _ := language.Parse(lang)
	var best *seo.LocaleThreshold
	depth, specificity := -1, -1
	for _, rule := range rules {
		p, err := url.Parse(rule.PathPrefix)
		if err != nil {
			continue
		}
		prefix := strings.TrimSuffix(normalize.PathKey(*p), "/")
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			continue
		}
		n := 0
		if rule.Language != "" {
			t, err := language.Parse(rule.Language)
			if err != nil || !strings.HasPrefix(pageTag.String()+"-", t.String()+"-") {
				continue
			}
			n = len(t.String())
		}
		if len(prefix) > depth || len(prefix) == depth && n > specificity {
			best = &rule
			depth, specificity = len(prefix), n
		}
	}
	return best
}

func applyTemplateThresholds(inputs []extract.IssuePage, configJSON string) {
	var cfg seo.RuntimeConfig
	if json.Unmarshal([]byte(configJSON), &cfg) != nil {
		return
	}
	for i := range inputs {
		inputs[i].ReviewThreshold = templateThreshold(cfg.LocaleThresholds, inputs[i].URL, inputs[i].Lang)
	}
}

func localeProblem(row *seo.LocaleRow, level, reason string) {
	if !slices.Contains(row.Reasons, reason) {
		row.Reasons = append(row.Reasons, reason)
	}
	if level == "conflict" || row.Disposition == "consistent" || row.Disposition == "unknown" && level == "review" {
		row.Disposition = level
	}
}

func localeDiffers(a, b string) bool {
	if a == "" || b == "" || a == "und" || b == "und" || a == "x-default" || b == "x-default" {
		return false
	}
	x, err := language.Parse(a)
	if err != nil {
		return false
	}
	y, err := language.Parse(b)
	if err != nil {
		return false
	}
	xb, xs, xr := x.Raw()
	yb, ys, yr := y.Raw()
	return xb != yb || xs.String() != "Zzzz" && ys.String() != "Zzzz" && xs != ys || xr.String() != "ZZ" && yr.String() != "ZZ" && xr != yr
}

// LocaleAudit uses only the original run's documents, headers and sitemap
// declarations. No network request is issued to verify external alternates.
func LocaleAudit(configJSON string, pages []storage.SavedPage, attempts []storage.URLAttempt, indexing []seo.IndexingDecision, discovery *seo.Discovery) (*seo.LocaleAudit, error) {
	var cfg seo.RuntimeConfig
	if configJSON != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return nil, fmt.Errorf("decode locale settings: %w", err)
		}
	}
	audit := &seo.LocaleAudit{Profile: cfg.LocaleProfile, AcceptLanguage: cfg.AcceptLanguage}
	rows := map[string]*seo.LocaleRow{}
	get := func(key string) *seo.LocaleRow {
		if rows[key] == nil {
			unicodeURL := normalize.UnicodeURL(key)
			if unicodeURL == key {
				unicodeURL = ""
			}
			rows[key] = &seo.LocaleRow{URL: key, UnicodeURL: unicodeURL, Disposition: "consistent"}
		}
		return rows[key]
	}
	self := map[string]bool{}
	edges := map[string]map[string]bool{}
	labels := map[string]map[string]string{}
	add := func(key, source string, ref seo.HreflangReference) {
		row := get(key)
		canonical, valid, support := extract.LanguageTag(ref.Lang)
		alt := seo.LocaleAlternate{Source: source, Tag: ref.Lang, CanonicalTag: canonical, Valid: valid, Google: support}
		target, err := normalize.Normalize(ref.URL)
		if err != nil || target == "" {
			ref.Error = "invalid_target"
			target = ""
		}
		alt.URL = target
		if ref.Error != "" {
			alt.Reasons = append(alt.Reasons, ref.Error)
		}
		if !valid {
			alt.Reasons = append(alt.Reasons, "invalid_hreflang")
		} else if support == "unsupported" {
			alt.Reasons = append(alt.Reasons, "unsupported_google_hreflang")
		}
		if valid && ref.Error == "" {
			if labels[key] == nil {
				labels[key] = map[string]string{}
				edges[key] = map[string]bool{}
			}
			if old := labels[key][canonical]; old != "" && old != target {
				alt.Reasons = append(alt.Reasons, "conflicting_hreflang")
			}
			labels[key][canonical] = target
			if key == target {
				self[key] = true
			}
			if canonical != "x-default" {
				edges[key][target] = true
			}
		}
		row.Alternates = append(row.Alternates, alt)
	}
	for _, p := range pages {
		key := normalize.RedactURL(p.NormalizedURL)
		row := get(key)
		row.Declared = p.Lang
		row.Threshold = templateThreshold(cfg.LocaleThresholds, key, p.Lang)
		if p.Indexing != nil && p.Indexing.Locale != nil {
			loc := p.Indexing.Locale
			row.Direction, row.Script, row.Detected, row.Confidence = loc.Direction, loc.Script, loc.Detected, loc.Confidence
			row.Segmentation, row.Tokens = loc.Segmentation, loc.Tokens
			if loc.Segmentation == "whitespace" {
				row.Words = new(p.WordCount)
			}
		} else {
			row.Segmentation = "unknown"
			localeProblem(row, "unknown", "legacy_locale_evidence")
		}
		if _, valid, _ := extract.LanguageTag(row.Declared); row.Declared == "" {
			localeProblem(row, "review", "missing_html_lang")
		} else if !valid || strings.EqualFold(row.Declared, "x-default") {
			localeProblem(row, "conflict", "invalid_html_lang")
		}
		if row.Direction != "" && !slices.Contains([]string{"ltr", "rtl", "auto"}, row.Direction) {
			localeProblem(row, "conflict", "invalid_direction")
		}
		if (row.Script == "Arab" || row.Script == "Hebr") && row.Direction != "rtl" && row.Direction != "auto" {
			localeProblem(row, "review", "check_rtl_direction")
		}
		if localeDiffers(row.Declared, row.Detected) {
			localeProblem(row, "review", "check_detected_language")
		}
		refs, err := p.HreflangReferences()
		if err != nil {
			return nil, fmt.Errorf("decode language alternates for page %d: %w", p.ID, err)
		}
		for _, ref := range refs {
			add(key, "html", ref)
		}
	}
	redirects, broken, headers := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, a := range attempts {
		key := normalize.RedactURL(a.NormalizedURL)
		if a.RedirectStatus() != 0 {
			redirects[key] = true
		}
		if a.StatusCode != nil && *a.StatusCode >= 400 && !seo.RetryLater(*a.StatusCode, a.ErrorType) && !seo.AsksForAccess(*a.StatusCode) || seo.AttemptStatus(a.ErrorType).IsRedirectFailure() {
			broken[key] = true
		}
		if _, ok := terminalDirectives(a); !ok {
			continue
		}
		last := a.Hops[len(a.Hops)-1]
		key, err := normalize.Normalize(last.RequestURL)
		if err != nil || headers[key] {
			continue
		}
		headers[key] = true
		match := false
		for _, field := range last.ContentLanguage {
			row := get(key)
			for _, v := range strings.Split(field, ",") {
				tag := strings.TrimSpace(v)
				row.ContentLanguage = append(row.ContentLanguage, tag)
				if _, ok, _ := extract.LanguageTag(tag); !ok || strings.EqualFold(tag, "x-default") {
					localeProblem(row, "conflict", "invalid_content_language")
				}
				match = match || !localeDiffers(tag, row.Declared)
			}
		}
		if !match && len(last.ContentLanguage) > 0 {
			localeProblem(get(key), "review", "check_content_language")
		}
		for _, ref := range extract.HTTPAlternates(key, last.Links) {
			add(key, "http", ref)
		}
	}
	if discovery != nil {
		for _, m := range discovery.Memberships {
			for _, ref := range m.Alternates {
				if m.ReadURL != "" {
					ref.URL = cmp.Or(normalize.SecureKey(m.ReadURL, ref.URL), ref.URL)
				}
				add(m.Page(), "sitemap", ref)
			}
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	fetched, noindex, canonical := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, d := range indexing {
		fetched[d.URL] = d.Crawl == "fetched"
		noindex[d.URL] = d.Index == "restricted"
		if target, conflict := extract.UniqueCanonical(d.Canonicals); conflict {
			canonical[d.URL] = "conflict"
		} else if target != "" {
			canonical[d.URL], _ = normalize.Normalize(target)
		}
	}
	// Fingerprint sorted, non-fallback label maps once. Equal-sized sets
	// can still refer to different regions or destinations.
	fingerprints := map[string][32]byte{}
	for key, values := range labels {
		delete(values, "x-default")
		data, _ := json.Marshal(values)
		fingerprints[key] = sha256.Sum256(data)
	}
	partial := discovery != nil && discovery.Partial
	for key, row := range rows {
		if len(edges[key]) > 0 && !self[key] {
			if partial || !fetched[key] || !headers[key] {
				localeProblem(row, "unknown", "self_unverified")
			} else {
				localeProblem(row, "conflict", "missing_self")
			}
		}
		if !fetched[key] {
			localeProblem(row, "unknown", "source_unobserved")
		}
		for i := range row.Alternates {
			a := &row.Alternates[i]
			target := a.URL
			unknown := false
			if target != "" {
				switch {
				case redirects[target]:
					a.Reasons = append(a.Reasons, "alternate_redirect")
				case broken[target]:
					a.Reasons = append(a.Reasons, "alternate_broken")
				case !fetched[target]:
					unknown = true
				case noindex[target]:
					a.Reasons = append(a.Reasons, "alternate_noindex")
				case canonical[target] != "" && canonical[target] != target:
					a.Reasons = append(a.Reasons, "alternate_canonical_conflict")
				}
				if target == key {
					a.Reciprocal = "self"
				} else if a.CanonicalTag == "x-default" {
					a.Reciprocal = "optional"
				} else if edges[target][key] {
					a.Reciprocal = "present"
				} else if unknown || discovery != nil && discovery.Partial {
					a.Reciprocal = "unknown"
					unknown = true
				} else if fetched[target] && headers[target] {
					a.Reciprocal = "missing"
					a.Reasons = append(a.Reasons, "missing_return")
				} else {
					a.Reciprocal = "unknown"
					unknown = true
				}
				if other := rows[target]; other != nil && fetched[target] && localeDiffers(a.CanonicalTag, other.Declared) {
					a.Reasons = append(a.Reasons, "target_language_mismatch")
				}
				if target != key && a.CanonicalTag != "x-default" && fetched[target] && edges[target][key] && !partial && fingerprints[key] != fingerprints[target] {
					if len(labels[key]) > len(labels[target]) {
						a.Reasons = append(a.Reasons, "missing_cluster_variant")
					} else if len(labels[key]) == len(labels[target]) {
						a.Reasons = append(a.Reasons, "cluster_disagreement")
					}
				}
			}
			for _, reason := range a.Reasons {
				level := "conflict"
				if reason == "target_language_mismatch" || reason == "missing_cluster_variant" || reason == "cluster_disagreement" {
					level = "review"
				}
				localeProblem(row, level, reason)
			}
			if unknown {
				a.Reasons = append(a.Reasons, "alternate_unverified")
				localeProblem(row, "unknown", "alternate_unverified")
			}
		}
		audit.Rows = append(audit.Rows, *row)
	}
	sort.Slice(audit.Rows, func(i, j int) bool {
		a, b := audit.Rows[i], audit.Rows[j]
		rank := func(s string) int {
			switch s {
			case "conflict":
				return 0
			case "review":
				return 1
			case "unknown":
				return 2
			}
			return 3
		}
		if a.Disposition != b.Disposition {
			return rank(a.Disposition) < rank(b.Disposition)
		}
		return a.URL < b.URL
	})
	audit.Recount()
	return audit, nil
}

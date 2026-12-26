package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const MaxProfileBytes = 256 << 10

var (
	profileID        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	profileType      = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,63}$`)
	profileHostLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	profileChecks    = []string{"title", "description", "single_h1", "canonical", "locale", "alternates", "snippet", "entity_types", "visible_fields", "link_targets", "rendered_content", "initial_axe", "mobile_vitals", "permanent_redirect"}
	profileFields    = []string{"name", "headline", "identifier", "sku", "price", "priceCurrency", "unitText", "availability", "datePublished", "dateModified"}
)

func ParseProfile(raw []byte) (*seo.SiteProfile, error) {
	if len(raw) > MaxProfileBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("profile requires at most 256 KiB of UTF-8 JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := checkJSONValue(dec, 0); err != nil || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("profile requires a single object, unique lowercase keys and no nulls")
	}
	// Empty optional keys must not bypass mutually exclusive selectors
	// or the requirement to declare evidence only for applicable checks.
	dec = json.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid profile JSON")
		}
		if s, ok := token.(string); ok && strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("profile strings must not be empty")
		}
	}
	var p seo.SiteProfile
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("invalid profile fields: %w", err)
	}
	if err := ValidateProfile(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// ValidateProfileDate applies the half-open validity interval. The caller
// chooses a date explicitly so replay never depends on today's clock.
func ValidateProfileDate(p *seo.SiteProfile, asOf string) error {
	if p == nil || !profileDate(asOf) || !profileDate(p.Effective) || !profileDate(p.Expires) || p.Effective >= p.Expires {
		return fmt.Errorf("profile requires valid effective, expiry and review dates")
	}
	if asOf < p.Effective {
		return fmt.Errorf("profile %s does not take effect until %s", p.ID, p.Effective)
	}
	if asOf >= p.Expires {
		return fmt.Errorf("profile %s expired on %s", p.ID, p.Expires)
	}
	return nil
}

func profileDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func profileLabel(s string, limit int) bool {
	lower := strings.ToLower(s)
	return releaseLabel(s, limit) && s == strings.TrimSpace(s) && !strings.ContainsAny(s, "<>") && !strings.Contains(s, "://") && !strings.Contains(lower, "javascript:") && !strings.HasPrefix(lower, "data:")
}

// ValidHTTPSOrigin requires one canonical HTTPS spelling. An origin
// supplied for an offline comparison never changes the crawl's scope.
func ValidHTTPSOrigin(raw string) bool {
	if len(raw) > 267 || !strings.HasPrefix(raw, "https://") || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return false
	}
	origin, err := ReleaseOrigin(raw)
	if err != nil || origin != raw {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path != "" || strings.HasPrefix(u.Port(), "0") || len(u.Hostname()) > 253 {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return ip.String() == u.Hostname()
	}
	for _, label := range strings.Split(u.Hostname(), ".") {
		if !profileHostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// Paths use the same escaped bytes as the crawler's URL identity. Prefixes
// never include queries. Exact paths preserve query order and trailing slash.
func profilePath(raw string, prefix bool) (string, error) {
	if len(raw) > 2048 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "# \\<>*\t\r\n") || prefix && strings.Contains(raw, "?") || normalize.RedactURL(raw) != raw {
		return "", fmt.Errorf("expected a non-sensitive root-relative literal path")
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || strings.Contains(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 || strings.HasPrefix(u.Path, "//") {
		return "", fmt.Errorf("invalid path")
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return "", fmt.Errorf("path contains a dot segment")
		}
	}
	key, err := normalize.Normalize(raw)
	if err != nil || len(key) > 2048 || !strings.HasPrefix(key, "/") || prefix && strings.HasSuffix(key, "//") {
		return "", fmt.Errorf("invalid encoded path")
	}
	return key, nil
}

// ProfileTemplateFor is deterministic across file order. An exact path wins,
// then the longest complete segment prefix, ignoring the query for prefixes.
func ProfileTemplateFor(p *seo.SiteProfile, path string) *seo.ProfileTemplate {
	plain, _, _ := strings.Cut(path, "?")
	var best *seo.ProfileTemplate
	depth := -1
	for i := range p.Templates {
		t := &p.Templates[i]
		if t.Path != "" {
			if t.Path == path {
				return t
			}
			continue
		}
		prefix := strings.TrimSuffix(t.Prefix, "/")
		if len(prefix) > depth && (plain == prefix || strings.HasPrefix(plain, prefix+"/")) {
			depth = len(prefix)
			best = t
		}
	}
	return best
}

// ValidateProfile canonicalizes supported paths and locale tags in place.
// No directives or names in the input can choose a function or executable.
func ValidateProfile(p *seo.SiteProfile) error {
	if p == nil || p.Version != 1 || !profileID.MatchString(p.ID) || !profileID.MatchString(p.Revision) || !profileLabel(p.Owner, 120) {
		return fmt.Errorf("profile requires version 1, id, revision and owner")
	}
	if !profileDate(p.Effective) || !profileDate(p.Expires) || p.Effective >= p.Expires {
		return fmt.Errorf("expected effective and expires dates in ascending YYYY-MM-DD order")
	}
	if p.CanonicalOrigin != "" && !ValidHTTPSOrigin(p.CanonicalOrigin) {
		return fmt.Errorf("canonical_origin requires a normalized HTTPS origin without path, credentials, query or fragment")
	}
	if len(p.Templates) < 1 || len(p.Templates) > 64 || len(p.Variants) > 256 || len(p.Exceptions) > 256 {
		return fmt.Errorf("profile requires 1–64 templates, at most 256 variants and 256 exceptions")
	}
	selectors := map[string]bool{}
	ids := map[string]bool{}
	for i := range p.Templates {
		t := &p.Templates[i]
		if !profileID.MatchString(t.ID) || ids[t.ID] {
			return fmt.Errorf("template %d requires a unique id", i+1)
		}
		ids[t.ID] = true
		if err := validateTemplate(t); err != nil {
			return fmt.Errorf("template %s: %w", t.ID, err)
		}
		key := "path " + t.Path
		if t.Prefix != "" {
			key = "prefix " + strings.TrimSuffix(t.Prefix, "/")
		}
		if selectors[key] {
			return fmt.Errorf("template %s repeats an existing selector", t.ID)
		}
		selectors[key] = true
	}
	for _, t := range p.Templates {
		if t.Intent != "redirect" {
			continue
		}
		dest := ProfileTemplateFor(p, t.Evidence.Destination)
		if dest == nil || dest.Intent != "public" {
			return fmt.Errorf("template %s requires a public destination template", t.ID)
		}
	}
	variants := map[string]bool{}
	for i := range p.Variants {
		v := &p.Variants[i]
		path, e1 := profilePath(v.Path, false)
		canonical, e2 := profilePath(v.Canonical, false)
		if e1 != nil || e2 != nil || path == canonical || variants[path] || !profileLabel(v.Reason, 500) {
			return fmt.Errorf("variant %d needs distinct paths, unique source and a reason", i+1)
		}
		v.Path, v.Canonical = path, canonical
		source, target := ProfileTemplateFor(p, path), ProfileTemplateFor(p, canonical)
		if source == nil || source.Intent != "public" || !slices.Contains(source.Checks, "canonical") || target == nil || target.Intent != "public" {
			return fmt.Errorf("variant %d requires a public canonical check and a public destination", i+1)
		}
		variants[path] = true
	}
	for _, v := range p.Variants {
		if variants[v.Canonical] {
			return fmt.Errorf("variant chains and cycles are unsupported")
		}
	}
	seen := map[[2]string]bool{}
	for i := range p.Exceptions {
		e := &p.Exceptions[i]
		path, err := profilePath(e.Path, false)
		key := [2]string{path, e.Check}
		t := ProfileTemplateFor(p, path)
		if err != nil || seen[key] || t == nil || !slices.Contains(t.Checks, e.Check) || e.Check == "permanent_redirect" || variants[path] && e.Check == "canonical" {
			return fmt.Errorf("exception %d requires one unique applicable, nonconflicting path and check", i+1)
		}
		if !profileLabel(e.Owner, 120) || !profileLabel(e.Reason, 500) || !profileDate(e.Expires) || e.Expires <= p.Effective || e.Expires > p.Expires {
			return fmt.Errorf("exception %d needs an owner, reason and expiry within the profile window", i+1)
		}
		e.Path = path
		seen[key] = true
	}
	return nil
}

func validateTemplate(t *seo.ProfileTemplate) error {
	if (t.Path == "") == (t.Prefix == "") {
		return fmt.Errorf("choose exactly one path or path_prefix")
	}
	var err error
	if t.Path != "" {
		t.Path, err = profilePath(t.Path, false)
	} else {
		t.Prefix, err = profilePath(t.Prefix, true)
	}
	if err != nil {
		return err
	}
	if !slices.Contains([]string{"public", "excluded", "redirect"}, t.Intent) || len(t.Checks) == 0 || len(t.Checks) > len(profileChecks) {
		return fmt.Errorf("invalid intent or number of checks")
	}
	check := map[string]bool{}
	for _, id := range t.Checks {
		if !slices.Contains(profileChecks, id) || check[id] {
			return fmt.Errorf("unknown or repeated check %q", id)
		}
		check[id] = true
	}
	if t.Intent == "redirect" {
		if t.Path == "" || !check["permanent_redirect"] || len(t.Checks) != 1 {
			return fmt.Errorf("redirect requires one exact path and only permanent_redirect")
		}
	} else if check["permanent_redirect"] {
		return fmt.Errorf("permanent_redirect requires redirect intent")
	}
	if t.Intent == "excluded" && (check["alternates"] || check["canonical"]) {
		return fmt.Errorf("excluded pages cannot require alternates or a preferred canonical")
	}
	if check["locale"] != (t.Locales != nil) || t.Locales != nil && (len(t.Locales) == 0 || len(t.Locales) > 32) || check["alternates"] && !check["locale"] {
		return fmt.Errorf("locale requires 1–32 locales, alternates also requires locale")
	}
	seen := map[string]bool{}
	for i, v := range t.Locales {
		tag, err := language.Parse(v)
		if err != nil || len(v) > 64 || strings.Contains(v, "_") || tag == language.Und || strings.EqualFold(v, "x-default") || seen[tag.String()] {
			return fmt.Errorf("unsupported or duplicate locale")
		}
		t.Locales[i] = tag.String()
		seen[tag.String()] = true
	}
	hasEvidence := check["entity_types"] || check["visible_fields"] || check["link_targets"] || check["snippet"] || check["permanent_redirect"]
	if hasEvidence != (t.Evidence != nil) {
		return fmt.Errorf("evidence required exactly for checks with expected values")
	}
	if !hasEvidence {
		return nil
	}
	e := t.Evidence
	if check["entity_types"] != (e.EntityTypes != nil) || check["visible_fields"] != (e.VisibleFields != nil) || check["link_targets"] != (e.LinkTargets != nil) || check["snippet"] != (e.Snippet != "") || check["permanent_redirect"] != (e.Destination != "") {
		return fmt.Errorf("expected evidence must match the selected checks")
	}
	if check["snippet"] && (!slices.Contains([]string{"unrestricted", "restricted"}, e.Snippet) || t.Intent == "excluded" && e.Snippet == "unrestricted") {
		return fmt.Errorf("invalid or conflicting snippet policy")
	}
	if check["permanent_redirect"] {
		e.Destination, err = profilePath(e.Destination, false)
		if err != nil || e.Destination == t.Path {
			return fmt.Errorf("need a distinct valid destination")
		}
	}
	for _, items := range [][]string{e.EntityTypes, e.VisibleFields, e.LinkTargets} {
		if items != nil && (len(items) == 0 || len(items) > 16) {
			return fmt.Errorf("evidence lists require 1–16 values")
		}
	}
	types := map[string]bool{}
	for _, typ := range e.EntityTypes {
		if !profileType.MatchString(typ) || types[typ] {
			return fmt.Errorf("entity_types requires unique local type names")
		}
		types[typ] = true
	}
	fields := map[string]bool{}
	for _, f := range e.VisibleFields {
		typ, key, _ := strings.Cut(f, ".")
		if !types[typ] || !slices.Contains(profileFields, key) || fields[f] {
			return fmt.Errorf("visible_fields requires unique supported Type.field names from entity_types")
		}
		fields[f] = true
	}
	links := map[string]bool{}
	for i, raw := range e.LinkTargets {
		path, err := profilePath(raw, false)
		if err != nil || links[path] || path == t.Path {
			return fmt.Errorf("invalid, repeated or self link target")
		}
		e.LinkTargets[i] = path
		links[path] = true
	}
	return nil
}

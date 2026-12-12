package analytics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	claimID      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	claimTerm    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)
	errClaimPlan = errors.New("expected one version 1 claim plan with unique known fields and no nulls")
)

// Reject duplicate keys before the typed decoder can silently discard an
// older approval, including collisions that differ only in case.
func claimJSON(d *json.Decoder, depth int) bool {
	if depth > 10 {
		return false
	}
	tok, err := d.Token()
	if err != nil || tok == nil {
		return false
	}
	open, ok := tok.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if open == '{' {
			k, err := d.Token()
			key, ok := k.(string)
			key = strings.ToLower(key)
			if err != nil || !ok || seen[key] {
				return false
			}
			seen[key] = true
		}
		if !claimJSON(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func claimText(s string, limit int) bool {
	return s != "" && len(s) <= limit && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}

// Root-relative inputs resolve at the recorded seed origin. Only supporting
// links and identifiers can refer to external websites. Nothing is fetched.
func claimURL(raw string, base *url.URL, external, identifier bool) (string, error) {
	bad := errors.New("invalid claim URL, origin or credential")
	if !claimText(raw, 2048) || strings.ContainsAny(raw, " \\") || strings.HasPrefix(raw, "//") || !identifier && strings.Contains(raw, "#") || strings.Contains(strings.ToLower(raw), "redacted-") {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", bad
	}
	if identifier && strings.HasPrefix(raw, "#") && u.Fragment != "" {
		return raw, nil
	}
	if !u.IsAbs() && !strings.HasPrefix(raw, "/") {
		return "", bad
	}
	normalize.PreserveEncodedPath(u)
	u = base.ResolveReference(u)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Port() == "0" {
		return "", bad
	}
	key, err := normalize.Normalize(u.String())
	if err != nil {
		return "", bad
	}
	canonical, err := url.Parse(key)
	if err != nil || !external && (base.Scheme != canonical.Scheme || base.Host != canonical.Host) {
		return "", bad
	}
	if identifier && u.Fragment != "" {
		key += "#" + u.EscapedFragment()
	}
	return key, nil
}

func validClaimDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// ParseClaimPlan bounds the number of passage scans across all requested runs.
// History must be in chronological order, checked against stored dates later.
func ParseClaimPlan(raw []byte, seed string) (seo.ClaimPlan, error) {
	var p seo.ClaimPlan
	if len(raw) > 1<<20 || !utf8.Valid(raw) || !claimJSON(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return p, errClaimPlan
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || p.Version != 1 || len(p.Claims) < 1 || len(p.Claims) > 64 || len(p.History) > 8 {
		return p, errClaimPlan
	}
	root, ok := httpURL(seed)
	if !ok {
		return p, errors.New("invalid claim audit origin")
	}
	host, err := normalize.HTTPHost(root)
	if err != nil {
		return p, errors.New("invalid claim audit host")
	}
	base := &url.URL{Scheme: root.Scheme, Host: host, Path: "/"}
	seenRuns := map[int64]bool{}
	for _, id := range p.History {
		if id < 1 || seenRuns[id] {
			return p, errors.New("claim history requires unique positive run IDs")
		}
		seenRuns[id] = true
	}
	seen := map[string]bool{}
	rows, checks := 0, 0
	for i := range p.Claims {
		c := &p.Claims[i]
		_, localeErr := language.Parse(c.Locale)
		if !claimID.MatchString(c.ID) || seen[c.ID] || localeErr != nil || !retrievalLocale.MatchString(c.Locale) || !claimText(c.Subject, 256) || !claimText(c.Owner, 128) || !claimText(c.Retest, 512) || len(c.URLs) < 1 || len(c.URLs) > 16 || len(c.Revisions) < 1 || len(c.Revisions) > 12 {
			return p, fmt.Errorf("claim %d requires unique id, subject, locale, owner, retest, URLs and dated revisions", i+1)
		}
		seen[c.ID] = true
		rows += (1 + len(p.History)) * len(c.URLs)
		checks += (1 + len(p.History)) * len(c.URLs) * len(c.Revisions)
		if rows > 512 || checks > 2048 {
			return p, errors.New("claim plan exceeds 512 page observations or 2048 revision checks")
		}
		seenURL := map[string]bool{}
		for j, s := range c.URLs {
			key, err := claimURL(s, base, false, false)
			if err != nil || seenURL[key] {
				return p, fmt.Errorf("claim %d requires unique URLs on the run origin without credentials or fragments", i+1)
			}
			c.URLs[j] = key
			seenURL[key] = true
		}
		for j := range c.Revisions {
			r := &c.Revisions[j]
			if !validClaimDate(r.From) || r.Until != "" && (!validClaimDate(r.Until) || r.Until <= r.From) || !claimText(r.Value, 512) {
				return p, fmt.Errorf("claim %d revision %d requires a valid date window and value", i+1, j+1)
			}
			if j > 0 {
				last := &c.Revisions[j-1]
				if last.From >= r.From || last.Until > r.From {
					return p, fmt.Errorf("claim %d revisions overlap or are out of order", i+1)
				}
				if last.Until == "" {
					last.Until = r.From
				}
			}
			for _, v := range []string{r.Unit, r.Method, r.Version, r.Qualifier} {
				if v != "" && !claimText(v, 512) {
					return p, fmt.Errorf("invalid phrase in claim %d", i+1)
				}
			}
			if r.Source != "" {
				if r.Source, err = claimURL(r.Source, base, true, false); err != nil {
					return p, fmt.Errorf("invalid evidence source for claim %d", i+1)
				}
			}
			if e := r.Entity; e != nil {
				if !claimTerm.MatchString(e.Type) || len(e.Fields) < 1 || len(e.Fields) > 12 {
					return p, fmt.Errorf("invalid entity selector for claim %d", i+1)
				}
				if e.ID != "" {
					if e.ID, err = claimURL(e.ID, base, true, true); err != nil {
						return p, fmt.Errorf("invalid entity ID in claim %d", i+1)
					}
				}
				for key, v := range e.Fields {
					if !claimTerm.MatchString(key) || !claimText(v, 512) {
						return p, fmt.Errorf("invalid entity field in claim %d", i+1)
					}
				}
			}
		}
	}
	return p, nil
}

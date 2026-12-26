// Package parity checks operator-supplied channel samples against a saved
// crawl. It performs no HTTP requests and does not interpret provider intent.
package parity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
)

type plan struct {
	Version int      `json:"version"`
	RunID   int64    `json:"run_id"`
	Records []record `json:"records"`
}

// Metadata deliberately excludes the body. Restricted or unverified text
// cannot be copied into a report by embedding a recording in its result.
type Metadata struct {
	Channel     string `json:"channel"`
	RecordedAt  string `json:"recorded_at"`
	Source      string `json:"source"`
	URL         string `json:"url"`
	Locale      string `json:"locale"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Status      int    `json:"status,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Canonical   string `json:"canonical,omitempty"`
	Vary        string `json:"vary,omitempty"`
	Query       string `json:"query,omitempty"`
	Rank        int    `json:"rank,omitempty"`
	Relation    string `json:"relation,omitempty"`
}
type record struct {
	Metadata
	Text string `json:"text,omitempty"`
}

var (
	errPlan      = errors.New("parity expects one v1 recording for this run, up to 4 MiB and 256 records, without duplicate, null or unknown fields")
	relationName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

func strictJSON(d *json.Decoder, depth int) bool {
	if depth > 3 {
		return false
	}
	t, err := d.Token()
	if err != nil || t == nil {
		return false
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	left := 256
	for d.More() {
		if left == 0 {
			return false
		}
		left--
		if delim == '{' {
			t, err := d.Token()
			key, ok := t.(string)
			if err != nil || !ok || key != strings.ToLower(key) || seen[key] {
				return false
			}
			seen[key] = true
		}
		if !strictJSON(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func checkedURL(raw string, base *url.URL) (string, error) {
	if raw == "" || len(raw) > 4096 || !utf8.ValidString(raw) || normalize.RedactURL(raw) != raw || strings.Contains(strings.ToLower(raw), "redacted-") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "#\\ \r\n\t") {
		return "", errPlan
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || !u.IsAbs() && !strings.HasPrefix(raw, "/") || strings.HasSuffix(u.Host, ":") {
		return "", errPlan
	}
	normalize.PreserveEncodedPath(u)
	u = base.ResolveReference(u)
	host, err := normalize.HTTPHost(u)
	if err != nil || host != base.Host || u.Scheme != base.Scheme {
		return "", errPlan
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", errPlan
		}
	}
	return normalize.Normalize(u.String())
}

func clean(s string, n int) bool {
	return len(s) <= n && strings.IndexFunc(s, unicode.IsControl) < 0 && normalize.Redact(s) == s
}

func parse(raw []byte, runID int64, base *url.URL) (plan, error) {
	var p plan
	if len(raw) > 4<<20 || !utf8.Valid(raw) || !strictJSON(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return p, errPlan
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || p.Version != 1 || p.RunID != runID || len(p.Records) == 0 || len(p.Records) > 256 {
		return p, errPlan
	}
	seen := map[[6]string]bool{}
	for i := range p.Records {
		r := &p.Records[i]
		bad := fmt.Errorf("parity record %d has invalid metadata, URL, channel fields or body", i+1)
		when, err := time.Parse(time.RFC3339, r.RecordedAt)
		if err != nil || r.Locale == "" || len(r.Locale) > 64 || strings.Contains(r.Locale, "_") {
			return p, bad
		}
		if _, err := language.Parse(r.Locale); err != nil {
			return p, bad
		}
		r.RecordedAt = when.UTC().Format(time.RFC3339Nano)
		for _, target := range []*string{&r.Source, &r.URL, &r.Canonical} {
			if target == &r.Canonical && *target == "" {
				continue
			}
			if *target, err = checkedURL(*target, base); err != nil {
				return p, bad
			}
		}
		if !clean(r.ContentType, 256) || !clean(r.Vary, 256) || !clean(r.Query, 512) || len(r.Text) > 32768 || normalize.Redact(r.Text) != r.Text || strings.IndexFunc(r.Text, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\r' && c != '\t' }) >= 0 {
			return p, bad
		}
		switch {
		case r.Unavailable:
			if r.Status != 0 || r.Text != "" || r.ContentType != "" || r.Canonical != "" || r.Vary != "" || r.Rank != 0 {
				return p, bad
			}
		case r.Status < 100 || r.Status > 599:
			return p, bad
		case r.Status == 200:
			if r.ContentType == "" || strings.TrimSpace(r.Text) == "" {
				return p, bad
			}
		default:
			if r.Text != "" {
				return p, bad
			}
		}
		key := [6]string{r.Channel, r.RecordedAt, r.Source, strings.ToLower(r.Locale), r.URL, r.Relation}
		switch r.Channel {
		case "markdown":
			if r.Query != "" || r.Rank != 0 || r.Relation != "" {
				return p, bad
			}
		case "search":
			if strings.TrimSpace(r.Query) == "" || r.Status == 200 && (r.Rank < 1 || r.Rank > 1000) || r.Status != 200 && r.Rank != 0 || r.Relation != "" || len(r.Text) > 4096 {
				return p, bad
			}
			key[4], key[5] = r.Query, strconv.Itoa(r.Rank)
		case "declaration":
			if !relationName.MatchString(r.Relation) || r.Query != "" || r.Rank != 0 || len(r.Text) > 4096 {
				return p, bad
			}
		default:
			return p, bad
		}
		if seen[key] {
			return p, fmt.Errorf("duplicate parity record %d", i+1)
		}
		seen[key] = true
	}
	return p, nil
}

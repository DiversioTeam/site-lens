package listings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/normalize"
)

type export struct {
	Version   int           `json:"version"`
	RunID     int64         `json:"run_id"`
	AsOf      string        `json:"as_of"`
	Owner     string        `json:"owner"`
	Providers []string      `json:"providers"`
	Branches  []branch      `json:"branches"`
	Listings  []observation `json:"listings"`
}
type branch struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Path           string   `json:"path"`
	Address        *address `json:"public_address,omitempty"`
	RequireWebsite bool     `json:"require_website,omitempty"`
}
type address struct {
	Street     string `json:"street"`
	Locality   string `json:"locality"`
	Region     string `json:"region,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	Country    string `json:"country"`
}
type observation struct {
	Branch       string   `json:"branch"`
	Provider     string   `json:"provider"`
	ObservedOn   string   `json:"observed_on"`
	Visibility   string   `json:"address_visibility"`
	Address      *address `json:"public_address,omitempty"`
	WebsiteState string   `json:"website_state"`
	Website      string   `json:"website_url,omitempty"`
	Phone        *bool    `json:"phone_present,omitempty"`
}

var branchID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func checkJSON(dec *json.Decoder, depth int) bool {
	item, err := dec.Token()
	if err != nil || item == nil || depth > 6 {
		return false
	}
	if v, ok := item.(string); ok {
		return strings.TrimSpace(v) != ""
	}
	delim, ok := item.(json.Delim)
	if !ok {
		return true
	}
	seen := map[string]bool{}
	for n := 0; dec.More(); n++ {
		if n >= 2000 {
			return false
		}
		if delim == '{' {
			raw, err := dec.Token()
			key, ok := raw.(string)
			if !ok || err != nil || strings.ToLower(key) != key || seen[key] {
				return false
			}
			seen[key] = true
		}
		if !checkJSON(dec, depth+1) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}

func parse(raw []byte, runID int64) (export, error) {
	var plan export
	invalid := errors.New("expected one v1 listing export up to 2 MiB with unique known fields and no nulls")
	if len(raw) > 2<<20 || !utf8.Valid(raw) || !checkJSON(json.NewDecoder(bytes.NewReader(raw)), 0) {
		return export{}, invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&plan) != nil || d.Decode(new(any)) != io.EOF || plan.Version != 1 || runID < 1 || plan.RunID != runID || plan.Listings == nil {
		return export{}, invalid
	}
	if len(plan.Branches) < 1 || len(plan.Branches) > 1000 || len(plan.Providers) < 1 || len(plan.Providers) > len(packs) || !label(plan.Owner, 120) {
		return export{}, errors.New("expected an owner, 1–1000 branches and selected provider packs")
	}
	if _, err := time.Parse(time.DateOnly, plan.AsOf); err != nil {
		return export{}, errors.New("as_of must be YYYY-MM-DD")
	}
	enabled := map[string]bool{}
	for _, provider := range plan.Providers {
		if _, ok := packs[provider]; !ok || enabled[provider] {
			return export{}, errors.New("unknown or duplicate provider pack")
		}
		enabled[provider] = true
	}
	kinds := map[string]string{}
	for i := range plan.Branches {
		b := &plan.Branches[i]
		if !branchID.MatchString(b.ID) || kinds[b.ID] != "" || !slices.Contains([]string{"storefront", "hybrid", "service_area"}, b.Kind) {
			return export{}, fmt.Errorf("branch %d requires a unique id and supported kind", i+1)
		}
		if b.Kind == "service_area" && b.Address != nil {
			return export{}, fmt.Errorf("branch %d must omit service-area street information", i+1)
		}
		if b.Kind != "service_area" && !validAddress(b.Address) {
			return export{}, fmt.Errorf("branch %d needs an approved public address", i+1)
		}
		u, err := url.ParseRequestURI(b.Path)
		if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(b.Path, "/") || strings.HasPrefix(u.Path, "//") || len(b.Path) > 2048 || !safeURL(b.Path) || strings.Contains("/"+u.Path+"/", "/../") || strings.Contains("/"+u.Path+"/", "/./") {
			return export{}, fmt.Errorf("invalid branch path at row %d", i+1)
		}
		b.Path, err = normalize.Normalize(b.Path)
		if err != nil {
			return export{}, fmt.Errorf("invalid branch path at row %d", i+1)
		}
		kinds[b.ID] = b.Kind
	}
	seen := map[[2]string]bool{}
	for i := range plan.Listings {
		o := &plan.Listings[i]
		key := [2]string{o.Branch, o.Provider}
		kind := kinds[o.Branch]
		if kind == "" || !enabled[o.Provider] || seen[key] {
			return export{}, fmt.Errorf("listing %d requires a known, unique branch and provider", i+1)
		}
		seen[key] = true
		if _, err := time.Parse(time.DateOnly, o.ObservedOn); err != nil || o.ObservedOn > plan.AsOf {
			return export{}, fmt.Errorf("listing %d requires a valid observed_on by as_of", i+1)
		}
		if !slices.Contains([]string{"public", "hidden", "unknown"}, o.Visibility) || o.Address != nil && (kind == "service_area" || o.Visibility != "public" || !validAddress(o.Address)) {
			return export{}, fmt.Errorf("listing %d requires explicit visibility and only public storefront addresses", i+1)
		}
		if !slices.Contains([]string{"present", "absent", "unknown"}, o.WebsiteState) || (o.WebsiteState == "present") != (o.Website != "") {
			return export{}, fmt.Errorf("listing %d requires website_url exactly when present", i+1)
		}
		if o.Website != "" {
			key, ok := websiteURL(o.Website)
			if !ok {
				return export{}, fmt.Errorf("invalid public website URL at listing %d", i+1)
			}
			o.Website = key
		}
	}
	return plan, nil
}

func label(v string, n int) bool {
	return v != "" && len(v) <= n && strings.TrimSpace(v) == v && strings.IndexFunc(v, unicode.IsControl) < 0 && !strings.ContainsAny(v, "<>") && !strings.Contains(v, "://") && normalize.Redact(v) == v
}

func validAddress(a *address) bool {
	if a == nil || !label(a.Street, 180) || !label(a.Locality, 120) || a.PostalCode != "" && !label(a.PostalCode, 32) || a.Region != "" && !label(a.Region, 120) || len(a.Country) != 2 || strings.ToUpper(a.Country) != a.Country {
		return false
	}
	r, err := language.ParseRegion(a.Country)
	return err == nil && r.IsCountry() && !r.IsPrivateUse()
}

func safeURL(s string) bool {
	return normalize.Redact(s) == s && !strings.ContainsAny(s, "# \\<>\t\n\r")
}

func websiteURL(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || u.User != nil || len(s) > 4096 || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" || strings.HasSuffix(u.Host, ":") || !safeURL(s) {
		return "", false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", false
		}
	}
	v, err := normalize.Normalize(s)
	return v, err == nil
}

// Package listings reviews owner-supplied exports against frozen local
// guidance and a saved crawl. It never queries or edits a listing service.
package listings

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/DiversioTeam/site-lens/internal/config"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
)

type Pack struct {
	Provider    string `json:"provider"`
	Version     string `json:"version"`
	Reviewed    string `json:"reviewed"`
	Effective   string `json:"effective"`
	Sunset      string `json:"sunset"`
	Source      string `json:"source"`
	Scope       string `json:"scope"`
	AddressRule string `json:"address_rule"`
	WebsiteRule string `json:"website_rule"`
	Status      string `json:"status"`
}

const (
	google = "google-business"
	apple  = "apple-business"
)

// Dates are local interpretation windows. They do not claim a provider
// changed its policy on these days. Never apply a pack past sunset.
var packs = map[string]Pack{
	google: {Provider: google, Version: "1", Reviewed: "2026-12-11", Effective: "2026-12-11", Sunset: "2027-06-11",
		Source:      "https://support.google.com/business/answer/3038177?hl=en",
		Scope:       "Storefronts, hybrid locations and service-area businesses",
		AddressRule: "Use an accurate public location for staffed customer premises. Hide the address for service-only branches.",
		WebsiteRule: "A branch phone or a representative branch website can provide contact information."},
	apple: {Provider: apple, Version: "1", Reviewed: "2026-12-11", Effective: "2026-12-11", Sunset: "2027-06-11",
		Source:      "https://support.apple.com/en-in/guide/business/abcbdc543423/1/web/1",
		Scope:       "Physical location place cards only",
		AddressRule: "Check the customer-facing address against the official website.",
		WebsiteRule: "Prefer a specific location URL when one is available."},
}

type Result struct {
	Version    int            `json:"version"`
	RunID      int64          `json:"run_id"`
	AsOf       string         `json:"as_of"`
	Owner      string         `json:"owner"`
	CrawlDate  string         `json:"crawl_date"`
	ExportHash string         `json:"export_sha256"`
	Packs      []Pack         `json:"packs"`
	Incomplete bool           `json:"incomplete"`
	Counts     map[string]int `json:"counts"`
	Rows       []Row          `json:"rows"`
}

type Row struct {
	Branch           string   `json:"branch"`
	Kind             string   `json:"kind"`
	Path             string   `json:"path"`
	Provider         string   `json:"provider"`
	ObservedOn       string   `json:"observed_on,omitempty"`
	PackStatus       string   `json:"pack_status"`
	Page             string   `json:"branch_page"`
	Address          string   `json:"address"`
	DifferentFields  []string `json:"different_fields,omitempty"`
	UnverifiedFields []string `json:"unverified_fields,omitempty"`
	Website          string   `json:"website"`
	State            string   `json:"state"`
	Incomplete       bool     `json:"incomplete"`
	Reasons          []string `json:"reasons,omitempty"`
}

// Review emits one row per declared branch and provider. Missing exports
// remain visible. No result contains a supplied postal address or phone.
func Review(snap report.RunSnapshot, raw []byte) (*Result, error) {
	plan, err := parse(raw, snap.RunID)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Seed string `json:"seed_url"`
	}
	if snap.ConfigJSON != "" && json.Unmarshal([]byte(snap.ConfigJSON), &cfg) != nil {
		return nil, fmt.Errorf("invalid listing run settings")
	}
	u, err := url.Parse(cmp.Or(cfg.Seed, snap.BaseURL))
	if err != nil || u.User != nil {
		return nil, fmt.Errorf("invalid listing origin")
	}
	base, err := config.ReleaseOrigin(u.Scheme + "://" + u.Host)
	if err != nil {
		return nil, fmt.Errorf("invalid listing origin")
	}
	// Keep explicit non-default ports and hosts separate. A followed HTTP
	// upgrade may place all saved pages on the same host's HTTPS origin.
	if u.Scheme == "http" && (u.Port() == "" || u.Port() == "80") {
		seed, _ := normalize.Normalize(cmp.Or(cfg.Seed, snap.BaseURL))
		upgraded := "https://" + strings.TrimPrefix(base, "http://")
		for _, attempt := range snap.Attempts {
			if attempt.URL == seed && attempt.StatusCode != nil && *attempt.StatusCode == 200 && strings.HasPrefix(attempt.FinalURL, upgraded+"/") {
				base = upgraded
				break
			}
		}
	}
	stamp := cmp.Or(snap.StartedAt, snap.CreatedAt)
	at, err := time.Parse(time.DateTime, stamp)
	if err != nil {
		at, err = time.Parse(time.RFC3339, stamp)
	}
	if err != nil {
		return nil, fmt.Errorf("missing listing crawl date")
	}
	a := &Result{Version: 1, RunID: snap.RunID, AsOf: plan.AsOf, Owner: plan.Owner, CrawlDate: at.UTC().Format(time.DateOnly), ExportHash: fmt.Sprintf("%x", sha256.Sum256(raw)), Counts: map[string]int{"match": 0, "review": 0, "unknown": 0}}
	if snap.State != "completed" || snap.CompletionReason != "exhausted" {
		a.Incomplete = true
	}
	for _, name := range plan.Providers {
		pack := packs[name]
		pack.Status = "active"
		if plan.AsOf < pack.Effective {
			pack.Status = "not_yet_effective"
		} else if plan.AsOf >= pack.Sunset {
			pack.Status = "sunset"
		}
		a.Packs = append(a.Packs, pack)
	}
	observations := map[[2]string]observation{}
	for _, r := range plan.Listings {
		observations[[2]string{r.Branch, r.Provider}] = r
	}
	pages := map[string]string{}
	if a.CrawlDate <= plan.AsOf {
		for _, p := range snap.Pages {
			mime, _, _ := strings.Cut(p.ContentType, ";")
			if p.StatusCode == 200 && (strings.EqualFold(mime, "text/html") || strings.EqualFold(mime, "application/xhtml+xml")) &&
				snap.Dispositions[p.URL] != "incomplete_body" && snap.Dispositions[p.URL] != "extraction_failed" {
				pages[p.URL] = "observed"
			}
		}
		for _, attempt := range snap.Attempts {
			if attempt.StatusCode != nil && *attempt.StatusCode >= 400 {
				pages[attempt.URL] = "http_error"
			} else if attempt.Redirected || attempt.FinalURL != "" && attempt.FinalURL != attempt.URL {
				pages[attempt.URL] = "redirect"
			}
		}
	}
	for _, b := range plan.Branches {
		key := base + b.Path
		for _, pack := range a.Packs {
			o := observations[[2]string{b.ID, pack.Provider}]
			r := Row{Branch: b.ID, Kind: b.Kind, Path: b.Path, Provider: pack.Provider, ObservedOn: o.ObservedOn, PackStatus: pack.Status,
				Page: cmp.Or(pages[key], "unobserved"), Address: "unknown", Website: "unknown", State: "match"}
			if r.PackStatus == "active" && o.ObservedOn != "" && o.ObservedOn < pack.Effective {
				r.PackStatus = "observation_predates_pack"
			}
			if r.PackStatus == "active" && pack.Provider == apple && b.Kind == "service_area" {
				r.PackStatus = "outside_scope"
			}
			if r.PackStatus != "active" {
				r.unknown(r.PackStatus)
			}
			if r.Page == "unobserved" {
				r.unknown("page_not_observed")
			} else if r.Page != "observed" {
				r.review("check_branch_page")
			}
			if o.ObservedOn == "" {
				r.unknown("listing_not_supplied")
			} else {
				r.checkAddress(b, o)
				r.checkWebsite(b, o, key)
			}
			if r.Incomplete {
				a.Incomplete = true
			}
			a.Rows = append(a.Rows, r)
			a.Counts[r.State]++
		}
	}
	return a, nil
}

func (r *Row) unknown(reason string) {
	r.Incomplete = true
	if r.State != "review" {
		r.State = "unknown"
	}
	r.Reasons = append(r.Reasons, reason)
}

func (r *Row) review(reason string) {
	r.State = "review"
	r.Reasons = append(r.Reasons, reason)
}

func (r *Row) checkAddress(b branch, o observation) {
	switch {
	case o.Visibility == "unknown":
		r.unknown("address_visibility_unknown")
	case b.Kind == "service_area":
		r.Address = o.Visibility
		if o.Visibility == "public" {
			r.review("review_service_address_exposure")
		}
	case o.Visibility == "hidden":
		r.Address = "hidden"
		r.review("public_branch_address_hidden")
	case o.Address == nil:
		r.unknown("address_not_supplied")
	default:
		r.Address = "match"
		r.DifferentFields, r.UnverifiedFields = compareAddress(*b.Address, *o.Address)
		if len(r.UnverifiedFields) > 0 {
			r.Address = "unknown"
			r.unknown("incomplete_public_address")
		}
		if len(r.DifferentFields) > 0 {
			r.Address = "different"
			r.review("check_public_address")
		}
	}
}

func (r *Row) checkWebsite(b branch, o observation, key string) {
	switch o.WebsiteState {
	case "present":
		r.Website = "match"
		if o.Website != key {
			r.Website = "different"
			r.review("check_branch_link")
		}
	case "absent":
		r.Website = "absent"
		switch {
		case b.RequireWebsite:
			r.review("owner_requires_website")
		case r.PackStatus == "active" && r.Provider == google:
			switch {
			case o.Phone == nil:
				r.unknown("contact_alternative_unknown")
			case !*o.Phone:
				r.review("no_recorded_contact_channel")
			default:
				r.Reasons = append(r.Reasons, "phone_alternative_reported")
			}
		default:
			r.Reasons = append(r.Reasons, "optional_website_absent")
		}
	default:
		r.unknown("website_presence_unknown")
	}
}

func compareAddress(a, b address) (different, unverified []string) {
	fold := func(s string) string { return norm.NFC.String(strings.Join(strings.Fields(s), " ")) }
	for _, f := range [][3]string{{"street", a.Street, b.Street}, {"locality", a.Locality, b.Locality}, {"region", a.Region, b.Region}, {"postal_code", a.PostalCode, b.PostalCode}, {"country", a.Country, b.Country}} {
		if (f[1] == "") != (f[2] == "") {
			unverified = append(unverified, f[0])
		} else if !strings.EqualFold(fold(f[1]), fold(f[2])) {
			different = append(different, f[0])
		}
	}
	return different, unverified
}

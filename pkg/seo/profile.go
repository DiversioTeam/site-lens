package seo

// SiteProfile describes an owner's expectations for the existing crawl
// scope. All selectors are origin-relative and all checks are built in.
type SiteProfile struct {
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Revision  string `json:"revision"`
	Owner     string `json:"owner"`
	Effective string `json:"effective"`
	Expires   string `json:"expires"`
	// CanonicalOrigin changes only the expected declaration on a preview.
	// It never selects a route or authorizes a request.
	CanonicalOrigin string             `json:"canonical_origin,omitempty"`
	Templates       []ProfileTemplate  `json:"templates"`
	Variants        []ProfileVariant   `json:"variants,omitempty"`
	Exceptions      []ProfileException `json:"exceptions,omitempty"`
}

type ProfileTemplate struct {
	ID       string           `json:"id"`
	Path     string           `json:"path,omitempty"`
	Prefix   string           `json:"path_prefix,omitempty"`
	Intent   string           `json:"intent"`
	Checks   []string         `json:"checks"`
	Locales  []string         `json:"locales,omitempty"`
	Evidence *ProfileEvidence `json:"evidence,omitempty"`
}

type ProfileEvidence struct {
	EntityTypes   []string `json:"entity_types,omitempty"`
	VisibleFields []string `json:"visible_fields,omitempty"`
	LinkTargets   []string `json:"link_targets,omitempty"`
	Snippet       string   `json:"snippet,omitempty"`
	Destination   string   `json:"destination,omitempty"`
}

type ProfileVariant struct {
	Path      string `json:"path"`
	Canonical string `json:"canonical"`
	Reason    string `json:"reason"`
}

type ProfileException struct {
	Path    string `json:"path"`
	Check   string `json:"check"`
	Owner   string `json:"owner"`
	Reason  string `json:"reason"`
	Expires string `json:"expires"`
}

type ProfileAudit struct {
	Version         int                `json:"version"`
	RunID           int64              `json:"run_id"`
	ProfileID       string             `json:"profile_id"`
	Revision        string             `json:"revision"`
	Owner           string             `json:"owner"`
	AsOf            string             `json:"as_of"`
	Effective       string             `json:"effective"`
	Expires         string             `json:"expires"`
	CanonicalOrigin string             `json:"canonical_origin,omitempty"`
	Status          string             `json:"status"`
	Incomplete      bool               `json:"incomplete"`
	Limitations     []string           `json:"limitations,omitempty"`
	Counts          map[string]int     `json:"counts"`
	Paths           int                `json:"matched_paths"`
	Expired         []ProfileException `json:"expired_exceptions,omitempty"`
	Rows            []ProfileCheck     `json:"rows"`
}

type ProfileCheck struct {
	Template  string            `json:"template"`
	Path      string            `json:"path"`
	Check     string            `json:"check"`
	Expected  string            `json:"expected"`
	Observed  string            `json:"observed"`
	State     string            `json:"state"`
	Owner     string            `json:"owner"`
	Reason    string            `json:"reason,omitempty"`
	Exception *ProfileException `json:"exception,omitempty"`
}

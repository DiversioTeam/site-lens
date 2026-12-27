package seo

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// ResponseHop is one outbound request in an ordered, attempt-local trace.
// The database links the trace to a logical attempt. Sequence starts at 1.
// ResolvedURL is the absolute destination of a Location response header.
type ResponseHop struct {
	Conditional      bool     `json:"conditional,omitempty"`
	RevalidatedFrom  int64    `json:"revalidated_from_run,omitempty"`
	InheritedHeaders []string `json:"inherited_headers,omitempty"`
	ContentLanguage  []string `json:"content_language,omitempty"`
	Sequence         int      `json:"sequence"`
	Parent           int      `json:"parent,omitempty"`
	Try              int      `json:"try"`
	RequestURL       string   `json:"request_url"`
	StatusCode       int      `json:"status_code,omitempty"`
	Location         string   `json:"location,omitempty"`
	ResolvedURL      string   `json:"resolved_url,omitempty"`
	ContentType      string   `json:"content_type,omitempty"`
	RobotsTags       []string `json:"x_robots_tag,omitempty"`
	Links            []string `json:"link,omitempty"`
	ElapsedMs        int64    `json:"elapsed_ms"`
	Truncated        bool     `json:"truncated,omitempty"`
	Termination      string   `json:"termination"`
}

// CrawlCoverage is the final disposition of the run's discovered URLs.
// Missing legacy evidence is never inferred from a later crawl.
type CrawlCoverage struct {
	NormalizationVersion string
	CompletionReason     string
	Dispositions         map[string]string
}

// RetryLater keeps temporary refusals separate from broken addresses.
func RetryLater(status int, kind string) bool {
	return status == 429 || AttemptStatus(kind) == AttemptRateLimited
}

// AsksForAccess reports an address that is there, but not for everyone. A
// members' area answers like this, and so does a site that turns programs away.
func AsksForAccess(status int) bool { return status == 401 || status == 403 }

// IsRedirectFailure distinguishes incomplete redirect chains from the
// intentionally unfollowed response of a no-follow crawl.
func (s AttemptStatus) IsRedirectFailure() bool {
	return s == AttemptRedirectLoop || s == AttemptRedirectLimit || s == AttemptInvalidRedirect
}

// CrawlProgress includes addresses taken off the queue before dispatch.
type CrawlProgress struct {
	Read, Saved, Waiting, NotAllowed, LeftOut int
	Reason                                    string
	Notices                                   []string
}

// NotFailed counts attempts without a page that are no fault of the address.
type NotFailed struct {
	Denied    int // robots.txt asks to stay away
	Elsewhere int // forwards to another site, which the crawl did not open
	Limited   int // cut short by a limit or setting of the crawl itself
	Later     int // the site asked for the request to come later
	Closed    int // needs a sign-in, or the site turned the crawl away
}

// Add counts one attempt by its error and its HTTP status.
func (n *NotFailed) Add(status AttemptStatus, code int, address string, hops []ResponseHop) {
	switch {
	case RetryLater(code, string(status)):
		n.Later++
	case status == AttemptRobotsDenied:
		n.Denied++
	case status == AttemptClientError && AsksForAccess(code):
		n.Closed++
	case status == AttemptBudgetExceeded, status == AttemptFileTooLarge, status == AttemptFilteredOut:
		n.Limited++
	case LeavesSite(status, address, hops):
		n.Elsewhere++
	}
}

// Failed returns the rest of all attempts without a page.
func (n NotFailed) Failed(all int) int { return max(0, all-n.Sum()) }

// Sum returns all attempts that count here.
func (n NotFailed) Sum() int { return n.Denied + n.Elsewhere + n.Limited + n.Later + n.Closed }

// Fails reports an attempt without a page that every list counts as failed. A
// redirect that the settings left alone is an answer.
func Fails(status AttemptStatus, code int, address string, hops []ResponseHop) bool {
	var not NotFailed
	not.Add(status, code, address, hops)
	return status != "" && status != AttemptSuccess && status != AttemptRedirect && not.Sum() == 0
}

// LeavesSite reports a redirect to another host or port that the crawl did not
// open. A move from HTTPS to HTTP has the same error, but stays on its host.
// An old run may not say where the redirect went. The crawl left the site then.
func LeavesSite(status AttemptStatus, address string, hops []ResponseHop) bool {
	if status != AttemptOutOfScope {
		return false
	}
	start, err := url.Parse(address)
	if err != nil {
		return false
	}
	for _, h := range slices.Backward(hops) {
		if h.StatusCode/100 == 3 && h.StatusCode != 304 {
			if from, err := url.Parse(h.RequestURL); err == nil && from.Hostname() != "" {
				start = from
			}
			next, err := url.Parse(h.ResolvedURL)
			return err == nil && next.Hostname() != "" && (!strings.EqualFold(next.Hostname(), start.Hostname()) || port(next) != port(start) && !(start.Scheme == "https" && next.Scheme == "http"))
		}
	}
	return true
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return map[string]string{"http": "80", "https": "443"}[u.Scheme]
}

func SummarizeCrawl(scheduled, read, saved int, reason string, dispositions map[string]string) CrawlProgress {
	p := CrawlProgress{Read: read, Saved: saved, Waiting: max(0, scheduled-read), Reason: reason}
	counts := map[string]int{}
	for _, d := range dispositions {
		counts[d]++
	}
	p.NotAllowed = counts["blocked"]
	p.LeftOut = counts["request_limit"]
	p.Waiting = max(0, p.Waiting-p.LeftOut)
	if p.LeftOut > 0 {
		noun := "addresses"
		if p.LeftOut == 1 {
			noun = "address"
		}
		p.Notices = append(p.Notices, fmt.Sprintf("%d %s left out because of the limit on requests. Check the request limits before starting a new crawl.", p.LeftOut, noun))
	}
	limited := p.LeftOut > 0 || counts["budget"] > 0 || p.Waiting > 0
	for _, limit := range []struct{ key, name, setting string }{
		{"session_limit", "session IDs in paths", "max_session_paths"},
		{"calendar_limit", "calendar pages", "max_calendar_pages"},
		{"query_family_limit", "query variants", "max_query_variants"},
		{"template_limit", "matching paths", "templates[].max_urls"},
	} {
		if n := counts[limit.key]; n > 0 {
			limited = true
			noun := "addresses"
			if n == 1 {
				noun = "address"
			}
			p.Notices = append(p.Notices, fmt.Sprintf("%d %s left out by the limit on %s (crawl.growth.%s). Raise the limit and start a new crawl to include more.", n, noun, limit.name, limit.setting))
		}
	}
	if n := counts["sign_in"]; n > 0 {
		limited = true
		note := fmt.Sprintf("%d addresses with sign-in parameters were left out. Start a new crawl to read them.", n)
		if n == 1 {
			note = "1 address with sign-in parameters was left out. Start a new crawl to read it."
		}
		p.Notices = append(p.Notices, note)
	}
	if reason == "exhausted" && limited {
		p.Reason = "budget"
	}
	return p
}

// ReadCount excludes refused and failed requests. A successful response
// need not produce a new HTML page (for example, a PDF).
func ReadCount(attempted, failed int) int { return max(0, attempted-failed) }

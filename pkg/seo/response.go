package seo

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

// IsRedirectFailure distinguishes incomplete redirect chains from the
// intentionally unfollowed response of a no-follow crawl.
func (s AttemptStatus) IsRedirectFailure() bool {
	return s == AttemptRedirectLoop || s == AttemptRedirectLimit || s == AttemptInvalidRedirect
}

// CrawlProgress includes addresses taken off the queue before dispatch.
type CrawlProgress struct {
	Read, Saved, Waiting int
	Reason               string
}

func SummarizeCrawl(scheduled, read, saved int, reason string, dispositions map[string]string) CrawlProgress {
	p := CrawlProgress{read, saved, max(0, scheduled-read), reason}
	if reason == "exhausted" {
		for _, d := range dispositions {
			if d == "budget" {
				p.Reason = "budget"
				break
			}
		}
		if p.Waiting > 0 {
			p.Reason = "budget"
		}
	}
	return p
}

package crawl

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// PriorDocument contains only the reusable facts for one direct retrieval.
// It never provides a replacement for a network error or a blocked URL.
type PriorDocument struct {
	RunID      int64
	Tag        string
	Headers    seo.ResponseHop
	Length     int64
	Extraction seo.PageExtraction
}

var strongETag = regexp.MustCompile(`^"[!#-~]{1,254}"$`)

// Restrict reuse to unpersonalized HTML responses whose varying headers are
// fixed by the crawler and the validated request profile.
func reusableTag(h http.Header) string {
	tags := h.Values("ETag")
	if len(tags) != 1 || !strongETag.MatchString(tags[0]) || len(h.Values("Set-Cookie")) > 0 || h.Get("Content-Range") != "" || IsAttachment(h) {
		return ""
	}
	for _, raw := range h.Values("Cache-Control") {
		for _, v := range strings.Split(strings.ToLower(raw), ",") {
			name, _, _ := strings.Cut(v, "=")
			switch strings.TrimSpace(name) {
			case "private", "no-store":
				return ""
			}
		}
	}
	for _, raw := range h.Values("Vary") {
		for _, v := range strings.Split(strings.ToLower(raw), ",") {
			switch strings.TrimSpace(v) {
			case "accept", "accept-language", "user-agent", "accept-encoding":
			default:
				return ""
			}
		}
	}
	return tags[0]
}

func (o *Orchestrator) fetchCandidate(ctx context.Context, raw, key string) (*FetchResult, error) {
	if a := o.scheduler.seedResult; a != nil && a.RawURL == raw {
		o.scheduler.seedResult = nil
		return a, nil
	}
	var prior *PriorDocument
	if o.config.RevalidateRunID > 0 && o.renderer == nil && !unsafeCheckpointValue(raw) {
		var err error
		prior, err = o.store.PriorDocument(ctx, o.config.RevalidateRunID, key)
		if err != nil {
			return nil, fmt.Errorf("read validation source: %w", err)
		}
		if prior != nil && (prior.RunID != o.config.RevalidateRunID || !strongETag.MatchString(prior.Tag) || prior.Headers.RequestURL != raw || prior.Headers.StatusCode != 200 || prior.Headers.Truncated || !isHTMLContent(prior.Headers.ContentType)) {
			prior = nil
		}
	}
	return o.fetcher.fetch(ctx, raw, prior), nil
}

// Update each captured representation field only if the 304 supplied it.
// The wire status and source run remain visible independently from the
// successful representation used by extraction and rule evaluation.
func applyValidatedDocument(r *FetchResult, hop *seo.ResponseHop, prior *PriorDocument) {
	hop.RevalidatedFrom = prior.RunID
	hop.Termination = "revalidated"
	if hop.ContentType == "" {
		hop.ContentType = prior.Headers.ContentType
		hop.InheritedHeaders = append(hop.InheritedHeaders, "content-type")
	}
	inherit := func(name string, out *[]string, old []string) {
		if len(*out) == 0 && len(old) > 0 {
			*out = old
			hop.InheritedHeaders = append(hop.InheritedHeaders, name)
		}
	}
	inherit("content-language", &hop.ContentLanguage, prior.Headers.ContentLanguage)
	inherit("link", &hop.Links, prior.Headers.Links)
	inherit("x-robots-tag", &hop.RobotsTags, prior.Headers.RobotsTags)
	r.Status, r.StatusCode = seo.AttemptSuccess, http.StatusOK
	r.ContentLength, r.ContentType = prior.Length, hop.ContentType
	r.Reused = &prior.Extraction
}

func (o *Orchestrator) captureValidator(ctx context.Context, id int64, key string, r *FetchResult, doc seo.PageExtraction) error {
	if unsafeCheckpointValue(doc.ContentSignals.RefreshURL) || !o.config.CaptureValidators || r.Validator == "" || r.StatusCode != 200 || len(r.Hops) != 1 || unsafeCheckpointValue(r.FinalURL) || doc.Passages == nil {
		return nil
	}
	// The link table stores normalized targets. Never reissue a comparison
	// key if doing so could alter the original request spelling or credentials.
	for _, link := range doc.Links {
		normalized, err := normalize.Normalize(link.URL)
		if err != nil || unsafeCheckpointValue(link.URL) || normalized != link.URL {
			return nil
		}
	}
	h := r.Hops[0]
	h.StatusCode, h.Termination = 200, string(seo.AttemptSuccess)
	h.Conditional, h.RevalidatedFrom, h.InheritedHeaders = false, 0, nil
	return o.store.SaveValidator(ctx, id, key, r.Validator, h)
}

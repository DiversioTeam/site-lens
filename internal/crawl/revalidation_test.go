package crawl

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const validationURL = "https://fixture.example/catalog"
const validationTag = `"saved-entity-tag"`

func validationPrior() *PriorDocument {
	return &PriorDocument{
		RunID: 11, Tag: validationTag, Length: 1234,
		Headers:    seo.ResponseHop{RequestURL: validationURL, ContentType: "text/html", StatusCode: 200, RobotsTags: []string{"index"}, ContentLanguage: []string{"fr"}, Links: []string{`</catalog>; rel="canonical"`}},
		Extraction: seo.PageExtraction{Title: "Stored page"},
	}
}

func validationResponse(req *http.Request, status int) *http.Response {
	h := http.Header{}
	h.Set("ETag", validationTag)
	resp := &http.Response{StatusCode: status, Header: h, Request: req, Body: http.NoBody}
	if status == 200 {
		resp.Header.Set("Content-Type", "text/html")
		resp.Header.Set("ETag", `"new-tag"`)
		resp.Body = io.NopCloser(strings.NewReader("<h1>Current page</h1>"))
	}
	return resp
}

// Model network responses while retaining the production request policy,
// budget accounting and retry loop. The test's clock advances virtually.
func validationFetch(t *testing.T, prior *PriorDocument, maxRequests int, next func(int, *http.Request) (*http.Response, error)) (*FetchResult, []string) {
	t.Helper()
	var conditions []string
	s := NewScheduler(seo.RuntimeConfig{SeedURL: validationURL, MaxRequests: maxRequests}, nil)
	f := NewFetcher(FetcherConfig{Retries: 2, MaxFileSize: 4096})
	f.client.Transport = s.PageTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		conditions = append(conditions, req.Header.Get("If-None-Match"))
		return next(len(conditions), req)
	}))
	r := f.fetch(t.Context(), validationURL, prior)
	if s.policy.remaining != maxRequests-len(conditions) {
		t.Fatalf("request count drift: %d left after %d calls", s.policy.remaining, len(conditions))
	}
	return r, conditions
}

func TestValidationRejectionSurvivesTransientRetry(t *testing.T) {
	for _, failure := range []string{"service_unavailable", "network_error"} {
		t.Run(failure, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				prior := validationPrior()
				r, calls := validationFetch(t, prior, 3, func(i int, req *http.Request) (*http.Response, error) {
					switch i {
					case 1:
						resp := validationResponse(req, 304)
						resp.Header.Set("ETag", `"different"`)
						return resp, nil
					case 2:
						if failure == "network_error" {
							return nil, errors.New("temporary failure")
						}
						return validationResponse(req, 503), nil
					default:
						if req.Header.Get("If-None-Match") != "" {
							return validationResponse(req, 304), nil
						}
						return validationResponse(req, 200), nil
					}
				})
				if !slices.Equal(calls, []string{validationTag, "", ""}) || !r.IsHTML() || r.Reused != nil || string(r.Body) != "<h1>Current page</h1>" || r.Validator != `"new-tag"` {
					t.Fatalf("retry reused a discarded validator: calls=%v result=%+v", calls, r)
				}
				if len(r.Hops) != 3 || r.Hops[0].Termination != "validation_retry" || !r.Hops[0].Conditional || r.Hops[1].Conditional || r.Hops[2].Conditional || r.Hops[2].Try != 2 || r.Hops[2].Parent != 2 || prior.Tag != validationTag {
					t.Fatalf("bad hop provenance: %+v", r.Hops)
				}
			})
		})
	}
}

func TestValidationDeclinesAmbiguousOrPrivate304(t *testing.T) {
	for _, tc := range []struct{ name, key, value string }{
		{"missing", "ETag", ""}, {"weak", "ETag", `W/"weak"`}, {"mixed", "ETag", `"new","old"`},
		{"private", "Cache-Control", `max-age=30, Private="Set-Cookie"`}, {"no store", "Cache-Control", "NO-STORE"},
		{"personalized", "Set-Cookie", "visitor=private-cookie"}, {"vary", "Vary", "Accept, Cookie"}, {"vary star", "Vary", "*"},
		{"new format", "Content-Type", "application/pdf"}, {"redirect", "Location", "/other"}, {"partial", "Content-Range", "bytes 0-7/20"}, {"download", "Content-Disposition", "attachment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, calls := validationFetch(t, validationPrior(), 2, func(i int, req *http.Request) (*http.Response, error) {
				if i == 1 {
					resp := validationResponse(req, 304)
					resp.Header.Set(tc.key, tc.value)
					resp.Header.Set("X-Robots-Tag", "noindex")
					return resp, nil
				}
				return validationResponse(req, 200), nil
			})
			if !slices.Equal(calls, []string{validationTag, ""}) || !r.IsHTML() || r.Reused != nil || len(r.Hops) != 2 || len(r.Hops[1].RobotsTags) != 0 || len(r.Hops[1].InheritedHeaders) != 0 {
				t.Fatalf("unsafe reuse or stale header: calls=%v result=%+v", calls, r)
			}
			raw, err := json.Marshal(r)
			if err != nil || strings.Contains(string(raw), "saved-entity-tag") || strings.Contains(string(raw), "private-cookie") || strings.Contains(string(raw), "new-tag") {
				t.Fatal("serialized private validator material")
			}
		})
	}
}

func TestValidationUnsolicited304RemainsUnknown(t *testing.T) {
	for _, prior := range []*PriorDocument{nil, validationPrior()} {
		r, calls := validationFetch(t, prior, 2, func(i int, req *http.Request) (*http.Response, error) {
			resp := validationResponse(req, 304)
			if i == 1 && prior != nil {
				resp.Header.Set("Cache-Control", "no-store")
			}
			return resp, nil
		})
		want := []string{""}
		if prior != nil {
			want = []string{validationTag, ""}
		}
		if !slices.Equal(calls, want) || r.Status != seo.AttemptUnusable304 || r.Reused != nil || r.IsHTML() || r.Hops[len(r.Hops)-1].RevalidatedFrom != 0 {
			t.Fatalf("accepted unconditional 304: %v, %+v", calls, r)
		}
	}
}

func TestValidationRetryBudgetStopsWithoutPriorFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, n := range []int{1, 2} {
			r, calls := validationFetch(t, validationPrior(), n, func(i int, req *http.Request) (*http.Response, error) {
				if i > 1 {
					return validationResponse(req, 503), nil
				}
				resp := validationResponse(req, 304)
				resp.Header.Set("ETag", `"mismatch"`)
				return resp, nil
			})
			if len(calls) != n || len(r.Hops) != n+1 || r.Status != seo.AttemptBudgetExceeded || r.Reused != nil || r.IsHTML() || r.Validator != "" || r.StatusCode != 0 || r.Hops[n].Conditional {
				t.Fatalf("fallback escaped its budget or retained cached evidence: %v %+v", calls, r)
			}
		}
	})
}

func TestValidationCurrentHeadersReplacePrior(t *testing.T) {
	prior := validationPrior()
	r, calls := validationFetch(t, prior, 1, func(_ int, req *http.Request) (*http.Response, error) {
		resp := validationResponse(req, 304)
		resp.Header.Set("X-Robots-Tag", "noindex")
		resp.Header.Set("Content-Language", "en")
		return resp, nil
	})
	if !slices.Equal(calls, []string{validationTag}) || !r.IsHTML() || r.Reused != &prior.Extraction || r.StatusCode != 200 || r.ContentLength != prior.Length || len(r.Hops) != 1 {
		t.Fatalf("valid strong response not reused: %v %+v", calls, r)
	}
	h := r.Hops[0]
	if h.StatusCode != 304 || h.RevalidatedFrom != prior.RunID || !slices.Equal(h.InheritedHeaders, []string{"content-type", "link"}) || !slices.Equal(h.RobotsTags, []string{"noindex"}) || !slices.Equal(h.ContentLanguage, []string{"en"}) || !slices.Equal(h.Links, prior.Headers.Links) {
		t.Fatalf("wrong header provenance: %+v", h)
	}
}

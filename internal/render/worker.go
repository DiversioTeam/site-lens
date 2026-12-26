package render

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/extract"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

const (
	protocol          = 1
	browserVersion    = "160.0.8195.19"
	playwrightVersion = "1.66.0"
	maxDocument       = 4 << 20
	maxAsset          = 2 << 20
)

type startMessage struct {
	Version     int            `json:"version"`
	Plan        seo.RenderPlan `json:"plan"`
	URL         string         `json:"url"`
	Source      []byte         `json:"source"`
	ContentType string         `json:"content_type"`
	CSP         []string       `json:"csp,omitempty"`
}
type workerMessage struct {
	Version     int          `json:"version"`
	Kind        string       `json:"kind"`
	ID          int          `json:"id"`
	URL         string       `json:"url"`
	Resource    string       `json:"resource"`
	Browser     string       `json:"browser"`
	Playwright  string       `json:"playwright"`
	DOM         []byte       `json:"dom"`
	Reason      string       `json:"reason"`
	Diagnostics []string     `json:"diagnostics"`
	Axe         *seo.AxeScan `json:"axe"`
}
type assetReply struct {
	ID          int    `json:"id"`
	ContentType string `json:"content_type,omitempty"`
	Body        []byte `json:"body,omitempty"`
	Allowed     bool   `json:"allowed"`
	NoSniff     bool   `json:"nosniff,omitempty"`
	Limited     bool   `json:"limited,omitempty"`
}

func (r *Runner) Observe(parent context.Context, f *crawl.FetchResult, raw seo.PageExtraction) *seo.RenderObservation {
	u, err := url.Parse(f.FinalURL)
	if err != nil || r.remaining <= 0 || !selected(u, r.plan.Prefixes) {
		return nil
	}
	r.remaining--
	key, err := normalize.Normalize(f.FinalURL)
	if err != nil {
		return nil
	}
	o := &seo.RenderObservation{Version: protocol, URL: key, Status: "unknown", Reason: "worker_unavailable", Before: signals(raw, f.Body)}
	if f.Attachment {
		o.Reason = "attachment"
		return o
	}
	if r.worker == "" {
		return o
	}
	if stat, err := os.Stat(r.worker); err != nil || !stat.Mode().IsRegular() {
		return o
	}
	if len(f.Body) > maxDocument {
		o.Reason = "document_limit"
		return o
	}
	if u.User != nil || normalize.RedactURL(f.FinalURL) != f.FinalURL {
		o.Reason = "sensitive_url"
		return o
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(r.plan.TimeoutMS)*time.Millisecond)
	defer cancel()
	msg, err := r.exchange(ctx, startMessage{Version: protocol, Plan: r.plan, URL: f.FinalURL, Source: f.Body, ContentType: f.DocumentType, CSP: f.CSP}, o)
	switch {
	case ctx.Err() != nil:
		o.Reason = "timeout"
		return o
	case err != nil:
		if !errors.Is(err, exec.ErrNotFound) {
			o.Reason = "worker_failure"
		}
		return o
	case msg.Kind == "error":
		if slices.Contains([]string{"timeout", "document_limit", "worker_unavailable", "version_mismatch", "navigation_blocked", "worker_failure"}, msg.Reason) {
			o.Reason = msg.Reason
		} else {
			o.Reason = "invalid_response"
		}
		return o
	case msg.Playwright != playwrightVersion || msg.Browser != browserVersion:
		o.Reason = "version_mismatch"
		return o
	case len(msg.DOM) == 0 || len(msg.DOM) > maxDocument:
		o.Reason = "invalid_response"
		return o
	}
	o.Browser, o.Playwright = msg.Browser, msg.Playwright
	for _, d := range msg.Diagnostics {
		if !slices.Contains([]string{"consent_overlay", "hydration_error", "script_error", "dependency_unavailable", "axe_unavailable", "blocked_action", "resource_limit", "navigation_blocked"}, d) {
			o.Reason = "invalid_response"
			return o
		}
		if !slices.Contains(o.Diagnostics, d) {
			o.Diagnostics = append(o.Diagnostics, d)
		}
	}
	slices.Sort(o.Diagnostics)
	doc, err := extract.NewHTMLExtractor().Extract(ctx, f.FinalURL, msg.DOM)
	if err != nil {
		o.Reason = "extraction_failed"
		return o
	}
	after := signals(doc, msg.DOM)
	o.After = &after
	compare(o)
	if r.plan.Axe {
		if msg.Axe != nil && msg.Axe.State == "initial" && analytics.ValidateAxeScan(*msg.Axe) == nil {
			msg.Axe.URL = key
			o.Axe = msg.Axe
		} else if !slices.Contains(o.Diagnostics, "axe_unavailable") {
			o.Diagnostics = append(o.Diagnostics, "axe_unavailable")
		}
	}
	return o
}

// Start an isolated process for one selected page. Only an explicit CLI
// option can supply the worker path. Never expose the caller's credentials,
// Node startup hooks, browser profile directory or proxy environment.
func (r *Runner) exchange(ctx context.Context, job startMessage, o *seo.RenderObservation) (workerMessage, error) {
	var none workerMessage
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", r.worker)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	for _, name := range []string{"HOME", "TMPDIR", "PLAYWRIGHT_BROWSERS_PATH", "SystemRoot"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return none, err
	}
	defer in.Close()
	// EOF lets the worker close Chromium and its temporary profile. Still
	// bound shutdown if the worker stops responding to the protocol.
	cmd.Cancel = in.Close
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return none, err
	}
	defer out.Close()
	// Do not copy console messages, stack traces or raw DOM to the terminal.
	cmd.Stderr = nil
	if err = cmd.Start(); err != nil {
		return none, err
	}
	defer func() {
		cancel()
		in.Close()
		out.Close()
		_ = cmd.Wait()
	}()
	enc := json.NewEncoder(in)
	if err = enc.Encode(job); err != nil {
		return none, err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var msg workerMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil || msg.Version != protocol {
			return none, errors.New("invalid browser protocol")
		}
		switch msg.Kind {
		case "result", "error":
			return msg, nil
		case "asset":
			if msg.ID != o.Requests+1 || msg.ID > r.plan.MaxResources {
				return none, errors.New("asset budget exceeded")
			}
			o.Requests++
			reply := r.asset(ctx, msg, job, o)
			if err = enc.Encode(reply); err != nil {
				return none, err
			}
		default:
			return none, errors.New("unsupported worker operation")
		}
	}
	if err = scanner.Err(); err != nil {
		return none, err
	}
	return none, io.ErrUnexpectedEOF
}

// The resource broker accepts same-origin, credential-free, read-only
// subresources. Redirects are declined. The browser never receives HTTP
// credentials, cookies or arbitrary response headers.
func (r *Runner) asset(ctx context.Context, msg workerMessage, job startMessage, o *seo.RenderObservation) assetReply {
	answer := assetReply{ID: msg.ID}
	left := r.plan.MaxBytes - o.ResourceBytes
	if left <= 0 || len(msg.URL) > 8192 || !slices.Contains([]string{"script", "stylesheet", "image", "font", "media", "fetch", "xhr"}, msg.Resource) {
		answer.Limited = left <= 0
		o.Blocked++
		return answer
	}
	doc, err := url.Parse(job.URL)
	if err != nil || doc.Hostname() == "" || doc.User != nil {
		o.Blocked++
		return answer
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, msg.URL, nil)
	if err != nil || req.URL.User != nil || req.URL.Fragment != "" || normalize.RedactURL(msg.URL) != msg.URL ||
		req.URL.Scheme != doc.Scheme || (doc.Scheme != "https" && doc.Scheme != "http") {
		o.Blocked++
		return answer
	}
	docHost, docErr := normalize.HTTPHost(doc)
	assetHost, assetErr := normalize.HTTPHost(req.URL)
	if docErr != nil || assetErr != nil || docHost != assetHost ||
		((msg.Resource == "xhr" || msg.Resource == "fetch") && !selected(req.URL, r.plan.DataPrefixes)) {
		o.Blocked++
		return answer
	}
	req.Header.Set("Accept-Language", r.language)
	resp, err := r.transport.RoundTrip(req)
	if err != nil {
		if errors.Is(err, crawl.ErrOutOfScope) || errors.Is(err, crawl.ErrRequestBudget) {
			answer.Limited = errors.Is(err, crawl.ErrRequestBudget)
			o.Blocked++
		} else {
			o.Failed++
		}
		return answer
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || crawl.IsAttachment(resp.Header) {
		o.Failed++
		return answer
	}
	limit := min(left, int64(maxAsset))
	if resp.ContentLength > limit {
		answer.Limited = true
		o.Blocked++
		return answer
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	o.ResourceBytes += int64(len(data))
	// When length is unknown, reaching the limit cannot prove completion.
	if err != nil || (int64(len(data)) == limit && resp.ContentLength != limit) {
		answer.Limited = int64(len(data)) == limit || errors.Is(err, crawl.ErrRequestBudget)
		o.Failed++
		return answer
	}
	answer.Body = data
	answer.ContentType = resp.Header.Get("Content-Type")
	answer.NoSniff = strings.EqualFold(strings.TrimSpace(resp.Header.Get("X-Content-Type-Options")), "nosniff")
	answer.Allowed = true
	return answer
}

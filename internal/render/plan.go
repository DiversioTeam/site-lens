// Package render optionally observes a selected page after JavaScript execution.
// It exchanges bounded messages with a trusted, explicitly supplied worker.
// The crawler remains the sole network client for the document and its assets.
package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/text/language"

	"github.com/DiversioTeam/site-lens/internal/crawl"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var simpleSelector = regexp.MustCompile(`^[.#]?[a-zA-Z][a-zA-Z0-9_-]{0,79}$`)

func LoadPlan(name, acceptLanguage string) (*seo.RenderPlan, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const max = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > max {
		return nil, errors.New("render plan exceeds 64 KiB")
	}
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil || len(tags) == 0 || tags[0] == language.Und {
		return nil, errors.New("rendering requires a preferred Accept-Language tag")
	}
	p := seo.RenderPlan{MaxPages: 3, MaxResources: 30, MaxBytes: 5 << 20, TimeoutMS: 12000, SettleMS: 250, Width: 1280, Height: 800, Locale: tags[0].String()}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("decode render plan: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF || p.Version != 1 || len(p.Prefixes) < 1 || len(p.Prefixes) > 64 {
		return nil, errors.New("expected one v1 render plan with 1–64 path_prefixes")
	}
	for _, prefixes := range [][]string{p.Prefixes, p.DataPrefixes} {
		if len(prefixes) > 64 {
			return nil, errors.New("at most 64 render prefixes of each kind are allowed")
		}
		for i, prefix := range prefixes {
			key, err := normalize.Normalize(prefix)
			if err != nil || !strings.HasPrefix(key, "/") || strings.HasPrefix(key, "//") || strings.ContainsAny(prefix, "?# \t\r\n\\") || len(key) > 2048 {
				return nil, errors.New("invalid render path prefix")
			}
			prefixes[i] = key
		}
	}
	if p.Width < 320 || p.Width > 2560 || p.Height < 320 || p.Height > 2160 || p.MaxPages < 1 || p.MaxPages > 20 || p.MaxResources < 0 || p.MaxResources > 100 || p.MaxBytes < 1 || p.MaxBytes > 32<<20 || p.TimeoutMS < 500 || p.TimeoutMS > 30000 || p.SettleMS < 0 || p.SettleMS > 5000 || p.SettleMS >= p.TimeoutMS {
		return nil, errors.New("render plan exceeds viewport, page, resource, byte or time limits")
	}
	tag, err := language.Parse(p.Locale)
	if err != nil || tag != tags[0] {
		return nil, errors.New("render locale must match the preferred Accept-Language tag")
	}
	p.Locale = tag.String()
	if p.ReadySelector != "" && !simpleSelector.MatchString(p.ReadySelector) {
		return nil, errors.New("ready_selector must be a single element, ID or class")
	}
	return &p, nil
}

type Runner struct {
	plan      seo.RenderPlan
	worker    string
	remaining int
	transport http.RoundTripper
	language  string
}

func New(scheduler *crawl.Scheduler, cfg seo.RuntimeConfig, worker string) (*Runner, error) {
	if cfg.Render == nil || !cfg.RespectRobots {
		return nil, errors.New("a render plan and respect_robots are required")
	}
	path := ""
	if worker != "" {
		resolved, err := filepath.Abs(worker)
		if err != nil || filepath.Ext(resolved) != ".mjs" {
			return nil, errors.New("supply a trusted .mjs renderer script")
		}
		path = resolved
	}
	return &Runner{plan: *cfg.Render, worker: path, remaining: cfg.Render.MaxPages, transport: scheduler.RenderTransport(nil), language: cfg.AcceptLanguage}, nil
}

// Selection follows deterministic first-save order. A prefix ends on a path
// segment boundary, so /catalog does not include /catalogue.
func selected(u *url.URL, prefixes []string) bool {
	path := normalize.PathKey(*u)
	for _, raw := range prefixes {
		prefix := strings.TrimSuffix(raw, "/")
		if prefix == "" || path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// RestoreUsage counts all earlier selections, including unknown outcomes,
// against the original plan's run-wide cap.
func (r *Runner) RestoreUsage(used int) error {
	if used < 0 || used > r.plan.MaxPages {
		return errors.New("rendered page count exceeds the saved plan")
	}
	r.remaining = r.plan.MaxPages - used
	return nil
}

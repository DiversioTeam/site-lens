// Package schedule coordinates one explicitly invoked, local crawl schedule.
// A plan is data only. The CLI supplies the only permitted executor.
package schedule

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
)

const MaxPlanBytes = 64 << 10

type Plan struct {
	Version            int     `json:"version"`
	ID                 string  `json:"id"`
	URL                string  `json:"url"`
	StartAt            string  `json:"start_at"`
	EveryMinutes       int     `json:"every_minutes"`
	Missed             string  `json:"missed"`
	Retain             int     `json:"retain"`
	MaxURLs            int     `json:"max_urls"`
	MaxDepth           int     `json:"max_depth"`
	MaxRequests        int     `json:"max_requests"`
	MaxBytes           int64   `json:"max_bytes"`
	MaxDurationSeconds int     `json:"max_duration_seconds"`
	DelaySeconds       float64 `json:"delay_seconds"`
}

var validID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
var errPlan = errors.New("schedule requires one complete, flat version 1 plan with unique known fields and no nulls")

// Parse rejects duplicate or differently cased keys before the ordinary
// typed decoder can apply its last-key-wins or case-folding behavior.
func Parse(raw []byte) (Plan, error) {
	var p Plan
	if len(raw) > MaxPlanBytes || !utf8.Valid(raw) {
		return p, errPlan
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return p, errPlan
	}
	seen := map[string]bool{}
	for d.More() {
		name, err := d.Token()
		key, ok := name.(string)
		if err != nil || !ok || seen[key] || key != strings.ToLower(key) {
			return p, errPlan
		}
		seen[key] = true
		value, err := d.Token()
		if _, nested := value.(json.Delim); err != nil || nested || value == nil {
			return p, errPlan
		}
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !seen["max_depth"] || !seen["delay_seconds"] || d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		return p, errPlan
	}
	return p, p.validate()
}

func (p Plan) validate() error {
	if p.Version != 1 || !validID.MatchString(p.ID) || p.Missed != "skip" && p.Missed != "latest" {
		return errPlan
	}
	t, err := time.Parse(time.RFC3339, p.StartAt)
	if err != nil || t.Nanosecond() != 0 || t.UTC().Year() < 1 || t.UTC().Year() > 9998 || p.EveryMinutes < 1 || p.EveryMinutes > 525600 || p.Retain < 1 || p.Retain > 365 {
		return errors.New("invalid schedule start_at, every_minutes or retain")
	}
	if p.MaxURLs < 1 || p.MaxURLs > 10000 || p.MaxDepth < 0 || p.MaxDepth > 16 || p.MaxRequests < 1 || p.MaxRequests > 20000 || p.MaxBytes < 1 || p.MaxBytes > 1<<30 || p.MaxDurationSeconds < 1 || p.MaxDurationSeconds > 3600 || math.IsNaN(p.DelaySeconds) || p.DelaySeconds < 0 || p.DelaySeconds > 60 {
		return errors.New("invalid schedule crawl limits")
	}
	u, err := url.Parse(p.URL)
	if err != nil || len(p.URL) > 4096 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(p.URL, "?#\\ \t\r\n") || normalize.RedactURL(p.URL) != p.URL {
		return errors.New("schedule URL must be absolute HTTP(S) without credentials, query or fragment")
	}
	if u.Port() != "" {
		if n, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || n == 0 {
			return errors.New("invalid schedule URL port")
		}
	}
	if _, err := normalize.HTTPHost(u); err != nil {
		return errors.New("invalid schedule host")
	}
	return nil
}

func (p Plan) digest(database string) string {
	raw, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(append(append(raw, 0), database...)))
}

type decision struct {
	Slot   int64
	Due    time.Time
	Next   time.Time
	Missed int64
	Action string
}

// due uses UTC instants without duration subtraction across large date
// ranges. A slot id is the number of whole intervals since the start.
func (p Plan) due(now time.Time, last int64) decision {
	start, _ := time.Parse(time.RFC3339, p.StartAt)
	base, step := start.Unix(), int64(p.EveryMinutes)*60
	next := base + (last+1)*step
	if now.Unix() < next {
		return decision{Action: "not_due", Slot: last, Next: time.Unix(next, 0).UTC()}
	}
	slot := (now.Unix() - base) / step
	d := decision{Action: "run", Slot: slot, Due: time.Unix(base+slot*step, 0).UTC(), Next: time.Unix(base+(slot+1)*step, 0).UTC(), Missed: slot - last - 1}
	if p.Missed == "skip" && d.Missed > 0 {
		d.Action = "skipped"
		d.Missed++
	}
	return d
}

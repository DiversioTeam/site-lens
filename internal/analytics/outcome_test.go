package analytics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func outcomeSample(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "review", "outcome-"+name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func outcomeJSON(t *testing.T, p seo.OutcomePlan) []byte {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOutcomePlanSamples(t *testing.T) {
	p, err := ParseOutcomePlan(outcomeSample(t, "local"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Aggregates) != 9 || len(p.Pairs) != 1 || p.Pairs[0].Treatment.Before != "/calculator/" || p.Pairs[0].Treatment.After != "/pricing/" {
		t.Fatalf("lost cohort or evidence %+v", p)
	}
	rows := p.Aggregates
	if rows[4].Source != "unknown" || rows[5].Verification != "verified" || rows[6].Verification != "user_agent_only" || rows[7].Count != nil || *rows[7].Denominator != 12 || rows[8].Brand != "nonbranded" {
		t.Fatalf("lost independent measurements %+v", rows)
	}
	q, err := ParseOutcomePlan(outcomeSample(t, "search"))
	if err != nil || len(q.Series) != 1 || q.Series[0].BeforeID != 2 || q.Series[0].AfterID != 3 {
		t.Fatalf("receipts %+v %v", q, err)
	}
	for _, part := range []struct {
		name string
		w    seo.OutcomePeriod
	}{{"search-before", q.Before}, {"search-after", q.After}} {
		s, err := ParseObservations("example.org", outcomeSample(t, part.name), nil)
		if err != nil || s.PeriodStart != part.w.Start || s.PeriodEnd != part.w.End || s.Timezone != q.Timezone || s.URLMappingVersion != q.URLMappingVersion {
			t.Fatalf("provider example %s: %+v %v", part.name, s, err)
		}
	}
}

func TestOutcomePlanRetainsAmbiguousOrUnmeasuredInputs(t *testing.T) {
	p, err := ParseOutcomePlan(outcomeSample(t, "local"))
	if err != nil {
		t.Fatal(err)
	}
	p.RunID = 2
	p.BeforeRunID = 1
	p.AsOf = ""
	p.Aggregates = nil
	p.Before.End = p.After.Start
	p.Pairs[0].Treatment.Before = "/café/a%2fb?z=2&a=1"
	p.Pairs[0].Treatment.After = "https://BÜCHER.example:443/café/a%2fb?z=2&a=1"
	other := p.Pairs[0]
	other.ID = "overlap"
	p.Pairs = append(p.Pairs, other)
	out, err := ParseOutcomePlan(outcomeJSON(t, p))
	if err != nil || len(out.Aggregates)+len(out.Series) != 0 || out.Before.End != out.After.Start || len(out.Pairs) != 2 || out.BeforeRunID != 1 || out.AsOf != "" {
		t.Fatalf("lost context %+v %v", out, err)
	}
	if r := out.Pairs[0].Treatment; r.Before != "/caf%C3%A9/a%2Fb?z=2&a=1" || r.After != "https://xn--bcher-kva.example/caf%C3%A9/a%2Fb?z=2&a=1" || r != out.Pairs[1].Treatment {
		t.Fatalf("URL identity %+v", r)
	}
}

func TestOutcomePlanRejectsMalformedDocuments(t *testing.T) {
	raw := string(outcomeSample(t, "local"))
	for _, parts := range [][2]string{
		{`"version": 1`, `"version": 2`}, {`"version": 1`, `"version": 1,"Version": 1`}, {`"version": 1`, `"version": 1,"extra": 1`},
		{`"count": 10`, `"count": 0,"count": 10`}, {`"count": 10`, `"count": 1.2`}, {`"count": 10`, `"count": null`},
		{`"run_id": 1`, `"run_id": 0`}, {`"run_id": 1`, `"run_id": 1,"before_run_id": 1`}, {`"run_id": 1`, `"run_id": 1,"before_run_id": 0`},
		{"guide-v2", "invalid revision"}, {"url-v3", "url-v2"}, {"2026-12-01", "2026-11-25"}, {"2026-10-29", "2026-02-29"},
		{"2026-10-01", "2026-10-31"}, {"America/Los_Angeles", "Local"}, {"America/Los_Angeles", "invalid/location"},
		{`"control": {`, `"control": null, "control": {`},
	} {
		invalid := strings.Replace(raw, parts[0], parts[1], 1)
		if invalid == raw {
			t.Fatalf("fixture changed: %s", parts[0])
		}
		if _, err := ParseOutcomePlan([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", parts[1])
		}
	}
	for _, v := range []string{raw + "{}", string([]byte{0xff}), "null", strings.Repeat("[", 12) + strings.Repeat("]", 12), strings.Repeat(" ", MaxExportBytes+1)} {
		if _, err := ParseOutcomePlan([]byte(v)); err == nil {
			t.Fatal("malformed envelope accepted")
		}
	}
}

func TestOutcomePlanRejectsUnsafeAddressesAndDuplicateIDs(t *testing.T) {
	p, err := ParseOutcomePlan(outcomeSample(t, "search"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"", "page", "//outside.example/", "/../a", "/a/%2e%2e/foo", "/search?q=%xx", "/a#b",
		"/a?%74oken=private", "/a?key=", "https://owner:private@example.org/", "https://example.org:0/",
		"https://example.org:65536/", "file:///private", normalize.Redact("/a?token=private"),
	} {
		p.Pairs[0].Control.After = bad
		if _, err := ParseOutcomePlan(outcomeJSON(t, p)); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("accepted address or exposed value: %v", err)
		}
	}
	p.Pairs[0].Control.After = "/valid/"
	for _, ref := range []seo.OutcomeSeries{
		{ID: "web-search", BeforeID: 4, AfterID: 5}, {ID: "overlap", BeforeID: 3, AfterID: 5}, {ID: "same", BeforeID: 4, AfterID: 4}, {ID: "no-id", AfterID: 8},
	} {
		p.Series = append(p.Series[:1], ref)
		if _, err := ParseOutcomePlan(outcomeJSON(t, p)); err == nil {
			t.Errorf("accepted %+v", ref)
		}
	}
	p.Series = nil
	p.Pairs = append(p.Pairs, p.Pairs[0])
	if _, err := ParseOutcomePlan(outcomeJSON(t, p)); err == nil {
		t.Error("duplicate pair ID")
	}
}

func TestOutcomeAggregateMissingZeroAndClassification(t *testing.T) {
	p, err := ParseOutcomePlan(outcomeSample(t, "local"))
	if err != nil {
		t.Fatal(err)
	}
	r := p.Aggregates[0]
	r.Count, r.Denominator = new(int64(0)), new(int64(0))
	unknown := p.Aggregates[5]
	unknown.Count, unknown.Denominator, unknown.Verification, unknown.Method, unknown.Completeness, unknown.Evidence = nil, nil, "unknown", "", "unknown", ""
	p.Aggregates = []seo.OutcomeAggregate{r, r, unknown}
	s, err := ParseOutcomePlan(outcomeJSON(t, p))
	if err != nil || len(s.Aggregates) != 3 || !reflect.DeepEqual(s.Aggregates[0], r) || s.Aggregates[2].Count != nil || s.Aggregates[2].Method != "unknown" {
		t.Fatalf("unavailable, duplicate or zero lost: %+v %v", s.Aggregates, err)
	}
	for _, mutate := range []func(*seo.OutcomeAggregate){
		func(r *seo.OutcomeAggregate) { r.Period = "combined" },
		func(r *seo.OutcomeAggregate) { r.Page = "/?client_secret=private" },
		func(r *seo.OutcomeAggregate) { r.RetrievedAt = "2026-11-01" },
		func(r *seo.OutcomeAggregate) { r.Evidence = "" },
		func(r *seo.OutcomeAggregate) { r.Evidence = "unknown" },
		func(r *seo.OutcomeAggregate) { r.Source = "192.0.2.5" },
		func(r *seo.OutcomeAggregate) { r.Scope = "person@example.org" },
		func(r *seo.OutcomeAggregate) { r.Count = new(int64(-1)) },
		func(r *seo.OutcomeAggregate) { r.Denominator = new(int64(1<<53 + 1)) },
		func(r *seo.OutcomeAggregate) { r.Count = new(int64(1)) },
		func(r *seo.OutcomeAggregate) { r.Verification = "verified" },
		func(r *seo.OutcomeAggregate) { r.Brand = "branded" },
		func(r *seo.OutcomeAggregate) { r.Completeness = "unknown" },
		func(r *seo.OutcomeAggregate) { r.Completeness = "suppressed" },
		func(r *seo.OutcomeAggregate) {
			r.Kind, r.Verification, r.Method = "delivery", "verified", "user_agent_only"
		},
		func(r *seo.OutcomeAggregate) {
			r.Kind, r.Verification, r.Method = "delivery", "unknown", "published_ip_ranges"
		},
		func(r *seo.OutcomeAggregate) { r.Kind, r.Brand, r.Method = "branding", "nonbranded", "" },
		func(r *seo.OutcomeAggregate) { r.Kind, r.Brand, r.Method = "branding", "unknown", "manual_review" },
		func(r *seo.OutcomeAggregate) { r.Kind = "mentions" },
		func(r *seo.OutcomeAggregate) { r.Kind = "made_up" },
	} {
		bad := r
		mutate(&bad)
		p.Aggregates = []seo.OutcomeAggregate{bad}
		if _, err := ParseOutcomePlan(outcomeJSON(t, p)); err == nil {
			t.Errorf("accepted unsupported measurement %+v", bad)
		}
	}
}

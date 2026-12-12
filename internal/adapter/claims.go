package adapter

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/analytics"
	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func claimRun(s report.RunSnapshot) (seo.ClaimRun, string, error) {
	var cfg seo.RuntimeConfig
	if s.State != string(seo.RunCompleted) || s.SiteID < 1 || s.RunID < 1 || s.ConfigJSON != "" && json.Unmarshal([]byte(s.ConfigJSON), &cfg) != nil {
		return seo.ClaimRun{}, "", errors.New("claims require a completed run with valid settings")
	}
	base, err := url.Parse(cmp.Or(cfg.SeedURL, s.BaseURL))
	if err != nil || base.User != nil || base.Hostname() == "" || base.Scheme != "https" && base.Scheme != "http" {
		return seo.ClaimRun{}, "", errors.New("invalid claim run origin")
	}
	host, err := normalize.HTTPHost(base)
	if err != nil {
		return seo.ClaimRun{}, "", err
	}
	stamp := cmp.Or(s.StartedAt, s.CreatedAt)
	t, err := time.Parse(time.DateTime, stamp)
	if err != nil {
		t, err = time.Parse(time.RFC3339, stamp)
	}
	if err != nil {
		return seo.ClaimRun{}, "", errors.New("missing or invalid claim run date")
	}
	return seo.ClaimRun{RunID: s.RunID, CapturedAt: t.UTC().Format(time.RFC3339), SourceRevision: normalize.Redact(cfg.SourceRevision), RequestedLanguage: cfg.AcceptLanguage, Normalization: s.NormalizationVersion, Completion: s.CompletionReason}, base.Scheme + "://" + host, nil
}

// AuditClaims compares the approved revision effective at each observation.
// It never fetches the plan's URLs or uses the current date to reinterpret
// historical claims.
func AuditClaims(db *storage.DB, snap report.RunSnapshot, raw []byte) (*seo.ClaimAudit, error) {
	if db == nil {
		return nil, errors.New("claims require a database")
	}
	_, origin, err := claimRun(snap)
	if err != nil {
		return nil, err
	}
	plan, err := analytics.ParseClaimPlan(raw, origin)
	if err != nil {
		return nil, err
	}
	a := &seo.ClaimAudit{Version: 1, RunID: snap.RunID, PlanHash: fmt.Sprintf("%x", sha256.Sum256(raw)), CurrentCounts: map[string]int{}}
	targets := map[string]bool{}
	for _, c := range plan.Claims {
		a.Claims = append(a.Claims, seo.ClaimReview{ApprovedClaim: c})
		for _, u := range c.URLs {
			targets[u] = true
		}
	}
	var previous seo.ClaimRun
	for _, id := range append(plan.History, snap.RunID) {
		if id <= previous.RunID || id > snap.RunID || id == snap.RunID && len(a.Runs) != len(plan.History) {
			return nil, errors.New("history must list earlier runs in chronological order")
		}
		run := snap
		if id != snap.RunID {
			base, err := db.GetRun(id)
			if err != nil {
				return nil, err
			}
			if base == nil || base.SiteID != snap.SiteID {
				return nil, errors.New("claim history must belong to the selected site")
			}
			run, err = LoadRunSnapshot(db, id, false)
			if err != nil {
				return nil, err
			}
		}
		meta, base, err := claimRun(run)
		if err != nil {
			return nil, err
		}
		if base != origin || meta.Normalization != snap.NormalizationVersion || meta.CapturedAt < previous.CapturedAt {
			return nil, errors.New("incompatible claim history origin, URL version or date")
		}
		previous = meta
		a.Runs = append(a.Runs, meta)
		evidence := claimEvidence(run, targets)
		for i := range a.Claims {
			c := &a.Claims[i]
			for _, key := range c.URLs {
				row, err := evidence.observe(db, c.ApprovedClaim, key, meta)
				if err != nil {
					return nil, err
				}
				if n := len(c.Observations) - len(c.URLs); n >= 0 {
					row.Changes = claimChanges(c.Observations[n], row)
				}
				if id == snap.RunID {
					a.CurrentCounts[row.State]++
				}
				c.Observations = append(c.Observations, row)
			}
		}
	}
	return a, nil
}

type claimEvidenceSet struct {
	pages        map[string]report.PageFact
	entities     map[string]*seo.EntityPage
	index        map[string]seo.IndexingDecision
	links        map[string]map[string]seo.GraphAnchor
	dispositions map[string]string
}

func claimEvidence(run report.RunSnapshot, targets map[string]bool) claimEvidenceSet {
	e := claimEvidenceSet{pages: map[string]report.PageFact{}, entities: map[string]*seo.EntityPage{}, index: map[string]seo.IndexingDecision{}, links: map[string]map[string]seo.GraphAnchor{}, dispositions: run.Dispositions}
	for _, p := range run.Pages {
		if targets[p.URL] {
			e.pages[p.URL] = p
		}
	}
	for _, d := range run.Indexing {
		if targets[d.URL] {
			e.index[d.URL] = d
		}
	}
	if run.Entities != nil {
		for i, p := range run.Entities.Pages {
			if targets[p.URL] {
				e.entities[p.URL] = &run.Entities.Pages[i]
			}
		}
	}
	for _, l := range run.Links {
		if !targets[l.SourceURL] {
			continue
		}
		if e.links[l.SourceURL] == nil {
			e.links[l.SourceURL] = map[string]seo.GraphAnchor{}
		}
		// One edge per target is enough for presence evidence. Keep the
		// first placement, and omit unusually long anchor strings.
		if _, seen := e.links[l.SourceURL][l.TargetURL]; !seen {
			text := l.AnchorText
			if len(text) > 256 {
				text = ""
			}
			e.links[l.SourceURL][l.TargetURL] = seo.GraphAnchor{Source: l.SourceURL, Target: l.TargetURL, Placement: l.Placement, Text: normalize.Redact(text)}
		}
	}
	return e
}

func activeRevision(c seo.ApprovedClaim, date string) int {
	for i, r := range c.Revisions {
		if r.From <= date && (r.Until == "" || date < r.Until) {
			return i
		}
	}
	return -1
}

func (e claimEvidenceSet) observe(db *storage.DB, c seo.ApprovedClaim, key string, meta seo.ClaimRun) (seo.ClaimObservation, error) {
	row := seo.ClaimObservation{RunID: meta.RunID, URL: key, State: "unknown"}
	p, ok := e.pages[key]
	row.HTMLLanguage = p.Lang
	active := activeRevision(c, meta.CapturedAt[:10])
	if active < 0 {
		row.State = "outside_window"
		row.Reasons = []string{"no_effective_approval"}
		return row, nil
	}
	r := c.Revisions[active]
	row.ExpectedFrom = r.From
	block := func(reason string) (seo.ClaimObservation, error) {
		row.Reasons = []string{reason}
		return row, nil
	}
	if !ok || !isDocument(p.ContentType) || p.StatusCode != 200 {
		return block("page_unobserved")
	}
	switch e.dispositions[key] {
	case "incomplete_body", "file_too_large", "extraction_failed", "unobserved":
		return block("incomplete_document")
	}
	d := e.index[key]
	if p.NoIndex || p.NoSnippet || d.Index == "restricted" || d.Preview == "restricted" {
		return block("preview_restricted")
	}
	if d.Index != "unrestricted" || d.Preview != "unrestricted" && d.Preview != "partial" && d.Preview != "limited" {
		return block("preview_unknown")
	}
	links := e.links[key]
	for _, variant := range c.URLs {
		if link, present := links[variant]; key != variant && present {
			row.VariantLinks = append(row.VariantLinks, variant)
			row.LinkEvidence = append(row.LinkEvidence, link)
		}
	}
	if r.Source != "" {
		row.SourceLink = "not_observed"
		if link, present := links[r.Source]; present {
			row.SourceLink = "page"
			if !slices.Contains(row.VariantLinks, r.Source) {
				row.LinkEvidence = append(row.LinkEvidence, link)
			}
		}
	}
	if r.Entity != nil {
		row.Entity = checkClaimEntity(e.entities[key], c, active, key)
	}
	set, err := db.ClaimPassages(meta.RunID, p.ID, key)
	if err != nil {
		return row, err
	}
	if set == nil {
		return block("passages_unavailable")
	}
	claimPassageMatches(&row, c, active, set, d.MaxSnippet)
	if row.Entity != nil && row.Entity.State != "matched" {
		row.Reasons = append(row.Reasons, "entity_"+row.Entity.State)
		if row.State == "matched" {
			row.State = "review"
		}
	}
	if r.Source != "" && row.SourceLink == "not_observed" {
		row.Reasons = append(row.Reasons, "source_link_unobserved")
		for j := active - 1; j >= 0; j-- {
			previous := c.Revisions[j].Source
			if link, present := links[previous]; previous != "" && present {
				row.SourceLink = "earlier_source"
				row.Reasons = append(row.Reasons, "earlier_source_link")
				if !slices.Contains(row.VariantLinks, previous) {
					row.LinkEvidence = append(row.LinkEvidence, link)
				}
				break
			}
		}
		if row.State == "matched" {
			row.State = "review"
		}
	}
	return row, nil
}

func claimPhrases(r seo.ClaimRevision) [5]string {
	return [5]string{r.Value, r.Unit, r.Qualifier, r.Method, r.Version}
}

func claimMissing(p string, r seo.ClaimRevision) []string {
	names := [5]string{"value", "unit", "qualifier", "method", "version"}
	var missing []string
	for i, term := range claimPhrases(r) {
		if term != "" && !containsPhrase(p, term) {
			missing = append(missing, names[i])
		}
	}
	return missing
}

// An old label that is a subset of today's text cannot identify a stale
// version. Require a distinct phrase as positive evidence of the older one.
func earlierPhrasing(old, current seo.ClaimRevision) bool {
	active := claimPhrases(current)
	for i, term := range claimPhrases(old) {
		if term != "" && !containsPhrase(active[i], term) {
			return true
		}
	}
	return false
}

func claimWitness(p seo.Passage, from string, missing []string) *seo.ClaimWitness {
	return &seo.ClaimWitness{Revision: from, Passage: p.Order, Hash: p.Hash, Text: normalize.Redact(p.Text), Section: normalize.Redact(p.Section), Locale: cmp.Or(p.Locale, "und"), SourceDate: p.SourceDate, Missing: missing}
}

func claimPassageMatches(row *seo.ClaimObservation, c seo.ApprovedClaim, active int, set *seo.PassageSet, maxSnippet *int) {
	r := c.Revisions[active]
	best := 100
	eligible, localized := false, false
	for _, p := range set.Items {
		if p.Excluded || maxSnippet != nil && utf8.RuneCountInString(p.Text) > *maxSnippet {
			continue
		}
		eligible = true
		if !strings.EqualFold(c.Locale, cmp.Or(p.Locale, "und")) {
			continue
		}
		localized = true
		if !containsPhrase(p.Text, c.Subject) && !containsPhrase(p.Section, c.Subject) {
			continue
		}
		missing := claimMissing(p.Text, r)
		cost := len(missing)
		if slices.Contains(missing, "value") {
			cost += 10
		}
		source := false
		if r.Source != "" {
			for _, raw := range p.Links {
				if u, err := normalize.Normalize(raw); err == nil && u == r.Source {
					source = true
					break
				}
			}
		}
		if cost < best || cost == best && source && row.SourceLink != "passage" {
			best = cost
			row.Witness = claimWitness(p, r.From, missing)
			if source {
				row.SourceLink = "passage"
			} else if row.SourceLink == "passage" {
				row.SourceLink = "page"
			}
		}
		for j := active - 1; j >= 0; j-- {
			previous := c.Revisions[j]
			if row.Older != nil && previous.From <= row.Older.Revision {
				break
			}
			if earlierPhrasing(previous, r) && len(claimMissing(p.Text, previous)) == 0 {
				row.Older = claimWitness(p, previous.From, nil)
				break
			}
		}
	}
	if row.Witness != nil {
		for _, key := range row.Witness.Missing {
			row.Reasons = append(row.Reasons, "missing_"+key)
		}
	}
	switch {
	case !eligible:
		row.Reasons = append(row.Reasons, "no_eligible_passage")
	case !localized:
		row.Reasons = append(row.Reasons, "locale_unobserved")
	case row.Witness == nil:
		row.Reasons = append(row.Reasons, "subject_unobserved")
	case row.Older != nil && best == 0:
		row.State = "mixed"
		row.Reasons = append(row.Reasons, "both_revisions_observed")
	case row.Older != nil:
		row.State = "stale"
		row.Reasons = append(row.Reasons, "earlier_revision_observed")
	case best == 0:
		row.State = "matched"
	default:
		row.State = "review"
	}
	if set.Truncated {
		row.Reasons = append(row.Reasons, "truncated_passages")
		if row.State != "mixed" {
			row.State = "unknown"
		}
	}
}

func checkClaimEntity(page *seo.EntityPage, c seo.ApprovedClaim, active int, key string) *seo.ClaimEntityEvidence {
	out := &seo.ClaimEntityEvidence{State: "unobserved"}
	if page == nil || page.Truncated {
		return out
	}
	want := c.Revisions[active].Entity
	id := want.ID
	if strings.HasPrefix(id, "#") {
		id = key + id
	}
	var candidate *seo.EntityNode
	for i, n := range page.Nodes {
		if n.Vocabulary == "unsupported" || !slices.Contains(n.Types, want.Type) || id != "" && id != n.ID || !strings.EqualFold(c.Locale, cmp.Or(n.Locale, "und")) {
			continue
		}
		if candidate != nil {
			out.State = "ambiguous"
			return out
		}
		candidate = &page.Nodes[i]
	}
	if candidate == nil {
		return out
	}
	out.Source, out.ID = candidate.Source, candidate.ID
	out.Observed = map[string][]string{}
	for _, field := range candidate.Fields {
		if _, ok := want.Fields[field.Name]; !ok || field.State == "unknown" {
			continue
		}
		values := out.Observed[field.Name]
		if !slices.Contains(values, field.Value) {
			out.Observed[field.Name] = append(values, normalize.Redact(field.Value))
		}
	}
	out.State = "matched"
	for _, name := range slices.Sorted(maps.Keys(want.Fields)) {
		values := out.Observed[name]
		if len(values) == 0 {
			out.Missing = append(out.Missing, name)
			out.State = "incomplete"
		} else if len(values) != 1 || values[0] != want.Fields[name] {
			out.Different = append(out.Different, name)
			out.State = "different"
		}
	}
	if len(out.Different) > 0 && len(out.Missing) == 0 {
		for i := active - 1; i >= 0; i-- {
			old := c.Revisions[i].Entity
			if old == nil || old.Type != want.Type || old.ID != want.ID || len(old.Fields) != len(want.Fields) {
				continue
			}
			matched := true
			for name, wantOld := range old.Fields {
				if !slices.Equal(out.Observed[name], []string{wantOld}) {
					matched = false
					break
				}
			}
			if matched {
				out.State = "earlier_revision"
				out.OlderFrom = c.Revisions[i].From
				break
			}
		}
	}
	return out
}

func claimChanges(before, after seo.ClaimObservation) []string {
	var changes []string
	if before.ExpectedFrom != after.ExpectedFrom {
		changes = append(changes, "approval")
	}
	if before.State == "unknown" || after.State == "unknown" || before.State == "outside_window" || after.State == "outside_window" {
		return append(changes, "unverified_comparison")
	}
	if before.State != after.State {
		changes = append(changes, "assessment")
	}
	if before.HTMLLanguage != after.HTMLLanguage {
		changes = append(changes, "html_language")
	}
	if !reflect.DeepEqual(before.Witness, after.Witness) || !reflect.DeepEqual(before.Older, after.Older) {
		changes = append(changes, "passage_evidence")
	}
	if !reflect.DeepEqual(before.Entity, after.Entity) {
		changes = append(changes, "entity_evidence")
	}
	if before.SourceLink != after.SourceLink {
		changes = append(changes, "source_link")
	}
	if !slices.Equal(before.VariantLinks, after.VariantLinks) {
		changes = append(changes, "variant_links")
	}
	if !slices.Equal(before.LinkEvidence, after.LinkEvidence) {
		changes = append(changes, "link_evidence")
	}
	if len(changes) == 0 {
		return []string{"unchanged"}
	}
	return changes
}

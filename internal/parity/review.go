package parity

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/internal/report"
	"github.com/DiversioTeam/site-lens/internal/storage"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

type Result struct {
	Version       int                       `json:"version"`
	RunID         int64                     `json:"run_id"`
	CrawledAt     string                    `json:"crawl_time"`
	RecordingHash string                    `json:"recording_sha256"`
	Counts        map[string]map[string]int `json:"counts_by_channel"`
	Rows          []Row                     `json:"rows"`
}

type Row struct {
	Metadata
	State          string    `json:"state"`
	Reasons        []string  `json:"reasons,omitempty"`
	BodyHash       string    `json:"recorded_text_sha256,omitempty"`
	HTMLLanguage   string    `json:"html_language,omitempty"`
	HTMLCanonical  string    `json:"html_canonical,omitempty"`
	Eligible       int       `json:"eligible_passages"`
	Blocks         int       `json:"recorded_blocks"`
	Matched        int       `json:"matched_blocks"`
	Unmatched      []int     `json:"unmatched_blocks,omitempty"`
	MatchedLinks   int       `json:"matched_links"`
	UnmatchedLinks []string  `json:"unmatched_links,omitempty"`
	Witnesses      []Witness `json:"witnesses,omitempty"`
}

type Witness struct {
	Block       int    `json:"block"`
	Passage     int    `json:"passage"`
	PassageHash string `json:"passage_sha256"`
	Text        string `json:"matched_text"`
	SourceDate  string `json:"source_date,omitempty"`
}

type snapshot struct {
	db    *storage.DB
	id    int64
	base  *url.URL
	pages map[string]report.PageFact
	index map[string]seo.IndexingDecision
	links map[string]map[string]bool
}

// Review operates solely on explicitly named channels. Missing channels and
// provider adoption are outside this experiment and have no score impact.
func Review(db *storage.DB, snap report.RunSnapshot, raw []byte) (*Result, error) {
	if db == nil || snap.RunID < 1 || snap.State != string(seo.RunCompleted) {
		return nil, errors.New("parity requires a completed saved run")
	}
	run, err := db.GetRun(snap.RunID)
	if err != nil {
		return nil, err
	}
	if run == nil || run.SiteID != snap.SiteID || run.State != snap.State {
		return nil, errors.New("parity run does not match the saved site")
	}
	var cfg seo.RuntimeConfig
	if snap.ConfigJSON != "" && json.Unmarshal([]byte(snap.ConfigJSON), &cfg) != nil {
		return nil, errors.New("invalid run settings")
	}
	origin, err := url.Parse(cmp.Or(cfg.SeedURL, snap.BaseURL))
	if err != nil || origin.Hostname() == "" || origin.User != nil || origin.Scheme != "https" && origin.Scheme != "http" {
		return nil, errors.New("invalid recorded seed")
	}
	host, err := normalize.HTTPHost(origin)
	if err != nil {
		return nil, errors.New("invalid recorded host")
	}
	base := &url.URL{Scheme: origin.Scheme, Host: host, Path: "/"}
	p, err := parse(raw, snap.RunID, base)
	if err != nil {
		return nil, err
	}
	out := &Result{Version: 1, RunID: snap.RunID, CrawledAt: cmp.Or(run.CreatedAt, snap.CreatedAt), RecordingHash: fmt.Sprintf("%x", sha256.Sum256(raw)), Counts: map[string]map[string]int{}}
	e := snapshot{db: db, id: snap.RunID, base: base, pages: map[string]report.PageFact{}, index: map[string]seo.IndexingDecision{}, links: map[string]map[string]bool{}}
	for _, r := range p.Records {
		e.links[r.URL] = map[string]bool{}
	}
	for _, page := range snap.Pages {
		if e.links[page.URL] == nil {
			continue
		}
		switch snap.Dispositions[page.URL] {
		case "incomplete_body", "file_too_large", "extraction_failed", "unobserved":
			continue
		}
		e.pages[page.URL] = page
	}
	for _, v := range snap.Indexing {
		if e.links[v.URL] != nil {
			e.index[v.URL] = v
		}
	}
	for _, l := range snap.Links {
		if targets := e.links[l.SourceURL]; targets != nil && l.IsInternal {
			targets[l.TargetURL] = true
		}
	}
	for _, r := range p.Records {
		row, err := e.check(r)
		if err != nil {
			return nil, err
		}
		if out.Counts[r.Channel] == nil {
			out.Counts[r.Channel] = map[string]int{}
		}
		out.Counts[r.Channel][row.State]++
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func (e snapshot) check(r record) (Row, error) {
	row := Row{Metadata: r.Metadata}
	fail := func(state, reason string) (Row, error) {
		row.State = state
		row.Reasons = append(row.Reasons, reason)
		return row, nil
	}
	if r.Unavailable {
		return fail("unknown", "recording_unavailable")
	}
	if r.Status != 200 && r.Status != 404 && r.Status != 410 {
		return fail("unknown", "no_complete_response")
	}
	page, ok := e.pages[r.URL]
	if !ok || page.StatusCode != 200 || page.ContentType != "text/html" && page.ContentType != "application/xhtml+xml" {
		return fail("unknown", "target_unobserved")
	}
	row.HTMLLanguage, row.HTMLCanonical = page.Lang, page.CanonicalURL
	d := e.index[r.URL]
	if page.NoIndex || page.NoSnippet || d.Index == "restricted" || d.Preview == "restricted" {
		return fail("unknown", "target_restricted")
	}
	if d.Index != "unrestricted" || !slices.Contains([]string{"unrestricted", "partial", "limited"}, d.Preview) {
		return fail("unknown", "target_controls_unknown")
	}
	if r.Status == 404 || r.Status == 410 {
		return fail("mismatch", "channel_not_found")
	}
	row.BodyHash = fmt.Sprintf("%x", sha256.Sum256([]byte(r.Text)))
	kind, _, err := mime.ParseMediaType(r.ContentType)
	if err != nil {
		return fail("unsupported", "invalid_content_type")
	}
	switch r.Channel {
	case "markdown":
		if kind != "text/markdown" {
			return fail("mismatch", "expected_markdown")
		}
	case "search":
		if kind != "application/json" && !strings.HasSuffix(kind, "+json") {
			return fail("mismatch", "expected_json")
		}
	case "declaration":
		if !slices.Contains([]string{"application/json", "text/markdown", "text/plain"}, kind) && !strings.HasSuffix(kind, "+json") {
			return fail("unsupported", "declaration_format")
		}
		if !slices.Contains([]string{"documentation", "describes", "alternate"}, r.Relation) {
			return fail("unsupported", "declaration_relation")
		}
	}
	if suspectedError(r.Text) {
		return fail("unknown", "possible_error_page")
	}
	set, err := e.db.ClaimPassages(e.id, page.ID, r.URL)
	if err != nil {
		return row, err
	}
	if set == nil {
		return fail("unknown", "passages_unavailable")
	}
	var eligible []seo.Passage
	eligibleLinks := map[string]bool{}
	incomplete := set.Truncated || d.Preview != "unrestricted"
	for _, p := range set.Items {
		if p.Excluded || d.MaxSnippet != nil && utf8.RuneCountInString(p.Text) > *d.MaxSnippet {
			incomplete = true
			continue
		}
		if strings.EqualFold(cmp.Or(p.Locale, "und"), r.Locale) {
			p.Text = strings.Join(strings.Fields(p.Text), " ")
			for _, link := range p.Links {
				if key, err := normalize.Normalize(link); err == nil {
					eligibleLinks[key] = true
				}
			}
			eligible = append(eligible, p)
		}
	}
	row.Eligible = len(eligible)
	if len(eligible) == 0 {
		return fail("unknown", "no_eligible_passage_in_locale")
	}
	blocks, links := recordedBlocks(r, e.base)
	if len(blocks) == 0 {
		return fail("unsupported", "unhandled_text_or_markup")
	}
	row.Blocks = len(blocks)
	for i, text := range blocks {
		matched := false
		for _, p := range eligible {
			if !wholePhrase(p.Text, text) {
				continue
			}
			row.Matched++
			matched = true
			if len(row.Witnesses) < 8 {
				row.Witnesses = append(row.Witnesses, Witness{Block: i + 1, Passage: p.Order, PassageHash: p.Hash, Text: text, SourceDate: p.SourceDate})
			}
			break
		}
		if !matched {
			row.Unmatched = append(row.Unmatched, i+1)
		}
	}
	for _, u := range links {
		if e.links[r.URL][u] && eligibleLinks[u] {
			row.MatchedLinks++
		} else {
			row.UnmatchedLinks = append(row.UnmatchedLinks, u)
		}
	}
	row.State = "match"
	if r.Canonical != "" {
		switch {
		case page.CanonicalURL == "":
			row.State = "unknown"
			row.Reasons = append(row.Reasons, "canonical_unobserved")
		case page.CanonicalURL != r.Canonical:
			row.State = "mismatch"
			row.Reasons = append(row.Reasons, "canonical_differs")
		}
	}
	if r.Channel == "markdown" && r.Source == r.URL && !variesByAccept(r.Vary) {
		if row.State == "match" {
			row.State = "unknown"
		}
		row.Reasons = append(row.Reasons, "accept_variation_unverified")
	}
	if len(row.UnmatchedLinks) > 0 {
		row.Reasons = append(row.Reasons, "link_not_observed")
		if row.State == "match" {
			row.State = "unknown"
		}
	}
	if len(row.Unmatched) > 0 {
		if incomplete {
			row.Reasons = append(row.Reasons, "insufficient_passage_coverage")
			if row.State == "match" {
				row.State = "unknown"
			}
		} else {
			row.State = "mismatch"
			row.Reasons = append(row.Reasons, "wording_not_observed")
		}
	}
	return row, nil
}

func variesByAccept(vary string) bool {
	for _, field := range strings.Split(vary, ",") {
		if strings.EqualFold(strings.TrimSpace(field), "accept") {
			return true
		}
	}
	return false
}

func suspectedError(text string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line := strings.ToLower(strings.TrimSpace(strings.TrimLeft(first, "# ")))
	return slices.Contains([]string{"404", "not found", "404 not found", "page not found", "access denied", "verify you are human", "just a moment..."}, line)
}

var heading = regexp.MustCompile(`^(?:#{1,6}|[-+*]|[0-9]{1,6}\.)[ \t]+`)
var markupLink = regexp.MustCompile(`\[([^\[\]\r\n]+)\]\(([^()<>[:space:]]+)\)`)
var metadataLine = regexp.MustCompile(`(?i)^(?:title|url|canonical|description|link|source|author|date|lang|locale):`)

// Only explicit inline Markdown links count as links. Never mine URLs in
// prose, metadata, arbitrary JSON, HTML, code fences or supplied instructions.
func recordedBlocks(r record, base *url.URL) ([]string, []string) {
	var blocks, links []string
	var paragraph string
	flush := func() {
		if paragraph != "" {
			blocks = append(blocks, paragraph)
			paragraph = ""
		}
	}
	for _, line := range strings.Split(r.Text, "\n") {
		if r.Channel == "markdown" && (strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")) {
			return nil, nil
		}
		line = strings.TrimSpace(line)
		if line == "" {
			if r.Channel == "markdown" {
				flush()
			}
			continue
		}
		if len(blocks) >= 128 || len(line) > 4096 || metadataLine.MatchString(line) || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "~~~") || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "{") || strings.ContainsAny(line, "<>\x60|") || strings.Contains(line, "![") {
			return nil, nil
		}
		standalone := false
		if r.Channel == "markdown" {
			standalone = heading.MatchString(line)
			if standalone {
				flush()
			}
			line = heading.ReplaceAllString(line, "")
			valid := true
			line = markupLink.ReplaceAllStringFunc(line, func(s string) string {
				parts := markupLink.FindStringSubmatch(s)
				target, err := checkedURL(parts[2], base)
				if err != nil || len(links) >= 64 {
					valid = false
					return ""
				}
				links = append(links, target)
				return parts[1]
			})
			if !valid {
				return nil, nil
			}
		}
		if strings.ContainsAny(line, "[]") || strings.Contains(line, "://") || strings.HasPrefix(line, "/") || strings.Contains(line, "**") || strings.Contains(line, "__") {
			return nil, nil
		}
		line = strings.Join(strings.Fields(line), " ")
		if line == "" || metadataLine.MatchString(line) || strings.IndexFunc(line, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) }) < 0 {
			return nil, nil
		}
		if paragraph != "" {
			paragraph += " "
		}
		paragraph += line
		if len(paragraph) > 4096 {
			return nil, nil
		}
		if standalone {
			flush()
		}
	}
	flush()
	if len(blocks) > 128 {
		return nil, nil
	}
	return blocks, links
}

func wholePhrase(text, phrase string) bool {
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }
	first, _ := utf8.DecodeRuneInString(phrase)
	last, _ := utf8.DecodeLastRuneInString(phrase)
	for start := 0; phrase != "" && start < len(text); {
		i := strings.Index(text[start:], phrase)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(phrase)
		prev, n := utf8.DecodeLastRuneInString(text[:i])
		next, m := utf8.DecodeRuneInString(text[end:])
		left := letter(first) && letter(prev)
		right := letter(last) && letter(next)
		if unicode.IsDigit(first) && (prev == '.' || prev == ',') {
			r, _ := utf8.DecodeLastRuneInString(text[:i-n])
			left = unicode.IsDigit(r)
		}
		if unicode.IsDigit(last) && (next == '.' || next == ',') {
			r, _ := utf8.DecodeRuneInString(text[end+m:])
			right = unicode.IsDigit(r)
		}
		if !left && !right {
			return true
		}
		start = i + 1
	}
	return false
}

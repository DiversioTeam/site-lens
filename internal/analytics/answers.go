package analytics

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	answerIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	answerLabel      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/+-]{0,127}$`)
	answerDigest     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// A repetition is unique for a wording, day and measurement context.
// Panel IDs determine the locale and split. Intent IDs group correlated
// questions and cannot change the panel assignments.
type answerKey struct {
	ID, Query, Day, Kind, Source, Provider, Surface, Model, Mode string
	Repeat                                                       int
}

// ParseAnswerRecording validates a frozen local recording. Evidence spans,
// mention labels, human judgments and costs are assertions by the caller.
// This parser never invokes a model or visits a citation URL.
func ParseAnswerRecording(raw, panelRaw []byte, runID int64) (*seo.AnswerRecording, error) {
	if runID < 1 {
		return nil, fmt.Errorf("answer recording requires a positive run ID")
	}
	for _, input := range [][]byte{raw, panelRaw} {
		if len(input) > MaxExportBytes || !utf8.Valid(input) || !strictReviewJSON(json.NewDecoder(bytes.NewReader(input)), 0, "") {
			return nil, fmt.Errorf("answer recording and panel must use UTF-8 JSON, unique lowercase fields, no nulls and at most 16 MiB each")
		}
	}
	var rec seo.AnswerRecording
	if err := decodeRetrieval(raw, &rec); err != nil {
		return nil, fmt.Errorf("answer recording: %w", err)
	}
	if rec.Version != 1 || rec.RunID != runID || rec.PanelSHA256 != fmt.Sprintf("%x", sha256.Sum256(panelRaw)) || len(rec.Trials) < 1 || len(rec.Trials) > 5000 {
		return nil, fmt.Errorf("expected a v1 recording bound to this run and exact question panel with 1–5000 trials")
	}
	if w := rec.Worker; w != nil {
		if !answerIdentifier.MatchString(w.Version) || !answerDigest.MatchString(w.PromptSHA256) || !answerDigest.MatchString(w.LogSHA256) {
			return nil, fmt.Errorf("worker metadata requires a version, prompt and log SHA-256 digests")
		}
	}
	panel, err := ParseQuestionPanel(panelRaw)
	if err != nil {
		return nil, fmt.Errorf("invalid frozen question panel: %w", err)
	}
	keys := map[QueryKey]*seo.Question{}
	for i := range panel.Questions {
		q := &panel.Questions[i]
		if !answerIdentifier.MatchString(q.ID) {
			return nil, fmt.Errorf("answer panel requires simple question IDs up to 128 bytes")
		}
		for _, phrases := range [][]string{q.Evidence, q.Unacceptable} {
			for _, phrase := range phrases {
				if !answerText(phrase, 1024) {
					return nil, fmt.Errorf("answer panel requires non-sensitive evidence phrases")
				}
			}
		}
		for _, wording := range append([]string{q.Query}, q.Paraphrases...) {
			if !answerText(wording, 1024) {
				return nil, fmt.Errorf("answer panel requires non-sensitive wordings")
			}
			keys[QueryKey{q.ID, wording}] = q
		}
	}
	intentFor := map[string]string{}
	splitFor := map[string]string{}
	seen := map[answerKey]bool{}
	for i := range rec.Trials {
		t := &rec.Trials[i]
		q := keys[QueryKey{t.ID, t.Query}]
		if q == nil || q.Locale != t.Locale || !answerText(t.Query, 1024) {
			return nil, fmt.Errorf("trial %d must match an exact panel ID, wording and locale", i+1)
		}
		if !answerIdentifier.MatchString(t.Intent) || intentFor[t.ID] != "" && intentFor[t.ID] != t.Intent || splitFor[t.Intent] != "" && splitFor[t.Intent] != q.Split {
			return nil, fmt.Errorf("trial %d must keep one valid intent per question and one split per intent", i+1)
		}
		intentFor[t.ID], splitFor[t.Intent] = t.Intent, q.Split
		at, err := time.Parse(time.RFC3339, t.RecordedAt)
		if err != nil || t.Repeat < 1 || t.Repeat > 100 {
			return nil, fmt.Errorf("trial %d requires recorded_at with timezone and repeat 1–100", i+1)
		}
		if err := validateAnswerTrial(t, at, rec.Worker != nil); err != nil {
			return nil, fmt.Errorf("trial %d: %w", i+1, err)
		}
		key := answerKey{t.ID, t.Query, at.UTC().Format(time.DateOnly), t.Kind, t.Source, t.Provider, t.Surface, t.Model, t.Mode, t.Repeat}
		if seen[key] {
			return nil, fmt.Errorf("trial %d duplicates a repetition for the same wording, surface and UTC day", i+1)
		}
		seen[key] = true
	}
	return &rec, nil
}

func answerText(s string, maxBytes int) bool {
	if len(s) > maxBytes || strings.TrimSpace(s) == "" || normalize.Redact(s) != s {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) < 0
}

func validateAnswerTrial(t *seo.AnswerTrial, at time.Time, worker bool) error {
	for _, label := range []string{t.Source, t.Provider, t.Surface, t.Model, t.Mode} {
		if !answerLabel.MatchString(label) || strings.Contains(label, "://") || strings.Contains(label, "..") {
			return fmt.Errorf("source, provider, surface, model and mode require safe explicit labels")
		}
	}
	if t.Kind != "simulated" && t.Kind != "observed" || t.Kind == "observed" && (worker || strings.EqualFold(t.Source, "baml-local") || strings.EqualFold(t.Surface, "local-answer")) {
		return fmt.Errorf("use observed or simulated and keep local worker artifacts exclusively simulated")
	}
	if p := t.CostUSDMicros; p != nil && (*p < 0 || *p > 1_000_000_000_000) {
		return fmt.Errorf("cost_usd_micros outside supported range")
	}
	if t.Status == "failed" {
		if !slices.Contains([]string{"outage", "timeout", "budget_exhausted", "cancelled", "unavailable", "invalid_response"}, t.Failure) || t.Answer != "" || len(t.Citations) != 0 || t.Adjudication != nil || t.Mention != "" && t.Mention != "unknown" {
			return fmt.Errorf("a failed attempt requires a known failure code and no answer, mention judgment, citations or assessment")
		}
		return nil
	}
	if t.Failure != "" || !slices.Contains([]string{"present", "absent", "unknown"}, t.Mention) {
		return fmt.Errorf("a successful attempt requires a mention classification and no failure")
	}
	switch t.Status {
	case "answered":
		if !answerText(t.Answer, 16<<10) || len(t.Citations) > 24 {
			return fmt.Errorf("expected an answer of at most 16 KiB and up to 24 citations")
		}
	case "abstained":
		if len(t.Citations) > 0 || t.Answer != "" && !answerText(t.Answer, 16<<10) {
			return fmt.Errorf("an abstention can include a short explanation and no citations")
		}
	default:
		return fmt.Errorf("status must be answered, abstained or failed")
	}
	seen := map[seo.AnswerCitation]bool{}
	for i := range t.Citations {
		citation := &t.Citations[i]
		u, ok := httpURL(citation.URL)
		if !ok || len(citation.URL) > 4096 || normalize.RedactURL(citation.URL) != citation.URL || strings.ContainsAny(citation.URL, " #\\\t\r\n") || strings.HasSuffix(u.Host, ":") {
			return fmt.Errorf("citation %d requires an absolute credential-free HTTP(S) document URL", i+1)
		}
		if port := u.Port(); port != "" {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				return fmt.Errorf("citation %d has an invalid port", i+1)
			}
		}
		key, err := normalize.Normalize(citation.URL)
		if err != nil || !answerText(citation.Claim, 4096) || !strings.Contains(t.Answer, citation.Claim) || !answerText(citation.Span, 4096) {
			return fmt.Errorf("citation %d requires a valid URL, exact answer claim and source span", i+1)
		}
		citation.URL = key
		if seen[*citation] {
			return fmt.Errorf("citation %d repeats the identical source and claim evidence", i+1)
		}
		seen[*citation] = true
	}
	if a := t.Adjudication; a != nil {
		reviewed, err := time.Parse(time.RFC3339, a.ReviewedAt)
		if !answerIdentifier.MatchString(a.Reviewer) || err != nil || reviewed.Before(at) || !answerText(a.Reason, 1024) {
			return fmt.Errorf("adjudication requires reviewer ID, review timestamp at or after capture and a reason")
		}
		if !slices.Contains([]string{"correct", "incorrect", "uncertain"}, a.Correctness) || !slices.Contains([]string{"supported", "unsupported", "uncertain", "not_applicable"}, a.Support) || (len(t.Citations) == 0) != (a.Support == "not_applicable") {
			return fmt.Errorf("adjudication requires correctness and citation support, with not_applicable only when citations are absent")
		}
	}
	return nil
}

package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var retrievalLocale = regexp.MustCompile(`^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8})*$`)
var retrievalTerms = regexp.MustCompile(`[\pL\pN]+`)

// RetrievalTerms keeps user-supplied punctuation and FTS operators out of
// MATCH syntax. There are no language-specific stop words.
func RetrievalTerms(s string) []string {
	var terms []string
	seen := map[string]bool{}
	for _, term := range retrievalTerms.FindAllString(strings.ToLower(s), -1) {
		if !seen[term] {
			terms = append(terms, term)
			seen[term] = true
		}
	}
	return terms
}

func decodeRetrieval(raw []byte, dst any) error {
	if len(raw) > MaxExportBytes {
		return fmt.Errorf("retrieval input exceeds %d bytes", MaxExportBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected one JSON object with known fields")
	}
	return nil
}

func retrievalURL(raw string) (string, error) {
	if _, ok := httpURL(raw); !ok {
		return "", fmt.Errorf("expected an absolute HTTP(S) URL without user information")
	}
	return normalize.Normalize(raw)
}

func ParseQuestionPanel(raw []byte) (seo.QuestionPanel, error) {
	var panel seo.QuestionPanel
	if err := decodeRetrieval(raw, &panel); err != nil {
		return panel, err
	}
	if panel.Version != 1 || len(panel.Questions) == 0 {
		return panel, fmt.Errorf("panel requires version 1 and at least one question")
	}
	ids, wordings := map[string]bool{}, map[string]bool{}
	for i := range panel.Questions {
		q := &panel.Questions[i]
		if strings.TrimSpace(q.ID) == "" || ids[q.ID] || !retrievalLocale.MatchString(q.Locale) || q.Split != "development" && q.Split != "holdout" {
			return panel, fmt.Errorf("question %d requires a unique ID, locale and development or holdout split", i+1)
		}
		ids[q.ID] = true
		for _, query := range append([]string{q.Query}, q.Paraphrases...) {
			terms := RetrievalTerms(query)
			key := strings.ToLower(q.Locale + " " + strings.Join(strings.Fields(query), " "))
			if len(query) > 1024 || len(terms) == 0 || len(terms) > 64 || wordings[key] || len(wordings) >= 5000 {
				return panel, fmt.Errorf("question %d has duplicate, empty or oversized wording or exceeds 5000 trials", i+1)
			}
			wordings[key] = true
		}
		if q.Abstain {
			if q.Primary != "" || len(q.Acceptable) > 0 || len(q.Evidence) > 0 || q.FreshAfter != "" {
				return panel, fmt.Errorf("question %d cannot combine abstention and answer targets", i+1)
			}
		} else {
			if len(q.Evidence) == 0 {
				return panel, fmt.Errorf("question %d requires evidence", i+1)
			}
			primary, err := retrievalURL(q.Primary)
			if err != nil {
				return panel, fmt.Errorf("question %d primary: %w", i+1, err)
			}
			q.Primary = primary
			for j, raw := range q.Acceptable {
				u, err := retrievalURL(raw)
				if err != nil {
					return panel, fmt.Errorf("question %d alternative: %w", i+1, err)
				}
				q.Acceptable[j] = u
			}
			if q.FreshAfter != "" {
				if _, err := time.Parse(time.DateOnly, q.FreshAfter); err != nil {
					return panel, fmt.Errorf("question %d fresh_after must be YYYY-MM-DD", i+1)
				}
			}
		}
		for _, phrases := range [][]string{q.Evidence, q.Unacceptable} {
			if len(phrases) > 32 {
				return panel, fmt.Errorf("question %d has too many phrases", i+1)
			}
			for _, phrase := range phrases {
				if strings.TrimSpace(phrase) == "" || len(phrase) > 1024 {
					return panel, fmt.Errorf("question %d has an empty or oversized phrase", i+1)
				}
			}
		}
	}
	return panel, nil
}

type QueryKey struct{ ID, Query string }

// ParseSearchRecording verifies an owner-provided result list against the
// frozen panel. Missing observations remain distinct from successful no hits.
func ParseSearchRecording(raw []byte, panel seo.QuestionPanel) (*seo.SearchRecording, error) {
	var recording seo.SearchRecording
	if err := decodeRetrieval(raw, &recording); err != nil {
		return nil, err
	}
	_, err := time.Parse(time.RFC3339, recording.RecordedAt)
	if err != nil || recording.Version != 1 || strings.TrimSpace(recording.Source) == "" || recording.Responses == nil {
		return nil, fmt.Errorf("recording requires version 1, source, RFC3339 recorded_at and responses")
	}
	expected := map[QueryKey]bool{}
	for _, q := range panel.Questions {
		for _, wording := range append([]string{q.Query}, q.Paraphrases...) {
			expected[QueryKey{q.ID, wording}] = true
		}
	}
	for i, response := range recording.Responses {
		key := QueryKey{response.ID, response.Query}
		if !expected[key] || response.Unavailable && len(response.Results) > 0 || !response.Unavailable && response.Results == nil {
			return nil, fmt.Errorf("recording %d must be a unique panel wording with explicit results or unavailable=true", i+1)
		}
		delete(expected, key)
		for j, hit := range response.Results {
			u, err := retrievalURL(hit.URL)
			if err != nil {
				return nil, fmt.Errorf("recording %d hit %d: %w", i+1, j+1, err)
			}
			response.Results[j].URL = u
			response.Results[j].Snippet = normalize.Redact(hit.Snippet)
		}
	}
	return &recording, nil
}

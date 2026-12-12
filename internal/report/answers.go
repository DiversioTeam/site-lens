package report

import (
	"crypto/sha256"
	"fmt"
	"math"
	"slices"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// AnswerAudit deliberately has no cross-surface totals. A simulation and an
// observation, or even two different models, describe different populations.
type AnswerAudit struct {
	Version       int               `json:"version"`
	RunID         int64             `json:"run_id"`
	AsOf          string            `json:"crawl_time"`
	PanelHash     string            `json:"panel_sha256"`
	RecordingHash string            `json:"recording_sha256"`
	Worker        *seo.AnswerWorker `json:"worker,omitempty"`
	Coverage      PassageCoverage   `json:"coverage"`
	Groups        []AnswerGroup     `json:"groups"`
}

type AnswerScope struct {
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Provider string `json:"provider"`
	Surface  string `json:"surface"`
	Model    string `json:"model"`
	Mode     string `json:"mode"`
	Day      string `json:"utc_day"`
	Locale   string `json:"locale"`
	Split    string `json:"split"`
}

type AnswerGroup struct {
	AnswerScope
	PanelWordings    int                `json:"panel_wordings"`
	RecordedWordings int                `json:"recorded_wordings"`
	Counts           AnswerCounts       `json:"counts"`
	IntentBounds     AnswerBounds       `json:"intent_bounds"`
	Intents          []AnswerIntent     `json:"intents"`
	Trials           []AnswerAssessment `json:"trials"`
}

type AnswerCounts struct {
	Trials              int            `json:"trials"`
	Answered            int            `json:"answered"`
	Abstained           int            `json:"abstained"`
	Failed              int            `json:"failed"`
	FailureReasons      map[string]int `json:"failure_reasons,omitempty"`
	Mentions            map[string]int `json:"reported_mentions"`
	PrimaryCited        int            `json:"primary_cited"`
	AcceptedCited       int            `json:"approved_source_cited"`
	Verified            int            `json:"verified_span"`
	ExpectedAbstentions int            `json:"available_abstention_cases"`
	CorrectAbstentions  int            `json:"expected_abstentions"`
	Correctness         map[string]int `json:"human_correctness"`
	Support             map[string]int `json:"human_support"`
	Review              int            `json:"needs_review"`
	CostKnown           int            `json:"cost_observations"`
	KnownCostUSDMicros  int64          `json:"known_cost_usd_micros"`
	TotalCostUSDMicros  *int64         `json:"total_cost_usd_micros"`
}

type AnswerBounds struct {
	Intents    int      `json:"recorded_intents"`
	Consistent int      `json:"all_verified_or_expected_abstentions"`
	Unresolved int      `json:"unresolved"`
	Lower      *float64 `json:"lower"`
	Upper      *float64 `json:"upper"`
}

type AnswerIntent struct {
	Intent           string `json:"intent"`
	Wordings         int    `json:"wordings"`
	Trials           int    `json:"trials"`
	Failed           int    `json:"failed"`
	Verified         int    `json:"verified_span"`
	Abstentions      int    `json:"expected_abstentions"`
	Misses           int    `json:"misses"`
	Unknown          int    `json:"unknown"`
	Repeated         int    `json:"repeated_wordings"`
	VariableText     int    `json:"wordings_with_answer_variation"`
	VariableSources  int    `json:"wordings_with_source_variation"`
	VariableEvidence int    `json:"wordings_with_evidence_variation"`
}

type AnswerAssessment struct {
	ID              string                  `json:"id"`
	Intent          string                  `json:"intent"`
	Query           string                  `json:"query"`
	Repeat          int                     `json:"repeat"`
	RecordedAt      string                  `json:"recorded_at"`
	Status          string                  `json:"status"`
	Failure         string                  `json:"failure,omitempty"`
	CostUSDMicros   *int64                  `json:"cost_usd_micros"`
	ExpectedAbstain bool                    `json:"expected_abstain"`
	Mention         string                  `json:"reported_mention,omitempty"`
	AnswerHash      string                  `json:"answer_sha256,omitempty"`
	Answer          string                  `json:"answer,omitempty"`
	PrimaryRank     int                     `json:"primary_rank,omitempty"`
	AcceptedRank    int                     `json:"approved_rank,omitempty"`
	EvidenceRank    int                     `json:"verified_span_rank,omitempty"`
	Citations       []CitationAssessment    `json:"citations,omitempty"`
	Outcome         string                  `json:"evidence_outcome"`
	Adjudication    *seo.AnswerAdjudication `json:"adjudication,omitempty"`
	Review          []string                `json:"review,omitempty"`
	Baselines       []AnswerBaseline        `json:"baselines"`
}

type CitationAssessment struct {
	Rank        int    `json:"rank"`
	URL         string `json:"url"`
	Approved    bool   `json:"approved"`
	Claim       string `json:"claim"`
	Span        string `json:"span"`
	Status      string `json:"status"`
	Passage     int    `json:"passage,omitempty"`
	PassageHash string `json:"passage_sha256,omitempty"`
	SourceDate  string `json:"source_date,omitempty"`
	Start       *int   `json:"start_byte,omitempty"`
	End         *int   `json:"end_byte_exclusive,omitempty"`
}

type AnswerBaseline struct {
	Method               string `json:"method"`
	Available            bool   `json:"available"`
	NoResults            bool   `json:"no_results"`
	ApprovedRank         int    `json:"approved_rank,omitempty"`
	TopThreeEvidenceRank int    `json:"evidence_rank_in_top_three,omitempty"`
}

// SummarizeAnswers keeps repeated wordings as trials while making each
// recorded intent count once in the sensitivity bounds. Missing observations
// for an entire intent cannot be imputed from another source.
func SummarizeAnswers(group *AnswerGroup) error {
	type variant struct {
		observed                                 int
		text, sources, outcome                   string
		variesText, variesSources, variesOutcome bool
	}
	type intent struct {
		AnswerIntent
		queries map[[2]string]*variant
	}
	bins := map[string]*intent{}
	c := AnswerCounts{Trials: len(group.Trials), FailureReasons: map[string]int{}, Mentions: map[string]int{}, Correctness: map[string]int{}, Support: map[string]int{}}
	for _, trial := range group.Trials {
		i := bins[trial.Intent]
		if i == nil {
			i = &intent{AnswerIntent: AnswerIntent{Intent: trial.Intent}, queries: map[[2]string]*variant{}}
			bins[trial.Intent] = i
		}
		i.Trials++
		key := [2]string{trial.ID, trial.Query}
		v := i.queries[key]
		if v == nil {
			v = &variant{}
			i.queries[key] = v
		}
		if trial.CostUSDMicros != nil {
			if *trial.CostUSDMicros < 0 || *trial.CostUSDMicros > math.MaxInt64-c.KnownCostUSDMicros {
				return fmt.Errorf("invalid or excessive answer cost")
			}
			c.CostKnown++
			c.KnownCostUSDMicros += *trial.CostUSDMicros
		}
		if trial.Status == "failed" {
			c.Failed++
			c.FailureReasons[trial.Failure]++
			i.Failed++
			continue
		}
		if trial.Status == "answered" {
			c.Answered++
		} else {
			c.Abstained++
		}
		if trial.ExpectedAbstain {
			c.ExpectedAbstentions++
		}
		if trial.PrimaryRank > 0 {
			c.PrimaryCited++
		}
		if trial.AcceptedRank > 0 {
			c.AcceptedCited++
		}
		c.Mentions[trial.Mention]++
		if trial.Adjudication == nil {
			c.Correctness["unreviewed"]++
			c.Support["unreviewed"]++
		} else {
			c.Correctness[trial.Adjudication.Correctness]++
			c.Support[trial.Adjudication.Support]++
		}
		if len(trial.Review) > 0 {
			c.Review++
		}
		switch trial.Outcome {
		case "verified_span":
			i.Verified++
			c.Verified++
		case "expected_abstention":
			i.Abstentions++
			c.CorrectAbstentions++
		case "miss":
			i.Misses++
		default:
			i.Unknown++
		}
		h := sha256.New()
		for _, citation := range trial.Citations {
			fmt.Fprintf(h, "%d:%s", len(citation.URL), citation.URL)
		}
		sources := string(h.Sum(nil))
		if v.observed > 0 {
			v.variesText = v.variesText || v.text != trial.AnswerHash
			v.variesSources = v.variesSources || v.sources != sources
			v.variesOutcome = v.variesOutcome || v.outcome != trial.Outcome
		}
		v.observed++
		v.text, v.sources, v.outcome = trial.AnswerHash, sources, trial.Outcome
	}
	if c.CostKnown == c.Trials && c.Trials > 0 {
		c.TotalCostUSDMicros = new(c.KnownCostUSDMicros)
	}
	group.Counts = c
	group.Intents = nil
	group.RecordedWordings = 0
	b := AnswerBounds{Intents: len(bins)}
	for _, i := range bins {
		i.Wordings = len(i.queries)
		group.RecordedWordings += i.Wordings
		for _, v := range i.queries {
			if v.observed >= 2 {
				i.Repeated++
			}
			if v.variesText {
				i.VariableText++
			}
			if v.variesSources {
				i.VariableSources++
			}
			if v.variesOutcome {
				i.VariableEvidence++
			}
		}
		if i.Misses == 0 {
			if i.Unknown+i.Failed > 0 {
				b.Unresolved++
			} else {
				b.Consistent++
			}
		}
		group.Intents = append(group.Intents, i.AnswerIntent)
	}
	slices.SortFunc(group.Intents, func(a, b AnswerIntent) int {
		if a.Intent < b.Intent {
			return -1
		}
		if a.Intent > b.Intent {
			return 1
		}
		return 0
	})
	if b.Intents > 0 {
		b.Lower = new(float64(b.Consistent) / float64(b.Intents))
		b.Upper = new(float64(b.Consistent+b.Unresolved) / float64(b.Intents))
	}
	group.IntentBounds = b
	return nil
}

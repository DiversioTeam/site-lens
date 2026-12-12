package analytics

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func answerExample(t *testing.T) ([]byte, []byte) {
	t.Helper()
	panel, err := os.ReadFile("../../testdata/retrieval/panel.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../testdata/review/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	return raw, panel
}
func answerBytes(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAnswerRecordingFrozenFixture(t *testing.T) {
	raw, panel := answerExample(t)
	parsed, err := ParseAnswerRecording(raw, panel, 1)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.RunID != 1 || len(parsed.Trials) != 11 || parsed.Worker != nil {
		t.Fatalf("unexpected fixture shape %+v", parsed)
	}
	rows := parsed.Trials
	if rows[0].Adjudication.Correctness != "correct" || rows[1].Adjudication.Support != "unsupported" || rows[1].Repeat != 2 || rows[1].Citations[0].Claim != "CAD 8 per employee per year" {
		t.Fatal("claim and conflicting quote must both survive")
	}
	if rows[2].Query != "Pulse pricing" || len(rows[2].Citations) != 2 || rows[2].Adjudication != nil || rows[3].Failure != "outage" || rows[3].CostUSDMicros != nil || *rows[5].CostUSDMicros != 0 {
		t.Fatal("missing, measured zero or source order lost")
	}
	if !strings.Contains(rows[6].Answer, "<script>") || rows[8].Kind != "simulated" || rows[9].Failure != "budget_exhausted" || rows[10].Status != "abstained" {
		t.Fatal("lost adversarial or simulated evidence")
	}
	replay, err := ParseAnswerRecording(answerBytes(t, parsed), panel, 1)
	if err != nil || !reflect.DeepEqual(parsed, replay) {
		t.Fatalf("replay %v", err)
	}
	if _, err := ParseAnswerRecording(raw, panel, 2); err == nil {
		t.Fatal("run mismatch accepted")
	}
	if _, err := ParseAnswerRecording(raw, append(panel, '\n'), 1); err == nil {
		t.Fatal("panel byte change accepted")
	}
}

func TestAnswerRecordingRejectsUnboundOrInvalidEvidence(t *testing.T) {
	raw, panel := answerExample(t)
	for name, edit := range map[string]func(*seo.AnswerRecording){
		"future version": func(r *seo.AnswerRecording) { r.Version = 2 },
		"missing trials": func(r *seo.AnswerRecording) { r.Trials = nil },
		"repeated trial": func(r *seo.AnswerRecording) { r.Trials = append(r.Trials, r.Trials[0]) },
		"same UTC date": func(r *seo.AnswerRecording) {
			v := r.Trials[2]
			v.RecordedAt = "2026-12-12T00:01:00+08:00"
			r.Trials = append(r.Trials, v)
		},
		"query":                    func(r *seo.AnswerRecording) { r.Trials[1].Query += " " },
		"question":                 func(r *seo.AnswerRecording) { r.Trials[1].ID = "sample" },
		"locale":                   func(r *seo.AnswerRecording) { r.Trials[0].Locale = "en-US" },
		"unrelated intent":         func(r *seo.AnswerRecording) { r.Trials[2].Intent = "other" },
		"cross split intent":       func(r *seo.AnswerRecording) { r.Trials[7].Intent = "price" },
		"unknown source":           func(r *seo.AnswerRecording) { r.Trials[0].Source = "" },
		"provider URL":             func(r *seo.AnswerRecording) { r.Trials[0].Provider = "https://provider.example" },
		"unsafe label":             func(r *seo.AnswerRecording) { r.Trials[0].Model = "../other" },
		"missing surface":          func(r *seo.AnswerRecording) { r.Trials[0].Surface = "" },
		"missing mode":             func(r *seo.AnswerRecording) { r.Trials[0].Mode = "" },
		"local observed":           func(r *seo.AnswerRecording) { r.Trials[0].Source = "BAML-LOCAL" },
		"unknown class":            func(r *seo.AnswerRecording) { r.Trials[0].Kind = "modeled" },
		"missing date":             func(r *seo.AnswerRecording) { r.Trials[0].RecordedAt = "2026-12-11" },
		"missing repeat":           func(r *seo.AnswerRecording) { r.Trials[0].Repeat = 0 },
		"too many repeats":         func(r *seo.AnswerRecording) { r.Trials[0].Repeat = 101 },
		"negative cost":            func(r *seo.AnswerRecording) { r.Trials[0].CostUSDMicros = new(int64(-1)) },
		"unsafe cost":              func(r *seo.AnswerRecording) { r.Trials[0].CostUSDMicros = new(int64(1_000_000_000_001)) },
		"unknown mention":          func(r *seo.AnswerRecording) { r.Trials[0].Mention = "yes" },
		"unclassified success":     func(r *seo.AnswerRecording) { r.Trials[0].Mention = "" },
		"missing answer":           func(r *seo.AnswerRecording) { r.Trials[0].Answer = " " },
		"oversized answer":         func(r *seo.AnswerRecording) { r.Trials[0].Answer += strings.Repeat("a", 16384) },
		"bad answer credential":    func(r *seo.AnswerRecording) { r.Trials[0].Answer += " https://example.org/?token=private-fake" },
		"unknown failure":          func(r *seo.AnswerRecording) { r.Trials[3].Failure = "error" },
		"failed with answer":       func(r *seo.AnswerRecording) { r.Trials[3].Answer = "result" },
		"failed with review":       func(r *seo.AnswerRecording) { r.Trials[3].Adjudication = r.Trials[0].Adjudication },
		"abstained with citation":  func(r *seo.AnswerRecording) { r.Trials[5].Citations = r.Trials[0].Citations },
		"claim absent from answer": func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].Claim = "Different claim" },
		"empty evidence span":      func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].Span = "" },
		"relative citation":        func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].URL = "/pricing/" },
		"token in citation":        func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].URL += "?token=private-fake" },
		"citation userinfo":        func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].URL = "https://someone@example.org/" },
		"bad port":                 func(r *seo.AnswerRecording) { r.Trials[0].Citations[0].URL = "https://example.org:99999/" },
		"duplicate citation": func(r *seo.AnswerRecording) {
			c := r.Trials[0].Citations[0]
			r.Trials[0].Citations = append(r.Trials[0].Citations, c)
		},
		"too many citations":         func(r *seo.AnswerRecording) { r.Trials[0].Citations = make([]seo.AnswerCitation, 25) },
		"undated review":             func(r *seo.AnswerRecording) { r.Trials[0].Adjudication.ReviewedAt = "2026-11-01T00:00:00Z" },
		"missing reviewer":           func(r *seo.AnswerRecording) { r.Trials[0].Adjudication.Reviewer = "" },
		"missing rationale":          func(r *seo.AnswerRecording) { r.Trials[0].Adjudication.Reason = "" },
		"unjudged correctness":       func(r *seo.AnswerRecording) { r.Trials[0].Adjudication.Correctness = "true" },
		"invalid support":            func(r *seo.AnswerRecording) { r.Trials[0].Adjudication.Support = "not_applicable" },
		"support without a citation": func(r *seo.AnswerRecording) { r.Trials[5].Adjudication.Support = "supported" },
	} {
		t.Run(name, func(t *testing.T) {
			var r seo.AnswerRecording
			if err := json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			edit(&r)
			if _, err := ParseAnswerRecording(answerBytes(t, r), panel, 1); err == nil || strings.Contains(err.Error(), "private-fake") {
				t.Fatalf("accepted unsafe record or exposed text %v", err)
			}
		})
	}
}

func TestAnswerRecordingWorkerAndUncitedAnswers(t *testing.T) {
	raw, panel := answerExample(t)
	r, err := ParseAnswerRecording(raw, panel, 1)
	if err != nil {
		t.Fatal(err)
	}
	r.Worker = &seo.AnswerWorker{Version: "1.0.0", PromptSHA256: strings.Repeat("a", 64), LogSHA256: strings.Repeat("b", 64)}
	if _, err := ParseAnswerRecording(answerBytes(t, r), panel, 1); err == nil {
		t.Fatal("worker labeled observed")
	}
	r.Trials = r.Trials[8:]
	r.Trials[0].Source = "baml-local"
	r.Trials[0].Model = "example/model:run-2"
	r.Trials[0].Citations = nil
	// A separate calendar day starts another group and permits repeat 1.
	again := r.Trials[0]
	again.RecordedAt = "2026-12-12T00:00:00Z"
	r.Trials = append(r.Trials, again)
	if _, err := ParseAnswerRecording(answerBytes(t, r), panel, 1); err != nil {
		t.Fatal(err)
	}
	r.Worker.LogSHA256 = "incomplete"
	if _, err := ParseAnswerRecording(answerBytes(t, r), panel, 1); err == nil {
		t.Fatal("invalid digest")
	}
}

func TestAnswerRecordingStrictEnvelope(t *testing.T) {
	raw, panel := answerExample(t)
	for _, bad := range [][]byte{
		bytes.Replace(raw, []byte(`"version": 1`), []byte(`"version": 1,"version":1`), 1),
		bytes.Replace(raw, []byte(`"kind": "observed"`), []byte(`"kind":"simulated","KIND":"observed"`), 1),
		bytes.Replace(raw, []byte(`"run_id": 1`), []byte(`"run_id": 1,"unrecognized":true`), 1),
		bytes.Replace(raw, []byte(`"repeat": 1`), []byte(`"repeat": null`), 1),
		append(bytes.Clone(raw), []byte("{}")...),
		append(bytes.Clone(raw), 255),
		[]byte(`{"trials":[` + strings.Repeat("{},", 5000) + `{}]}`),
	} {
		if _, err := ParseAnswerRecording(bad, panel, 1); err == nil {
			t.Fatal("accepted ambiguous recording")
		}
	}
	altered := bytes.Replace(panel, []byte(`"version": 1`), []byte(`"version":1,"version":1`), 1)
	rebound := bytes.Replace(raw, fmt.Appendf(nil, "%x", sha256.Sum256(panel)), fmt.Appendf(nil, "%x", sha256.Sum256(altered)), 1)
	if _, err := ParseAnswerRecording(rebound, altered, 1); err == nil {
		t.Fatal("accepted ambiguous panel")
	}
}

package analytics

import (
	"strings"
	"testing"
)

func TestQuestionPanelValidation(t *testing.T) {
	raw := `{"version":1,"questions":[{"id":"cost","split":"holdout","locale":"en","query":"Plan OR cost","primary":"https://example.test/price?token=private","evidence":["8 CAD"]}]}`
	panel, err := ParseQuestionPanel([]byte(raw))
	if err != nil || strings.Contains(panel.Questions[0].Primary, "private") {
		t.Fatalf("normalized panel = %+v, %v", panel, err)
	}
	for _, invalid := range []string{
		strings.Replace(raw, "holdout", "live", 1),
		strings.Replace(raw, "https://", "javascript:", 1),
		strings.Replace(raw, "evidence", "unknown_field", 1),
		strings.Replace(raw, `"8 CAD"`, `""`, 1),
		strings.Replace(raw, `"primary"`, `"abstain":true,"primary"`, 1),
		strings.Replace(raw, `"primary"`, `"paraphrases":["plan or COST"],"primary"`, 1),
		raw + " {}",
	} {
		if _, err := ParseQuestionPanel([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid question panel %s", invalid)
		}
	}
	rec := `{"version":1,"source":"example","recorded_at":"2026-12-11T00:00:00Z","responses":[{"id":"cost","query":"Plan OR cost","results":[]}]}`
	if _, err := ParseSearchRecording([]byte(rec), panel); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(rec, "Plan OR cost", "other", 1),
		strings.Replace(rec, `"results":[]`, `"results":null`, 1),
		strings.Replace(rec, `"results":[]`, `"results":[{"url":"file:///test"}]`, 1),
		strings.Replace(rec, `"results":[]`, `"results":[]},{"id":"cost","query":"Plan OR cost","results":[]`, 1),
	} {
		if _, err := ParseSearchRecording([]byte(invalid), panel); err == nil {
			t.Errorf("accepted invalid recording %s", invalid)
		}
	}
}

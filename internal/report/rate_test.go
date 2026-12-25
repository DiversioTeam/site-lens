package report

import "testing"

func TestRateLimitDeferred(t *testing.T) {
	code := 429
	e := indexRun(RunSnapshot{Attempts: []AttemptFact{{URL: "a", StatusCode: &code}}})
	if e.broken(e.attempts["a"]) {
		t.Fatal("rate limit marked broken")
	}
}

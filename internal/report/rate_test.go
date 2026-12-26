package report

import "testing"

func TestRateLimitDeferred(t *testing.T) {
	code := 429
	e := indexRun(RunSnapshot{Attempts: []AttemptFact{{URL: "a", StatusCode: &code}}})
	if e.broken(e.attempts["a"]) {
		t.Fatal("rate limit marked broken")
	}
	// Another page may forward to a host that was put aside. Then there is no code at all.
	e = indexRun(RunSnapshot{Attempts: []AttemptFact{{URL: "b", ErrorType: "rate_limited"}}})
	if e.broken(e.attempts["b"]) {
		t.Fatal("a deferred redirect marked broken")
	}
}

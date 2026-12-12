package analytics

import (
	"os"
	"strings"
	"testing"
)

func TestClaimPlanContract(t *testing.T) {
	const origin = "https://example.org"
	example, err := os.ReadFile("../../testdata/review/claims.json")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ParseClaimPlan(example, origin+"/news/")
	if err != nil || len(plan.Claims) != 2 || plan.Claims[0].URLs[0] != origin+"/pricing/" || plan.Claims[0].Revisions[0].Until != "2026-01-01" {
		t.Fatalf("decoded %+v %v", plan, err)
	}
	base := `{"version":1,"history":[1],"claims":[{"id":"q","subject":"Pulse","owner":"Editor","locale":"en","retest":"Check","urls":["/plan"],"revisions":[{"from":"2024-01-01","value":"8"},{"from":"2025-01-01","value":"9"}]}]}`
	if _, err := ParseClaimPlan([]byte(base), origin); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{
		{`"version":1`, `"version":1,"Version":1`}, {`"history":[1]`, `"history":[1,1]`}, {`"history":[1]`, `"history":null`},
		{`"id":"q"`, `"id":"q","typo":true`}, {`"owner":"Editor"`, `"owner":""`}, {`"retest":"Check"`, `"retest":" "`},
		{`"en"`, `"en_US"`}, {`"/plan"`, `"/plan","https://EXAMPLE.org:443/plan"`}, {`"/plan"`, `"//outside.example/plan"`},
		{`"/plan"`, `"https://other.example/plan"`}, {`"/plan"`, `"/x?token=raw-private"`}, {`"/plan"`, `"/x#section"`},
		{`"2024-01-01"`, `"2024-02-30"`}, {`"2025-01-01"`, `"2024-01-01"`},
		{`"value":"8"`, `"value":"8","until":"2025-01-03"`}, {`"value":"8"`, `"value":"8","source":"https://auth:raw-private@example.org/"`},
		{`"value":"8"`, `"value":"8","entity":{"type":"Offer","fields":{}}`},
		{`"value":"8"`, `"value":"8","entity":{"type":"Offer","fields":{"price":"1","price":"2"}}`},
	} {
		raw := strings.Replace(base, bad[0], bad[1], 1)
		if _, err := ParseClaimPlan([]byte(raw), origin); err == nil || strings.Contains(err.Error(), "raw-private") {
			t.Errorf("unsafe or ambiguous input accepted or exposed: %q", bad[0])
		}
	}
	for _, bad := range []string{base + "{}", strings.Repeat(" ", 1<<20) + base} {
		if _, err := ParseClaimPlan([]byte(bad), origin); err == nil {
			t.Fatal("accepted oversized or trailing JSON")
		}
	}
}

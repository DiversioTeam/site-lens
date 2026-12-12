package seo

import "testing"

func TestEntityReviewCountsSeparateMissingEvidenceAndConflicts(t *testing.T) {
	unknown := EntityFinding{Code: "unverified_field"}
	conflict := EntityFinding{Code: "visible_conflict", Visible: &EntityWitness{Passage: 4}}
	var c EntityCoverage
	c.Add(EntityPage{Findings: []EntityFinding{unknown, unknown}})
	c.Add(EntityPage{Findings: []EntityFinding{unknown, conflict, conflict}})
	c.Add(EntityPage{Findings: []EntityFinding{{Code: "price_qualifier"}}})
	c.Add(EntityPage{})
	if c.Pages != 4 || c.Review != 3 || c.VisibleConflicts != 1 || c.UnverifiedOnly != 1 {
		t.Fatal(c)
	}
}

func TestEntityProfileSettings(t *testing.T) {
	good := EntityProfile{Prefix: "/news/", Type: "article", Required: []string{"author.name", "datePublished"}}
	if err := ValidateEntityProfiles([]EntityProfile{good}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]EntityProfile{
		{good, good}, {{Prefix: "/news", Type: "made-up"}}, {{Prefix: "https://example.org/", Type: "offer"}},
		{{Prefix: "/../private/", Type: "offer"}}, {{Prefix: "/about", Type: "organization", Required: []string{"name", "name"}}},
		{{Prefix: "/", Type: "course", Required: []string{"with space"}}},
	} {
		if err := ValidateEntityProfiles(bad); err == nil {
			t.Errorf("invalid settings allowed %+v", bad)
		}
	}
}

package extract

import (
	"strings"
	"testing"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

func TestTemplateVariableLeakRule(t *testing.T) {
	engine := NewIssueRuleEngine()

	cases := []struct {
		name       string
		page       IssuePage
		wantMatch  bool
		wantTokens []string
		wantFields []string
	}{
		{
			name: "yoast title and og leak",
			page: IssuePage{
				RunID:           1,
				URL:             "https://example.com/blog/post-1/",
				StatusCode:      200,
				ContentType:     "text/html",
				Title:           "%%title%% %%page%% | %%sitename%%",
				MetaDescription: "Explore %%title%% for teams.",
				H1:              "Real Heading",
				OGTags:          map[string][]string{"og:title": {"%%title%%"}},
			},
			wantMatch:  true,
			wantTokens: []string{"%%title%%", "%%page%%", "%%sitename%%"},
			wantFields: []string{"title", "meta_description", "og:title"},
		},
		{
			name: "case-insensitive og metadata keys still detected",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/blog/post-case/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Valid Title For Example Page",
				H1:          "Real Heading",
				OGTags:      map[string][]string{"OG:TITLE": {"%%title%%"}},
			},
			wantMatch:  true,
			wantTokens: []string{"%%title%%"},
			wantFields: []string{"og:title"},
		},
		{
			name: "mustache placeholder in h1 and twitter description",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/blog/post-2/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Valid Title For Example Page",
				H1:          "{{ page.heading }}",
				TwitterTags: map[string][]string{"TWITTER:DESCRIPTION": {"Summary for {{title}}"}},
			},
			wantMatch:  true,
			wantTokens: []string{"{{ page.heading }}", "{{title}}"},
			wantFields: []string{"h1", "twitter:description"},
		},
		{
			name: "aioseo token in title",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/blog/post-3/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "%post_title% | Example",
				H1:          "Valid Heading",
			},
			wantMatch:  true,
			wantTokens: []string{"%post_title%"},
			wantFields: []string{"title"},
		},
		{
			name: "placeholder-only title with template word in brand is still flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/templates/landing/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "%%title%% | Evergreen Templates",
				H1:          "Valid Heading",
			},
			wantMatch:  true,
			wantTokens: []string{"%%title%%"},
			wantFields: []string{"title"},
		},
		{
			name: "placeholder-only title with template and guide words in brand is still flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/templates/guide-landing/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "%%title%% | Evergreen Templates Guide",
				H1:          "Valid Heading",
			},
			wantMatch:  true,
			wantTokens: []string{"%%title%%"},
			wantFields: []string{"title"},
		},
		{
			name: "template token name itself does not self-exempt as documentation",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/kitchen-cabinets/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Kitchen Cabinets | {{template}}",
				H1:          "Valid Heading",
			},
			wantMatch:  true,
			wantTokens: []string{"{{template}}"},
			wantFields: []string{"title"},
		},
		{
			name: "tutorial subtitle containing mustache syntax and token is not flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/docs/getting-started-mustache/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Getting started - Mustache syntax for {{title}}",
				H1:          "Getting started with Mustache",
			},
			wantMatch: false,
		},
		{
			name: "product category prefix containing liquid does not exempt leaked token",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/shop/liquid-soap/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Liquid Soap - Buy {{title}} online today",
				H1:          "Liquid Soap",
			},
			wantMatch:  true,
			wantTokens: []string{"{{title}}"},
			wantFields: []string{"title"},
		},
		{
			name: "product category prefix control bar soap flags leaked token identically",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/shop/bar-soap/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Bar Soap - Buy {{title}} online today",
				H1:          "Bar Soap",
			},
			wantMatch:  true,
			wantTokens: []string{"{{title}}"},
			wantFields: []string{"title"},
		},
		{
			name: "syntax-teaching prefix before subtitle containing token in prose is not flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/docs/mustache-heading/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Mustache syntax - Rendering {{title}} in a heading",
				H1:          "Rendering {{title}} in Mustache",
			},
			wantMatch: false,
		},
		{
			name: "intentional mustache documentation title is not flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/docs/mustache-guide/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Guide to Mustache: using {{title}} in templates",
				H1:          "Using {{title}} in Mustache templates",
			},
			wantMatch: false,
		},
		{
			name: "intentional yoast documentation title is not flagged",
			page: IssuePage{
				RunID:       1,
				URL:         "https://example.com/docs/yoast-vars/",
				StatusCode:  200,
				ContentType: "text/html",
				Title:       "Guide to Yoast %%title%% Variables",
				H1:          "Guide to Yoast %%title%% Variables",
			},
			wantMatch: false,
		},
		{
			name: "normal percentages do not false positive",
			page: IssuePage{
				RunID:           1,
				URL:             "https://example.com/pricing/",
				StatusCode:      200,
				ContentType:     "text/html",
				Title:           "Save 50% on Annual Plans | Example",
				MetaDescription: "100% transparent pricing with 25% team discounts.",
				H1:              "Pricing with 0% hidden fees",
			},
			wantMatch: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues := engine.AnalyzePages([]IssuePage{tc.page})
			var found *seo.DetectedIssue
			for i := range issues {
				if issues[i].Code == IssueCodeTemplateVariableLeak {
					found = &issues[i]
					break
				}
			}
			if !tc.wantMatch {
				if found != nil {
					t.Fatalf("unexpected template_variable_leak issue: %+v", *found)
				}
				return
			}
			if found == nil {
				t.Fatalf("expected %s issue, got %+v", IssueCodeTemplateVariableLeak, issues)
			}
			want := seo.IssueError
			if tc.wantFields[0] == "h1" {
				want = seo.IssueWarning
			}
			if found.Severity != want {
				t.Fatalf("severity = %q, want %q", found.Severity, want)
			}
			for _, field := range tc.wantFields {
				if !strings.Contains(found.Details, field) {
					t.Errorf("details %q missing field %q", found.Details, field)
				}
			}
			for _, token := range tc.wantTokens {
				if !strings.Contains(found.Details, token) {
					t.Errorf("details %q missing token %q", found.Details, token)
				}
			}
		})
	}
}

func TestStaleYearInTitleRule(t *testing.T) {
	cases := []struct {
		name          string
		title         string
		referenceYear int
		wantMatch     bool
	}{
		{
			name:          "stale parenthetical guide year",
			title:         "Recruiting Strategy (2024 Guide) | Example",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "stale parenthetical guide year with hyphenated brand",
			title:         "Recruiting Strategy (2024 Guide) | Example-Co",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "stale parenthetical guide year with brand containing word guide",
			title:         "Hiring (2024 Guide) | Tom's Guide",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "stale parenthetical guide year with spaced colon brand delimiter",
			title:         "Hiring (2024 Guide) : Example",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "stale in-year suffix with guide keyword",
			title:         "Workplace Sourcing Playbook in 2024 | Example",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "stale for-year suffix with checklist keyword",
			title:         "Manager Checklist for 2025",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "year range ending in current year is not stale",
			title:         "Hiring Guide for 2024-2026",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "spaced en-dash year range ending in current year is not stale",
			title:         "Hiring Guide for 2024 – 2026",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "unbranded playbook with spaced dash matches stale year",
			title:         "Recruiting – Playbook in 2024",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "branded playbook with spaced dash matches stale year identically",
			title:         "Recruiting – Playbook in 2024 | Example",
			referenceYear: 2026,
			wantMatch:     true,
		},
		{
			name:          "historical event title is not flagged",
			title:         "Olympic Games in 2024",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "historical report title is not flagged",
			title:         "Tax Revenue in 2024 | Example",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "current year is not stale",
			title:         "Pay Transparency Guide (2026 Guide) | Example",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "updated for current year is not stale without brand",
			title:         "Hiring Guide for 2024 - Updated for 2026",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "updated for current year is not stale with brand",
			title:         "Hiring Guide for 2024 - Updated for 2026 | Example",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "historical legislation mid-title is not flagged",
			title:         "Worker Protection Act 2023 Compliance Guide | Example",
			referenceYear: 2026,
			wantMatch:     false,
		},
		{
			name:          "disabled when reference year is zero",
			title:         "Recruiting Strategy (2024 Guide) | Example",
			referenceYear: 0,
			wantMatch:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := NewIssueRuleEngine()
			engine.ReferenceYear = tc.referenceYear
			issues := engine.AnalyzePages([]IssuePage{
				{
					RunID:       1,
					URL:         "https://example.com/guide/",
					StatusCode:  200,
					ContentType: "text/html",
					Title:       tc.title,
					H1:          "Guide Heading",
				},
			})
			matched := false
			for _, issue := range issues {
				if issue.Code == IssueCodeStaleYearInTitle {
					matched = true
					break
				}
			}
			if matched != tc.wantMatch {
				t.Fatalf("stale_year_in_title matched=%v, want %v (title=%q refYear=%d)", matched, tc.wantMatch, tc.title, tc.referenceYear)
			}
		})
	}
}

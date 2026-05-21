package filter

import (
	"testing"
)

func TestGlobToRegex(t *testing.T) {
	tests := []struct {
		glob    string
		matches []string
		skips   []string
	}{
		{
			glob:    "/wp-admin/*",
			matches: []string{"/wp-admin/index.php", "/wp-admin/"},
			skips:   []string{"/wp-content/", "/wp-admin"},
		},
		{
			glob:    "/blog/**",
			matches: []string{"/blog/2024/post", "/blog/2024/01/01/slug"},
			skips:   []string{"/blog", "/other"},
		},
		{
			glob:    "*.php",
			matches: []string{"index.php", "wp-login.php"},
			skips:   []string{"index.html", "style.css"},
		},
		{
			glob:    "/login*",
			matches: []string{"/login", "/login.php", "/login?redirect=/"},
			skips:   []string{"/log", "/auth/login"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.glob, func(t *testing.T) {
			reStr := globToRegex(tt.glob)
			re, err := compilePattern(Rule{Type: RulePath, Pattern: tt.glob})
			if err != nil {
				t.Fatalf("compilePattern error: %v (regex: %s)", err, reStr)
			}
			for _, m := range tt.matches {
				if !re.MatchString(m) {
					t.Errorf("pattern %q (regex: %s) should match %q", tt.glob, reStr, m)
				}
			}
			for _, s := range tt.skips {
				if re.MatchString(s) {
					t.Errorf("pattern %q (regex: %s) should NOT match %q", tt.glob, reStr, s)
				}
			}
		})
	}
}

func TestCompiledSet_Exclude(t *testing.T) {
	fs := &FilterSet{
		Exclude: []Rule{
			{Type: RulePath, Pattern: "/wp-admin/*"},
			{Type: RulePath, Pattern: "/cart/*"},
			{Type: RuleExt, Pattern: "pdf"},
		},
	}

	cs, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path    string
		allowed bool
	}{
		{"/wp-admin/index.php", false},
		{"/cart/checkout", false},
		{"/about", true},
		{"/document.pdf", false},
		{"/page", true},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			result := cs.Match(tt.path, "", "example.com")
			if result.Allowed != tt.allowed {
				t.Errorf("Match(%q) allowed=%v, want %v (reason: %s)", tt.path, result.Allowed, tt.allowed, result.Reason)
			}
		})
	}
}

func TestCompiledSet_IncludeOnly(t *testing.T) {
	fs := &FilterSet{
		Include: []Rule{
			{Type: RulePath, Pattern: "/blog/**"},
			{Type: RulePath, Pattern: "/about"},
		},
	}

	cs, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}

	if cs.Match("/", "", "example.com").Allowed {
		t.Error("root should not be allowed (not in includes)")
	}
	if !cs.Match("/blog/post", "", "example.com").Allowed {
		t.Error("blog post should be allowed")
	}
	if !cs.Match("/about", "", "example.com").Allowed {
		t.Error("about should be allowed")
	}
}

func TestParseExclusionPatterns(t *testing.T) {
	input := `
# Comment line
/wp-admin/*
/cart/*

/login*
`
	fs := ParseExclusionPatterns(input)
	if len(fs.Exclude) != 3 {
		t.Fatalf("expected 3 exclusions, got %d", len(fs.Exclude))
	}

	cs, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}

	if cs.Match("/wp-admin/index.php", "", "example.com").Allowed {
		t.Error("wp-admin should be excluded")
	}
	if cs.Match("/login", "", "example.com").Allowed {
		t.Error("login should be excluded")
	}
	if !cs.Match("/about", "", "example.com").Allowed {
		t.Error("about should be allowed")
	}
}

func TestCompiledSet_RegexRule(t *testing.T) {
	fs := &FilterSet{
		Exclude: []Rule{
			{Type: RulePath, Pattern: `^/user/\d+/profile$`, IsRegex: true},
		},
	}

	cs, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}

	if cs.Match("/user/123/profile", "", "example.com").Allowed {
		t.Error("regex should exclude /user/123/profile")
	}
	if !cs.Match("/user/profile", "", "example.com").Allowed {
		t.Error("regex should allow /user/profile")
	}
}

func TestCompiledSet_Negate(t *testing.T) {
	fs := &FilterSet{
		Exclude: []Rule{
			{Type: RulePath, Pattern: "/hidden/*"},
			{Type: RulePath, Pattern: "/hidden/visible", Negate: true},
		},
	}

	cs, err := fs.Compile()
	if err != nil {
		t.Fatal(err)
	}

	if cs.Match("/hidden/secret", "", "example.com").Allowed {
		t.Error("should exclude /hidden/secret")
	}
	if !cs.Match("/hidden/visible", "", "example.com").Allowed {
		t.Error("should allow /hidden/visible (negated exclude)")
	}
}

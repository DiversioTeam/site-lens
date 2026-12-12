// Package filter provides a DSL for include/exclude crawl rules and issue
// suppression patterns. The same filter engine is used for both crawl-time
// URL filtering and issue-exclusion rules.
//
// Design principles:
//   - Patterns are glob-style with optional explicit regex support.
//   - Path patterns match against URL path component.
//   - Query patterns match against query string.
//   - Domain patterns match against host.
//   - Filters composed via AND/OR logic.
//   - Filter decisions are recorded so capping/skipping is explicit.
package filter

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Rule is a single filter rule.
type Rule struct {
	// Type determines what part of the URL the pattern matches against.
	Type RuleType `json:"type"`

	// Pattern is the glob or regex pattern.
	Pattern string `json:"pattern"`

	// IsRegex indicates the pattern is a full regex, not a glob.
	IsRegex bool `json:"is_regex,omitempty"`

	// Negate inverts the match result.
	Negate bool `json:"negate,omitempty"`
}

// RuleType specifies which URL component a rule targets.
type RuleType string

const (
	RulePath   RuleType = "path"   // match against URL path
	RuleQuery  RuleType = "query"  // match against query string
	RuleDomain RuleType = "domain" // match against host
	RuleExt    RuleType = "ext"    // match against file extension
)

// FilterSet is a collection of include and exclude rules.
type FilterSet struct {
	Include []Rule `json:"include,omitempty"`
	Exclude []Rule `json:"exclude,omitempty"`
}

// Decision records why a URL was included or excluded.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"` // rule ID or description
	Matched Rule   `json:"matched,omitempty"`
}

// MatchResult is the outcome of applying a filter set to a URL.
type MatchResult struct {
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
	RuleIndex int    `json:"rule_index,omitempty"`
}

// compiled is a pre-compiled filter pattern.
type compiled struct {
	rule Rule
	re   *regexp.Regexp
}

// Compile pre-compiles a FilterSet for efficient matching.
func (fs *FilterSet) Compile() (*CompiledSet, error) {
	cs := &CompiledSet{
		include: make([]compiled, 0, len(fs.Include)),
		exclude: make([]compiled, 0, len(fs.Exclude)),
	}

	for _, r := range fs.Include {
		if r.Negate {
			return nil, fmt.Errorf("negation is allowed only on exclude rules")
		}
		re, err := compilePattern(r)
		if err != nil {
			return nil, fmt.Errorf("include rule: %w", err)
		}
		cs.include = append(cs.include, compiled{rule: r, re: re})
	}

	for _, r := range fs.Exclude {
		re, err := compilePattern(r)
		if err != nil {
			return nil, fmt.Errorf("exclude rule: %w", err)
		}
		cs.exclude = append(cs.exclude, compiled{rule: r, re: re})
	}

	return cs, nil
}

// CompiledSet is a pre-compiled filter ready for matching.
type CompiledSet struct {
	include []compiled
	exclude []compiled
}

// Match tests a URL path and domain against the compiled filter set.
// Returns the match result and whether the URL is allowed.
//
// Rules:
//  1. Negated excludes override non-negated excludes (for exception patterns).
//  2. If any non-negated exclude matches without a negated override, the URL is denied.
//  3. If includes are defined, at least one must match for the URL to be allowed.
//  4. If no includes are defined, all non-excluded URLs are allowed.
func (cs *CompiledSet) Match(path, query, domain string) MatchResult {
	// Collect all matching exclude rules
	var matchedExclude *compiled
	var matchedNegated *compiled

	for i, c := range cs.exclude {
		if c.match(path, query, domain) {
			if c.rule.Negate {
				matchedNegated = &cs.exclude[i]
			} else if matchedExclude == nil {
				matchedExclude = &cs.exclude[i]
			}
		}
	}

	// Negated excludes override non-negated ones
	if matchedNegated != nil {
		// Fall through to include check
	} else if matchedExclude != nil {
		return MatchResult{
			Allowed: false,
			Reason:  fmt.Sprintf("excluded by rule: %s", matchedExclude.rule.Pattern),
		}
	}

	// If includes are defined, at least one must match
	if len(cs.include) > 0 {
		for i, c := range cs.include {
			if c.match(path, query, domain) {
				matched := !c.rule.Negate
				if matched {
					return MatchResult{
						Allowed:   true,
						Reason:    fmt.Sprintf("included by rule: %s", c.rule.Pattern),
						RuleIndex: i,
					}
				}
			}
		}
		return MatchResult{
			Allowed: false,
			Reason:  "no include rule matched",
		}
	}

	// No includes defined: allow everything not excluded
	return MatchResult{Allowed: true, Reason: "no exclusions matched"}
}

// match tests a single compiled rule against URL components.
func (c *compiled) match(path, query, domain string) bool {
	var target string
	switch c.rule.Type {
	case RulePath:
		target = path
	case RuleQuery:
		target = query
	case RuleDomain:
		target = domain
	case RuleExt:
		target = strings.TrimPrefix(filepath.Ext(path), ".")
	default:
		target = path
	}

	return c.re.MatchString(target)
}

// compilePattern converts a rule to a compiled regexp.
func compilePattern(r Rule) (*regexp.Regexp, error) {
	switch r.Type {
	case RulePath, RuleQuery, RuleDomain, RuleExt:
	default:
		return nil, fmt.Errorf("unsupported filter type %q", r.Type)
	}
	if strings.TrimSpace(r.Pattern) == "" {
		return nil, fmt.Errorf("filter pattern is empty")
	}
	if r.IsRegex {
		return regexp.Compile(r.Pattern)
	}
	// Convert glob to regex
	reStr := globToRegex(r.Pattern)
	return regexp.Compile(reStr)
}

// globToRegex converts a glob-style pattern to a regex.
// Supports * (any chars including /) and ? (single char except /).
func globToRegex(pattern string) string {
	var buf strings.Builder
	buf.WriteString("^")

	i := 0
	for i < len(pattern) {
		switch {
		case pattern[i] == '*':
			buf.WriteString(".*")
			i++
		case pattern[i] == '?':
			buf.WriteString("[^/]")
			i++
		case pattern[i] == '.' || pattern[i] == '+' || pattern[i] == '(' ||
			pattern[i] == ')' || pattern[i] == '^' || pattern[i] == '$' ||
			pattern[i] == '{' || pattern[i] == '}' || pattern[i] == '[' ||
			pattern[i] == ']' || pattern[i] == '|' || pattern[i] == '\\':
			buf.WriteByte('\\')
			buf.WriteByte(pattern[i])
			i++
		default:
			buf.WriteByte(pattern[i])
			i++
		}
	}

	buf.WriteString("$")
	return buf.String()
}

// ParseExclusionPatterns converts a newline-delimited text of glob patterns
// into a FilterSet with exclude rules. Lines starting with # are comments.
func ParseExclusionPatterns(text string) FilterSet {
	fs := FilterSet{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs.Exclude = append(fs.Exclude, Rule{
			Type:    RulePath,
			Pattern: line,
		})
	}
	return fs
}

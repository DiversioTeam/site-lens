package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/DiversioTeam/site-lens/internal/extract"
)

// Validate before parsing into a map so repeated scalars, stray arguments
// and misspelled settings cannot silently change a crawl or release decision.
func validateFlags(args []string, values, switches string, wantPositional int) error {
	names, booleans := strings.Fields(values), strings.Fields(switches)
	seen := map[string]bool{}
	positional := 0
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			positional++
			continue
		}
		key, v, inline := strings.Cut(strings.TrimPrefix(args[i], "--"), "=")
		boolean := slices.Contains(booleans, key)
		if !boolean && !slices.Contains(names, key) {
			return fmt.Errorf("unknown flag --%s", key)
		}
		if seen[key] && key != "sitemap" {
			return fmt.Errorf("duplicate flag --%s", key)
		}
		seen[key] = true
		if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") && key != "no-sitemaps" && key != "discover-sitemaps" && key != "pause-on-interrupt" && key != "capture-validators" {
			i++
			v = args[i]
			inline = true
		}
		if boolean {
			if inline && !slices.Contains([]string{"true", "false", "yes", "no", "1", "0"}, strings.ToLower(v)) {
				return fmt.Errorf("--%s requires a boolean", key)
			}
		} else if !inline || strings.TrimSpace(v) == "" || v == flagValueTrue {
			return fmt.Errorf("--%s requires a value", key)
		}
	}
	if positional != wantPositional {
		return fmt.Errorf("expected %d positional arguments, got %d", wantPositional, positional)
	}
	return nil
}

func validateIssueFilters(flags map[string]string) error {
	for _, key := range []string{"severity", "category", "issue", "rule"} {
		raw, ok := flags[key]
		if !ok {
			continue
		}
		var valid []string
		values := []string{raw}
		label := "--" + key
		switch key {
		case "severity":
			for _, v := range issueSeverityPrintOrder {
				valid = append(valid, string(v))
			}
		case "category":
			for _, v := range issueCategoryPrintOrder {
				valid = append(valid, string(v))
			}
		default:
			for _, d := range extract.IssueRuleDefinitions() {
				valid = append(valid, d.Code)
			}
			if key == "rule" {
				label = "issue rule"
				if flags["run"] != "" {
					values = strings.Split(raw, ",")
					values = slices.DeleteFunc(values, func(s string) bool { return strings.TrimSpace(s) == "" })
					if len(values) == 0 {
						return fmt.Errorf("--rule requires at least one code")
					}
				}
			}
		}
	nextValue:
		for _, value := range values {
			value = strings.TrimSpace(value)
			nearest := valid[0]
			best := len(value) + len(nearest) + 1
			for _, candidate := range valid {
				if value == candidate || (key == "category" || key == "severity") && strings.EqualFold(candidate, value) {
					continue nextValue
				}
				distance := editDistance(strings.ToLower(value), strings.ToLower(candidate))
				if distance < best {
					nearest, best = candidate, distance
				}
			}

			return fmt.Errorf("unknown %s %q. Did you mean %s? Choose from %s", label, value, nearest, strings.Join(valid, ", "))
		}
	}
	return nil
}

// Levenshtein distance needs only the previous row. The choices are short ASCII names.
func editDistance(input, choice string) int {
	row := make([]int, len(choice)+1)
	for j := range row {
		row[j] = j
	}
	for _, c := range input {
		prev := row[0]
		row[0]++
		for j, d := range choice {
			cost := 1
			if c == d {
				cost = 0
			}
			prev, row[j+1] = row[j+1], min(prev+cost, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(choice)]
}

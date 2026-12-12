package main

import (
	"fmt"
	"slices"
	"strings"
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
		if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") && key != "discover-sitemaps" && key != "pause-on-interrupt" && key != "capture-validators" {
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

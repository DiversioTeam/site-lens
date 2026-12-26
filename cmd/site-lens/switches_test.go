package main

import "testing"

func TestSwitchesTakeNoValue(t *testing.T) {
	if !requestsHelp("audit", []string{"site.test", "--no-sitemaps", "-h"}) {
		t.Error("asked for help")
	}
	for _, args := range [][]string{{"--read-only", "generate"}, {"--re-eval=true", "generate"}, {"--read-only", "false", "generate"}, {"generate", "--read-only"}} {
		if flags, rest := parseFlags(args); len(rest) != 1 || rest[0] != "generate" || len(flags) != 1 {
			t.Error(args, flags, rest)
		}
	}
	if flags, _ := parseFlags([]string{"--read-only", "false"}); boolFlag(flags, "read-only") {
		t.Error("said false")
	}
	if flags, _ := parseFlags([]string{"--inventory", "routes.csv"}); flags["inventory"] != "routes.csv" {
		t.Error(flags)
	}
}

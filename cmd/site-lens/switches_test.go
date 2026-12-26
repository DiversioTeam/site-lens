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
	// The check and the parser must agree on what belongs to a switch.
	for _, args := range [][]string{{"--read-only", "generate", "--run", "1"}, {"--read-only", "no", "generate"}, {"generate", "--read-only"}} {
		if err := validateFlags(args, "run", "read-only", 1); err != nil {
			t.Error(args, err)
		}
	}
	if err := validateFlags([]string{"--no-sitemaps", "false", "https://site.test"}, "", "no-sitemaps", 1); err != nil {
		t.Error(err)
	}
	if err := validateFlags([]string{"--read-only=maybe", "generate"}, "", "read-only", 1); err == nil {
		t.Error("accepted a switch that is neither on nor off")
	}
	if _, rest := parseFlags([]string{"--read-again", "resume"}); len(rest) != 1 {
		t.Error(rest)
	}
	if !requestsHelp("crawl", []string{"resume", "--run", "1", "--read-again", "-h"}) {
		t.Error("no help behind --read-again")
	}
	if flags, _ := parseFlags([]string{"--inventory", "routes.csv"}); flags["inventory"] != "routes.csv" {
		t.Error(flags)
	}
}

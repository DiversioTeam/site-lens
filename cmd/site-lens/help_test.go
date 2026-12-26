package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatalf("io.Copy: %v", err)
	}
	_ = r.Close()
	return buf.String(), runErr
}

func TestSubcommandHelpFlags(t *testing.T) {
	commands := []string{
		"audit", "demo", "project", "crawl", "schedule", "rules", "desk", "profile",
		"review", "report", "experience", "benchmark", "check", "compare",
		"query", "analytics", "version",
	}

	for _, cmd := range commands {
		for _, args := range [][]string{
			{cmd, "--help"},
			{cmd, "-h"},
			{"help", cmd},
		} {
			out, err := captureStdout(t, func() error {
				return run(args)
			})
			if err != nil {
				t.Errorf("run(%v) returned error: %v", args, err)
			}
			if !strings.Contains(out, "site-lens "+cmd) {
				t.Errorf("run(%v) output missing %q:\n%s", args, "site-lens "+cmd, out)
			}
		}
	}

	// Nested subcommand --help (e.g. `site-lens crawl run --help`) should also print help cleanly.
	out, err := captureStdout(t, func() error {
		return run([]string{"crawl", "run", "--help"})
	})
	if err != nil {
		t.Fatalf("run(crawl run --help) returned error: %v", err)
	}
	if !strings.Contains(out, "site-lens crawl run") {
		t.Fatalf("unexpected crawl run help output:\n%s", out)
	}

	// Unknown command --help should still report unknown command.
	if err := run([]string{"nonexistent", "--help"}); err == nil {
		t.Fatalf("expected error for unknown command with --help")
	}
}

func TestHelpRespectsOptionValues(t *testing.T) {
	for _, args := range [][]string{{"crawl", "rules", "--rule", "-h"}, {"query", "--run", "-h"}, {"crawl", "run", "--inventory", "-h"}} {
		out, err := captureStdout(t, func() error { return run(args) })
		if err == nil || strings.Contains(out, "Usage:") {
			t.Errorf("treated %v as help", args)
		}
	}
	for _, args := range [][]string{{"query", "--read-only", "-h"}, {"query", "--inventory", "-h"}, {"crawl", "rules", "--rule=-h", "-h"}, {"crawl", "rules", "--rule", "-h", "--help"}} {
		out, err := captureStdout(t, func() error { return run(args) })
		if err != nil || !strings.Contains(out, "Usage:") {
			t.Errorf("lost help for %v", args)
		}
	}
	out, err := captureStdout(t, func() error { return run([]string{"help", "typo"}) })
	if err == nil || err.Error() != "unknown command: typo" || out != "" {
		t.Errorf("unknown help topic: %v, %d output bytes", err, len(out))
	}
}

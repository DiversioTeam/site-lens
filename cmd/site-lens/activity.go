package main

import (
	"context"
	"fmt"
	"os"

	"github.com/DiversioTeam/site-lens/internal/crawl"
)

func watchCrawl(ctx context.Context) (context.Context, func()) {
	out := os.Stderr
	info, err := out.Stat()
	terminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	var last string
	// A progress update can be followed by output on either stream,
	// including a warning during discovery. Finish each distinct line.
	return crawl.WithActivityOutput(ctx, func(line string) {
		if !terminal || last != line {
			fmt.Fprintln(out, line)
			last = line
		}
	}, terminal)
}

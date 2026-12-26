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
	shown := false
	ctx, stop := crawl.WithActivityOutput(ctx, func(line string) {
		if terminal {
			fmt.Fprintf(out, "\r\033[2K%s", line)
			shown = true
		} else {
			fmt.Fprintln(out, line)
		}
	}, terminal)
	return ctx, func() {
		stop()
		if shown {
			fmt.Fprint(out, "\r\033[2K")
		}
	}
}

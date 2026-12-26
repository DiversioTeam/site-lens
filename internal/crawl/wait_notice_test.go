package crawl

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSingleSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var line string
		ctx, finish := WithActivity(t.Context(), func(v string) { line = v })
		defer finish()
		phase(ctx, "Checking a page", 1)
		announceWait(ctx, time.Second, time.Second, "")()
		if strings.Contains(line, "1 seconds") || strings.Contains(line, "1 minutes") {
			t.Error(line)
		}
		announceWait(ctx, 500*time.Millisecond, 0, "Retrying in")()
		if line != "Retrying in 0.5 seconds" {
			t.Error(line)
		}
	})
}

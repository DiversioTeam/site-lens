package crawl

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var line string
		ctx, finish := WithActivity(t.Context(), func(v string) { line = v })
		defer finish()
		phase(ctx, "Checking a page", 1)
		announceWait(ctx, 30*time.Second, 30*time.Second, "")()
		if line != "This site asks for 30 seconds between pages: about 30 seconds to go" {
			t.Error(line)
		}
		// One page a second is the ordinary pace. It needs no notice.
		line = ""
		announceWait(ctx, 500*time.Millisecond, 0, "Retrying in")()
		announceWait(ctx, time.Second, time.Second, "")()
		if line != "" {
			t.Error(line)
		}
	})
}

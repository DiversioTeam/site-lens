package crawl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/DiversioTeam/site-lens/pkg/seo"
)

// Keep the number of complete response bodies awaiting ordered commits
// bounded, independently of a caller's configured logical URL budget.
const maxBatchWorkers = 8

// StartingConcurrency describes the first group without changing the queue.
func (o *Orchestrator) StartingConcurrency() string {
	const one = "1 page at a time. "
	switch {
	case o.config.Concurrency <= 1:
		return one + "The worker limit is 1."
	case o.fetcher.retries > 0 && !o.fetcher.stopAtRedirect:
		return one + "The crawl follows redirects and allows retries."
	case o.fetcher.retries > 0:
		return one + "The crawl allows retries."
	case !o.fetcher.stopAtRedirect:
		return one + "The crawl follows redirects."
	case o.renderer != nil:
		return one + "The browser checks pages in order."
	case o.config.CaptureValidators || o.config.RevalidateRunID != 0:
		return one + "The crawl checks for changes one page at a time."
	}
	if n := len(o.batchPrefix(0)); n > 1 {
		return fmt.Sprintf("Starting with %d pages at once, one per host.", n)
	}
	return one + "Only pages on different hosts that are ready together can run at once."
}

// batchPrefix returns a contiguous FIFO prefix. Never scan past a duplicate
// origin to find more work. A serial invocation would visit it first.
func (o *Orchestrator) batchPrefix(completed int) []queueItem {
	f, s := o.fetcher, o.scheduler
	if o.config.Audit || !o.progress.ClosedFrontier || o.renderer != nil || o.config.CaptureValidators || o.config.RevalidateRunID != 0 ||
		f.retries != 0 || !f.stopAtRedirect || f.maxSize <= 0 || f.maxSize > defaultMaxFileSize {
		return nil
	}
	slots := min(o.config.Concurrency, maxBatchWorkers)
	if o.config.MaxURLs > 0 {
		slots = min(slots, o.config.MaxURLs-o.attempted)
	}
	if o.progress.PauseAfter > 0 {
		slots = min(slots, o.progress.PauseAfter-completed)
	}
	// There is one page request per worker, no retries or redirects, and
	// no competing resource or policy producers. When the worst-case body
	// would cross the shared limit, use the ordinary serial budget path.
	p := s.policy
	p.mu.Lock()
	slots = min(slots, p.remaining, int(min(int64(maxBatchWorkers), p.remainingBytes/(f.maxSize+1))))
	p.mu.Unlock()
	if slots < 2 {
		return nil
	}
	q := s.queue
	q.mu.Lock()
	if q.nonzero > 0 || len(q.items) < 2 {
		q.mu.Unlock()
		return nil
	}
	items := slices.Clone(q.items[:min(slots, len(q.items))])
	q.mu.Unlock()
	hosts := map[string]bool{}
	for i, item := range items {
		raw := item.RawURL
		origin, _, target, ok := robotsRequestParts(raw)
		host := targetDomainFromURL(origin)
		if !ok || host == "" || hosts[host] || depthExceedsLimit(s.config.MaxDepth, item.Depth) || p.checkURL(raw, false) != nil ||
			!s.filterMatch(raw, item.NormURL) || o.backoff.WaitUntil(extractDomain(raw)) > 0 {
			return items[:i]
		}
		p.mu.Lock()
		ready := p.budgetLocked(origin) == nil && !p.retryAt[origin].After(time.Now())
		p.mu.Unlock()
		if !ready || s.config.RespectRobots && !s.robots.batchReady(origin, target, f.client.Timeout) {
			return items[:i]
		}
		hosts[host] = true
	}
	return items
}

// A cold or expiring robots entry could issue a second request or follow a
// cross-origin redirect. Keep those attempts serial. The regular transport
// still checks robots on every request, including pacing and authorization.
func (c *robotsCache) batchReady(origin, target string, window time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.rules[origin]
	if r == nil || r.failure != "" {
		return false
	}
	now := c.currentTime()
	if now.Before(r.fetchedAt) || robotsRulesExpired(now.Add(window), r.fetchedAt, min(c.ttl, r.maxAge)) || !r.isAllowed(target, c.userAgent) {
		return false
	}
	c.paceMu.Lock()
	defer c.paceMu.Unlock()
	return !c.last[origin].Add(r.crawlDelayFor(c.userAgent)).After(now)
}

// runBatch is called after the serial admission barrier. All workers finish
// before the first commit. The queue and database have a single writer and
// a pause requested during the batch takes effect at the next barrier.
func (o *Orchestrator) runBatch(ctx context.Context, runID int64, completed int) (bool, error) {
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	work, cancel := context.WithTimeout(ctx, o.fetcher.client.Timeout)
	defer cancel()
	items := o.batchPrefix(completed)
	select {
	case <-o.progress.PauseRequested:
		return false, errPauseRequested
	default:
	}
	if err := context.Cause(work); err != nil {
		return false, err
	}
	if len(items) < 2 {
		return false, nil
	}
	results := make([]*FetchResult, len(items))
	var wg sync.WaitGroup
	for i, item := range items {
		wg.Go(func() {
			if work.Err() == nil {
				results[i] = o.fetcher.Fetch(work, item.RawURL)
			}
		})
	}
	wg.Wait()
	if context.Cause(ctx) == ErrInterrupt {
		return true, ErrInterrupt
	}
	pace := false
	for i, item := range items {
		raw, key, depth := o.scheduler.queue.Pop()
		if key != item.NormURL || raw != item.RawURL || depth != item.Depth {
			return true, errors.New("crawl frontier changed during batch")
		}
		result := results[i]
		if result == nil {
			o.dispositions[key] = "unobserved"
			continue
		}
		domain := extractDomain(raw)
		if result.Status == seo.AttemptServerError || result.Status.IsNetworkError() || result.StatusCode == 429 {
			o.backoff.RecordError(domain)
		} else {
			o.backoff.RecordSuccess(domain)
		}
		if err := o.commitResult(ctx, runID, key, depth, result); err != nil {
			return true, err
		}
		pace = pace || len(result.Hops) > 0 && result.Status != seo.AttemptRobotsDenied && result.Status != seo.AttemptRobotsUnavailable
	}
	if pace && o.config.Delay > 0 {
		o.notBefore = time.Now().Add(time.Duration(o.config.Delay * float64(time.Second)))
	}
	if err := context.Cause(ctx); err != nil {
		return true, err
	}
	for _, result := range results {
		if result == nil {
			return true, context.Cause(work)
		}
	}
	return true, nil
}

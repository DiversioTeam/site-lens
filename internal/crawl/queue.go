package crawl

import (
	"sync"
)

// queueItem is a single entry in the crawl queue.
type queueItem struct {
	Discovered bool   `json:"discovered,omitempty"`
	Parent     string `json:"parent,omitempty"`
	RawURL     string `json:"raw_url"`  // original URL for HTTP fetch
	NormURL    string `json:"norm_url"` // normalized URL for dedup key
	Depth      int    `json:"depth"`
	Priority   int    `json:"priority"`
}

// urlQueue is a thread-safe priority-ordered URL queue.
type urlQueue struct {
	mu      sync.Mutex
	items   []queueItem
	nonzero int             // items with explicit priority, including restored items
	index   map[string]bool // dedup keyed by normalized URL
}

func newURLQueue() *urlQueue {
	return &urlQueue{
		index: make(map[string]bool),
	}
}

// Push adds a URL to the queue if not already present.
// normURL is the dedup key; rawURL is preserved for the HTTP fetcher.
func (q *urlQueue) Push(rawURL, normURL string, depth, priority int) {
	q.pushItem(queueItem{RawURL: rawURL, NormURL: normURL, Depth: depth, Priority: priority})
}

func (q *urlQueue) pushItem(item queueItem) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.index[item.NormURL] {
		return
	}
	if item.Priority != 0 {
		q.nonzero++
	}
	q.index[item.NormURL] = true
	q.items = append(q.items, item)
}

// Pop removes and returns the next URL (by priority, then FIFO).
// Returns empty strings if queue is empty.
func (q *urlQueue) Pop() (rawURL, normURL string, depth int) {
	item := q.popReady(nil)
	return item.RawURL, item.NormURL, item.Depth
}

// The first robots request did not reach the page. Keep the original
// order, link parent and priority when the origin becomes ready again.
func (q *urlQueue) putBack(item queueItem) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if item.Priority != 0 {
		q.nonzero++
	}
	q.index[item.NormURL] = true
	q.items = append(q.items, queueItem{})
	copy(q.items[1:], q.items)
	q.items[0] = item
}

// Leave rate-limited addresses in the frontier, including across a pause.
func (q *urlQueue) popReady(deferred map[string]string) queueItem {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.items) == 0 {
		return queueItem{}
	}

	// All ordinary discoveries and sitemap seeds use FIFO. Avoid a
	// linear scan and copy on every page of a large sitemap.
	if q.nonzero == 0 && len(deferred) == 0 {
		item := q.items[0]
		q.items[0] = queueItem{}
		q.items = q.items[1:]
		delete(q.index, item.NormURL)
		return item
	}
	// Find highest priority item
	best := -1
	for i, item := range q.items {
		if len(deferred) > 0 {
			origin, _, _, _ := robotsRequestParts(item.RawURL)
			if deferred[origin] != "" {
				continue
			}
		}
		if best < 0 || item.Priority > q.items[best].Priority {
			best = i
		}
		if q.nonzero == 0 {
			break
		}
	}
	if best < 0 {
		return queueItem{}
	}
	item := q.items[best]
	if item.Priority != 0 {
		q.nonzero--
	}
	q.items = append(q.items[:best], q.items[best+1:]...)
	delete(q.index, item.NormURL)
	return item
}

// Len returns the number of pending URLs.
func (q *urlQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Snapshot returns a copy of the queue items for serialization.
func (q *urlQueue) Snapshot() []queueItem {
	q.mu.Lock()
	defer q.mu.Unlock()

	out := make([]queueItem, len(q.items))
	copy(out, q.items)
	return out
}

// Restore replaces the queue contents from a snapshot.
func (q *urlQueue) Restore(items []queueItem) {
	q.mu.Lock()
	defer q.mu.Unlock()

	q.items = make([]queueItem, len(items))
	copy(q.items, items)
	q.index = make(map[string]bool, len(items))
	q.nonzero = 0
	for _, item := range items {
		if item.Priority != 0 {
			q.nonzero++
		}
		q.index[item.NormURL] = true
	}
}

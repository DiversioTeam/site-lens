package crawl

import (
	"cmp"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/DiversioTeam/site-lens/internal/normalize"
)

// queueItem is a single entry in the crawl queue.
type queueItem struct {
	Forward    bool   `json:"forward,omitempty"`
	Discovered bool   `json:"discovered,omitempty"`
	Parent     string `json:"parent,omitempty"`
	RawURL     string `json:"raw_url"`  // original URL for HTTP fetch
	NormURL    string `json:"norm_url"` // normalized URL for dedup key
	Depth      int    `json:"depth"`
	Priority   int    `json:"priority"`
}

// urlQueue is a thread-safe priority-ordered URL queue.
type urlQueue struct {
	mu       sync.Mutex
	seed     string
	quota    int
	denied   func(raw string) (denied, known bool) // Asks no website.
	refused  map[string]bool
	segments map[string]int
	reorder  bool
	items    []queueItem
	nonzero  int             // items with explicit priority, including restored items
	index    map[string]bool // dedup keyed by normalized URL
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
	if q.quota > 0 && item.Depth > 0 {
		q.reorder = true
	}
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

// take removes one address, wherever it waits.
func (q *urlQueue) take(raw string) (item queueItem) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.items, func(item queueItem) bool { return item.RawURL == raw })
	if i < 0 {
		return item
	}
	item = q.items[i]
	q.items = slices.Delete(q.items, i, i+1)
	delete(q.index, item.NormURL)
	if item.Priority != 0 {
		q.nonzero--
	}
	return item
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
	if q.quota > 0 {
		if q.reorder {
			slices.SortStableFunc(q.items, func(a, b queueItem) int { return cmp.Compare(a.rank(), b.rank()) })
			q.reorder = false
		}
		return q.popSample(deferred)
	}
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
	q.reorder = q.quota > 0
	for _, item := range items {
		if item.Priority != 0 {
			q.nonzero++
		}
		q.index[item.NormURL] = true
	}
}

// Sitemap entries have no link parent. Promote a matching entry at the
// position of the first real link so the document controls traversal order.
func (q *urlQueue) promote(key, parent string, depth int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.index[key] {
		return false
	}
	for i, item := range q.items {
		if item.NormURL != key {
			continue
		}
		if item.Discovered && !item.Forward && item.Depth == 0 {
			item.Depth = depth
			item.Parent, _ = normalize.Normalize(parent)
			q.items = append(slices.Delete(q.items, i, i+1), item)
			q.reorder = true
		}
		return true
	}
	return false
}

func (item queueItem) rank() int {
	if item.Forward {
		return -2
	}
	if item.Priority == math.MaxInt {
		return -1
	}
	if item.Discovered && item.Depth == 0 {
		return math.MaxInt
	}
	return item.Depth
}

func pathSegment(raw string) string {
	u, _ := url.Parse(raw)
	first, _, _ := strings.Cut(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	return first
}

// Prefer breadth first. Once a section has half the allowance, let
// other sections go first. Still fill the sample on a single-section site.
var campaign = regexp.MustCompile(`[?&](utm_[a-z_]+|gclid|fbclid|msclkid)=`)

func (q *urlQueue) popSample(blocked map[string]string) queueItem {
	best, last := -1, -1
	bestRank := math.MaxInt
	for i, item := range q.items {
		if len(blocked) > 0 {
			origin, _, _, _ := robotsRequestParts(item.RawURL)
			if blocked[origin] != "" {
				continue
			}
		}
		// An address that the site keeps to itself would only use up the sample.
		if q.refuses(item) {
			if last < 0 {
				last = i
			}
			continue
		}
		if item.Forward {
			best = i
			break
		}
		rank := 0
		if normalize.OutsideSeedPath(q.seed, item.NormURL) {
			rank += 4
		}
		if item.Priority != math.MaxInt {
			if campaign.MatchString(item.NormURL) {
				rank += 8 // The same page, seen through an advert.
			}
			rank++
			// Read other pages before one more view of the same list.
			path, _, view := strings.Cut(item.NormURL, "?")
			if view && q.segments["?"+path] > 0 {
				rank += 2
			} else if q.segments[pathSegment(item.NormURL)] >= q.quota {
				rank++
			}
		}
		if rank < bestRank {
			best, bestRank = i, rank
		}
		if rank <= 1 {
			break
		}
	}
	if best < 0 {
		best = last
	}
	if best < 0 {
		return queueItem{}
	}
	item := q.items[best]
	if best == 0 {
		q.items[0] = queueItem{}
		q.items = q.items[1:]
	} else {
		q.items = slices.Delete(q.items, best, best+1)
	}
	delete(q.index, item.NormURL)
	return item
}

// refuses remembers its answer: robots.txt is matched once for each address.
func (q *urlQueue) refuses(item queueItem) bool {
	if q.denied == nil {
		return false
	}
	answer, known := q.refused[item.NormURL]
	if !known {
		if q.refused == nil {
			q.refused = make(map[string]bool)
		}
		if answer, known = q.denied(item.RawURL); known {
			q.refused[item.NormURL] = answer
		}
	}
	return answer
}

// Promote only an admitted address. Preserve the priority across pauses.
func (q *urlQueue) prefer(key string) { q.prioritize(key, "", 0) }

func (q *urlQueue) prioritize(key, forwardedFrom string, depth int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.index[key] {
		return
	}
	for i, item := range q.items {
		if item.NormURL == key {
			if item.Priority == 0 && q.quota == 0 {
				q.nonzero++
			}
			item.Priority = math.MaxInt
			if forwardedFrom != "" {
				item.Depth = min(depth, item.Depth)
				item.Parent = ""
				item.Forward = true
				copy(q.items[1:i+1], q.items[:i])
				i = 0
				if seed, _ := normalize.Normalize(q.seed); seed == forwardedFrom {
					q.seed = key
				}
			}
			q.items[i] = item
			q.reorder = true
			return
		}
	}
}

// forgetSeed returns to the typed address when the page it forwards to leaves
// the queue unread.
func (q *urlQueue) forgetSeed(key, typed string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.seed == key {
		q.seed = typed
	}
}

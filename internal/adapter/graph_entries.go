package adapter

// One link from the reachable graph into each source strong component
// suffices to reach the entire disconnected graph. No other component can
// supply a path into a source, so each needs at least one new link. Iterative
// Kosaraju avoids recursion on deep pages and uses O(documents + edges) time.
func (g *graphBuilder) clusterEntries() {
	a := g.audit
	seen := make([]bool, len(a.Rows))
	order := make([]int, 0, a.Unreachable)
	type cursor struct{ page, next int }
	var stack []cursor
	for start := range a.Rows {
		if seen[start] || a.Rows[start].Cluster == 0 {
			continue
		}
		seen[start] = true
		stack = append(stack, cursor{page: start})
		for len(stack) != 0 {
			top := &stack[len(stack)-1]
			if top.next == len(g.out[top.page]) {
				order = append(order, top.page)
				stack = stack[:len(stack)-1]
				continue
			}
			j := g.out[top.page][top.next]
			top.next++
			if !seen[j] && a.Rows[j].Cluster != 0 {
				seen[j] = true
				stack = append(stack, cursor{page: j})
			}
		}
	}
	// The reverse traversal visits each strong component once, in order
	// from sources to sinks. A previously assigned incoming neighbor is
	// sufficient to rule out a source.
	clear(seen)
	source := make([]bool, len(a.Rows))
	var work []int
	component := make([]int, len(a.Rows))
	for k := len(order) - 1; k >= 0; k-- {
		start := order[k]
		if seen[start] {
			continue
		}
		representative := start
		incoming := false
		work = append(work, start)
		seen[start] = true
		component[start] = start
		for len(work) > 0 {
			i := work[len(work)-1]
			work = work[:len(work)-1]
			representative = min(representative, i)
			for _, j := range g.in[i] {
				if a.Rows[j].Cluster == 0 {
					continue
				}
				if seen[j] {
					if component[j] != start {
						incoming = true
					}
					continue
				}
				seen[j] = true
				component[j] = start
				work = append(work, j)
			}
		}
		if !incoming {
			source[representative] = true
		}
	}
	// Rows were sorted by URL. Use that same order to choose and present
	// one stable example per source, independent of insertion order.
	for i, isEntry := range source {
		if isEntry {
			c := &a.Clusters[a.Rows[i].Cluster-1]
			c.EntryURLs = append(c.EntryURLs, a.Rows[i].URL)
			a.MinimumLinks++
		}
	}
}

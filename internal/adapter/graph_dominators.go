package adapter

// graphDominated counts how many other reachable documents require each
// vertex on every path from root. A second, longer route counts as a bypass.
// Lengauer-Tarjan with path compression avoids a per-page BFS and quadratic
// sets. DFS and path compression use explicit stacks for deep sites.
func graphDominated(root int, out, in [][]int) []int {
	n := len(out)
	number := make([]int, n)
	vertex := []int{-1, root}
	parent := []int{0, 0}
	number[root] = 1
	type frame struct{ v, offset int }
	stack := []frame{{v: root}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.offset == len(out[top.v]) {
			stack = stack[:len(stack)-1]
			continue
		}
		v := out[top.v][top.offset]
		top.offset++
		if number[v] != 0 {
			continue
		}
		number[v] = len(vertex)
		vertex = append(vertex, v)
		parent = append(parent, number[top.v])
		stack = append(stack, frame{v: v})
	}
	m := len(vertex)
	semi, label, ancestor, dom := make([]int, m), make([]int, m), make([]int, m), make([]int, m)
	bucket := make([][]int, m)
	for i := 1; i < m; i++ {
		semi[i] = i
		label[i] = i
	}
	var path []int
	eval := func(v int) int {
		path = path[:0]
		for x := v; ancestor[ancestor[x]] != 0; x = ancestor[x] {
			path = append(path, x)
		}
		for i := len(path) - 1; i >= 0; i-- {
			x := path[i]
			p := ancestor[x]
			if semi[label[p]] < semi[label[x]] {
				label[x] = label[p]
			}
			ancestor[x] = ancestor[p]
		}
		return label[v]
	}
	for w := m - 1; w > 1; w-- {
		for _, u := range in[vertex[w]] {
			if v := number[u]; v != 0 {
				semi[w] = min(semi[w], semi[eval(v)])
			}
		}
		bucket[semi[w]] = append(bucket[semi[w]], w)
		p := parent[w]
		ancestor[w] = p
		for _, v := range bucket[p] {
			u := eval(v)
			dom[v] = p
			if semi[u] < semi[v] {
				dom[v] = u
			}
		}
		bucket[p] = nil
	}
	for w := 2; w < m; w++ {
		if dom[w] != semi[w] {
			dom[w] = dom[dom[w]]
		}
	}
	count := make([]int, n)
	for w := m - 1; w > 1; w-- {
		count[vertex[dom[w]]] += 1 + count[vertex[w]]
	}
	return count
}

package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/exokomodo/organon/internal/expr"
)

type graphNode struct {
	id          string
	compartment string
	maxRetries  int
}

type graphEdge struct {
	id              string
	from            string
	to              string
	kind            string
	condition       string
	maxTraversals   int
	explicitBounded bool
	isBackEdge      bool
}

type validationResult struct {
	backEdges      map[string]bool
	cyclesDetected []DetectedCycle
}

// validateGraph runs condition validation, Tarjan SCC + DFS back-edge classification,
// bounded-cycle enforcement, and required_cut_sets topology validation.
func validateGraph(nodes []graphNode, edges []graphEdge, policy *IsolationPolicy) (*validationResult, error) {
	nodeMap := make(map[string]graphNode, len(nodes))
	nodeIDs := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.id == "" {
			return nil, NewError(ErrInvalidSchema, "node id must not be empty", nil)
		}
		if _, dup := nodeMap[n.id]; dup {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("duplicate node id %q", n.id), map[string]any{"node_id": n.id})
		}
		nodeMap[n.id] = n
		nodeIDs = append(nodeIDs, n.id)
	}
	slices.Sort(nodeIDs)

	edgeMap := make(map[string]graphEdge, len(edges))
	sortedEdges := make([]graphEdge, len(edges))
	copy(sortedEdges, edges)
	slices.SortFunc(sortedEdges, func(a, b graphEdge) int {
		return strings.Compare(a.id, b.id)
	})

	adj := make(map[string][]graphEdge, len(nodes))
	for _, e := range sortedEdges {
		if _, dup := edgeMap[e.id]; dup {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("duplicate edge id %q", e.id), map[string]any{"edge_id": e.id})
		}
		if _, ok := nodeMap[e.from]; !ok {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("edge %q references unknown from node %q", e.id, e.from), map[string]any{"edge_id": e.id, "from": e.from})
		}
		if _, ok := nodeMap[e.to]; !ok {
			return nil, NewError(ErrInvalidSchema, fmt.Sprintf("edge %q references unknown to node %q", e.id, e.to), map[string]any{"edge_id": e.id, "to": e.to})
		}
		if e.kind == "conditional" {
			if strings.TrimSpace(e.condition) == "" {
				return nil, NewError(ErrInvalidCondition, fmt.Sprintf("conditional edge %q requires a non-empty condition", e.id), map[string]any{"edge_id": e.id})
			}
		}
		if strings.TrimSpace(e.condition) != "" {
			if err := expr.Validate(e.condition); err != nil {
				return nil, NewError(ErrInvalidCondition, fmt.Sprintf("edge %q has invalid condition: %v", e.id, err), map[string]any{"edge_id": e.id, "condition": e.condition})
			}
		}
		edgeMap[e.id] = e
		adj[e.from] = append(adj[e.from], e)
	}

	// 1. Check for ANY elementary cycle lacking an explicit finite max_traversals >= 1.
	// Deleting all explicitBounded edges with maxTraversals >= 1 leaves an acyclic graph
	// if and only if every elementary cycle in the full graph has at least one bounded edge.
	unboundedAdj := make(map[string][]graphEdge, len(nodes))
	for _, e := range sortedEdges {
		if e.explicitBounded && e.maxTraversals >= 1 {
			continue
		}
		unboundedAdj[e.from] = append(unboundedAdj[e.from], e)
	}
	if cyclePath := findCyclePath(nodeIDs, unboundedAdj); len(cyclePath) > 0 {
		pathStr := strings.Join(cyclePath, " -> ")
		return nil, NewError(
			ErrUnboundedCycle,
			fmt.Sprintf("unbounded cycle detected (%s): every elementary cycle must include an edge with explicit finite max_traversals >= 1", pathStr),
			map[string]any{"cycle_path": cyclePath},
		)
	}

	// 2. Run Tarjan's SCC on the full graph to identify all cyclic components and verify
	// every node in any non-trivial SCC has max_retries >= 1.
	sccs := tarjanSCC(nodeIDs, adj)
	inCycleSCC := make(map[string]int) // nodeID -> scc index
	for idx, scc := range sccs {
		isCyclic := len(scc) > 1
		if len(scc) == 1 {
			u := scc[0]
			for _, e := range adj[u] {
				if e.to == u {
					isCyclic = true
					break
				}
			}
		}
		if !isCyclic {
			continue
		}
		sccSet := make(map[string]bool, len(scc))
		for _, u := range scc {
			sccSet[u] = true
			inCycleSCC[u] = idx + 1
		}
		for _, u := range scc {
			if nodeMap[u].maxRetries < 1 {
				cyclePath := findCycleContainingNode(u, sccSet, adj)
				pathStr := strings.Join(cyclePath, " -> ")
				return nil, NewError(
					ErrUnboundedCycle,
					fmt.Sprintf("cycle node %q lacks finite max_retries >= 1 in cycle (%s)", u, pathStr),
					map[string]any{"node_id": u, "cycle_path": cyclePath},
				)
			}
		}
	}

	// 3. Classify back-edges using deterministic DFS starting from non-on_fail roots.
	backEdges := classifyBackEdges(nodeIDs, sortedEdges, adj, inCycleSCC)

	// Collect detected cycles per non-trivial SCC for reporting.
	sccBackEdges := make(map[int][]graphEdge)
	for _, e := range sortedEdges {
		if backEdges[e.id] {
			sccID := inCycleSCC[e.from]
			sccBackEdges[sccID] = append(sccBackEdges[sccID], e)
		}
	}
	sccKeys := make([]int, 0, len(sccBackEdges))
	for k := range sccBackEdges {
		sccKeys = append(sccKeys, k)
	}
	slices.Sort(sccKeys)

	cyclesDetected := make([]DetectedCycle, 0, len(sccKeys))
	for _, k := range sccKeys {
		beList := sccBackEdges[k]
		ids := make([]string, 0, len(beList))
		minBudget := beList[0].maxTraversals
		for _, e := range beList {
			ids = append(ids, e.id)
			if e.maxTraversals < minBudget {
				minBudget = e.maxTraversals
			}
		}
		cyclesDetected = append(cyclesDetected, DetectedCycle{
			Edges:         ids,
			MaxTraversals: minBudget,
		})
	}

	// 4. Validate required_cut_sets from isolation_policy (if declared).
	if policy != nil {
		if err := validateCutSets(nodeMap, nodeIDs, adj, policy); err != nil {
			return nil, err
		}
	}

	return &validationResult{
		backEdges:      backEdges,
		cyclesDetected: cyclesDetected,
	}, nil
}

// findCyclePath returns a deterministic elementary cycle path [u, ..., u] if adj has any cycle.
func findCyclePath(nodeIDs []string, adj map[string][]graphEdge) []string {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(nodeIDs))
	stack := make([]string, 0, len(nodeIDs))
	stackPos := make(map[string]int, len(nodeIDs))

	var cycle []string
	var dfs func(u string) bool
	dfs = func(u string) bool {
		color[u] = visiting
		stackPos[u] = len(stack)
		stack = append(stack, u)

		for _, e := range adj[u] {
			v := e.to
			switch color[v] {
			case visiting:
				pos := stackPos[v]
				cycle = append([]string{}, stack[pos:]...)
				cycle = append(cycle, v)
				return true
			case unvisited:
				if dfs(v) {
					return true
				}
			}
		}

		stack = stack[:len(stack)-1]
		delete(stackPos, u)
		color[u] = visited
		return false
	}

	for _, id := range nodeIDs {
		if color[id] == unvisited {
			if dfs(id) {
				return cycle
			}
		}
	}
	return nil
}

// tarjanSCC computes strongly connected components in deterministic order.
func tarjanSCC(nodeIDs []string, adj map[string][]graphEdge) [][]string {
	index := 0
	indices := make(map[string]int, len(nodeIDs))
	lowlink := make(map[string]int, len(nodeIDs))
	onStack := make(map[string]bool, len(nodeIDs))
	var stack []string
	var sccs [][]string

	var strongConnect func(v string)
	strongConnect = func(v string) {
		index++
		indices[v] = index
		lowlink[v] = index
		stack = append(stack, v)
		onStack[v] = true

		for _, e := range adj[v] {
			w := e.to
			if indices[w] == 0 {
				strongConnect(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if indices[w] < lowlink[v] {
					lowlink[v] = indices[w]
				}
			}
		}

		if lowlink[v] == indices[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			slices.Sort(comp)
			sccs = append(sccs, comp)
		}
	}

	for _, v := range nodeIDs {
		if indices[v] == 0 {
			strongConnect(v)
		}
	}
	return sccs
}

func findCycleContainingNode(start string, sccSet map[string]bool, adj map[string][]graphEdge) []string {
	// BFS from start back to start within sccSet.
	type step struct {
		node string
		path []string
	}
	queue := []step{}
	visited := map[string]bool{}
	for _, e := range adj[start] {
		if !sccSet[e.to] {
			continue
		}
		if e.to == start {
			return []string{start, start}
		}
		if !visited[e.to] {
			visited[e.to] = true
			queue = append(queue, step{node: e.to, path: []string{start, e.to}})
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range adj[cur.node] {
			if !sccSet[e.to] {
				continue
			}
			if e.to == start {
				return append(cur.path, start)
			}
			if !visited[e.to] {
				visited[e.to] = true
				nextPath := make([]string, len(cur.path)+1)
				copy(nextPath, cur.path)
				nextPath[len(cur.path)] = e.to
				queue = append(queue, step{node: e.to, path: nextPath})
			}
		}
	}
	return []string{start, start}
}

func classifyBackEdges(nodeIDs []string, edges []graphEdge, adj map[string][]graphEdge, inCycleSCC map[string]int) map[string]bool {
	backEdges := make(map[string]bool)

	// Mark self-loops and on_fail edges inside a cyclic SCC immediately.
	nonOnFailInDeg := make(map[string]int, len(nodeIDs))
	for _, e := range edges {
		if e.from == e.to {
			backEdges[e.id] = true
			continue
		}
		if e.kind == "on_fail" && inCycleSCC[e.from] != 0 && inCycleSCC[e.from] == inCycleSCC[e.to] {
			backEdges[e.id] = true
			continue
		}
		if e.kind != "on_fail" {
			nonOnFailInDeg[e.to]++
		}
	}

	// Deterministic DFS starting from roots (0 non-on_fail in-degree), then remaining nodes.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(nodeIDs))

	var dfs func(u string)
	dfs = func(u string) {
		color[u] = visiting
		// Prefer traversing forward edges (depends_on/on_pass) before on_fail/conditional
		// so forward DAG edges stay tree edges and return arcs are classified as back-edges.
		out := make([]graphEdge, len(adj[u]))
		copy(out, adj[u])
		slices.SortFunc(out, func(a, b graphEdge) int {
			ra, rb := edgeForwardRank(a.kind), edgeForwardRank(b.kind)
			if ra != rb {
				return ra - rb
			}
			return strings.Compare(a.id, b.id)
		})
		for _, e := range out {
			if backEdges[e.id] {
				continue
			}
			switch color[e.to] {
			case visiting:
				backEdges[e.id] = true
			case unvisited:
				dfs(e.to)
			}
		}
		color[u] = visited
	}

	for _, id := range nodeIDs {
		if nonOnFailInDeg[id] == 0 && color[id] == unvisited {
			dfs(id)
		}
	}
	for _, id := range nodeIDs {
		if color[id] == unvisited {
			dfs(id)
		}
	}

	return backEdges
}

func edgeForwardRank(kind string) int {
	switch kind {
	case "depends_on":
		return 0
	case "on_pass":
		return 1
	case "conditional":
		return 2
	case "on_fail":
		return 3
	default:
		return 4
	}
}

func validateCutSets(nodeMap map[string]graphNode, nodeIDs []string, adj map[string][]graphEdge, policy *IsolationPolicy) error {
	for _, pair := range policy.DisjointSessionCompartments {
		if len(pair) < 2 {
			return NewError(ErrInvalidSchema, "disjoint_session_compartments entries must contain at least 2 compartments", nil)
		}
	}

	for _, rule := range policy.RequiredCutSets {
		if rule.From == "" || rule.To == "" || len(rule.Via) == 0 {
			return NewError(ErrInvalidSchema, "required_cut_sets rule must specify non-empty from, to, and via compartments", nil)
		}
		barriers := make(map[string]bool, len(rule.Via))
		for _, v := range rule.Via {
			if v != "" {
				barriers[v] = true
			}
		}
		if len(barriers) == 0 {
			return NewError(ErrInvalidSchema, "required_cut_sets rule must specify at least one non-empty via compartment", nil)
		}

		// BFS from every node in rule.From avoiding nodes whose compartment is in barriers.
		type bfsItem struct {
			id   string
			path []string
		}
		visited := make(map[string]bool)
		var queue []bfsItem
		for _, id := range nodeIDs {
			n := nodeMap[id]
			if n.compartment == rule.From && !barriers[n.compartment] {
				visited[id] = true
				queue = append(queue, bfsItem{id: id, path: []string{id}})
			}
		}

		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, e := range adj[cur.id] {
				next := nodeMap[e.to]
				if barriers[next.compartment] {
					continue
				}
				nextPath := make([]string, len(cur.path)+1)
				copy(nextPath, cur.path)
				nextPath[len(cur.path)] = next.id
				if next.compartment == rule.To {
					return NewError(
						ErrIsolationViolation,
						fmt.Sprintf("path %s bypasses required cut-set barrier %v between %q and %q",
							strings.Join(nextPath, " -> "), []string(rule.Via), rule.From, rule.To),
						map[string]any{
							"from":           rule.From,
							"to":             rule.To,
							"via":            []string(rule.Via),
							"bypassing_path": nextPath,
						},
					)
				}
				if !visited[next.id] {
					visited[next.id] = true
					queue = append(queue, bfsItem{id: next.id, path: nextPath})
				}
			}
		}
	}
	return nil
}

// computeCycleResetSet returns all nodes on forward (!isBackEdge) paths from target to source,
// inclusive of target and source, sorted deterministically.
func computeCycleResetSet(target, source string, edges []graphEdge) []string {
	if target == source {
		return []string{target}
	}
	fwd := make(map[string][]string)
	rev := make(map[string][]string)
	for _, e := range edges {
		if e.isBackEdge {
			continue
		}
		fwd[e.from] = append(fwd[e.from], e.to)
		rev[e.to] = append(rev[e.to], e.from)
	}

	reachFromTarget := bfsReach(target, fwd)
	reachToSource := bfsReach(source, rev)

	reset := make([]string, 0)
	for id := range reachFromTarget {
		if reachToSource[id] {
			reset = append(reset, id)
		}
	}
	if !slices.Contains(reset, target) {
		reset = append(reset, target)
	}
	if !slices.Contains(reset, source) {
		reset = append(reset, source)
	}
	slices.Sort(reset)
	return reset
}

func bfsReach(start string, adj map[string][]string) map[string]bool {
	seen := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range adj[u] {
			if !seen[v] {
				seen[v] = true
				queue = append(queue, v)
			}
		}
	}
	return seen
}

// hasForwardPath returns true if there is a directed path from src to dst using forward edges.
func hasForwardPath(src, dst string, edges []graphEdge) bool {
	if src == dst {
		return true
	}
	fwd := make(map[string][]string)
	for _, e := range edges {
		if e.isBackEdge {
			continue
		}
		fwd[e.from] = append(fwd[e.from], e.to)
	}
	return bfsReach(src, fwd)[dst]
}

// topologicalRanks computes deterministic longest-path ranks on the forward spanning DAG.
func topologicalRanks(nodeIDs []string, edges []graphEdge) map[string]int {
	inDeg := make(map[string]int, len(nodeIDs))
	fwd := make(map[string][]string, len(nodeIDs))
	for _, id := range nodeIDs {
		inDeg[id] = 0
	}
	for _, e := range edges {
		if e.isBackEdge {
			continue
		}
		fwd[e.from] = append(fwd[e.from], e.to)
		inDeg[e.to]++
	}

	var queue []string
	for _, id := range nodeIDs {
		if inDeg[id] == 0 {
			queue = append(queue, id)
		}
	}
	slices.Sort(queue)

	rank := make(map[string]int, len(nodeIDs))
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range fwd[u] {
			if rank[u]+1 > rank[v] {
				rank[v] = rank[u] + 1
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
		slices.Sort(queue)
	}
	return rank
}

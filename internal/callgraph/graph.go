package callgraph

import (
	"go/ast"
	"go/token"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// returnHops bounds how far outside the boundary a corridor may run before
// it returns. Six covers a command framework dispatching to a handler
// (fang.Execute -> cobra ExecuteContext, Execute, ExecuteC, execute ->
// handler) with a frame to spare, and stays short of the dispatch hubs that
// dynamic analysis links to everything.
const returnHops = 6

// node is one vertex of the graph under construction. Callers classify
// nodes by package, and synthetic nodes carry the package of the function
// that holds the conditional.
type node struct {
	name      string
	pkg       string
	file      string
	line      int
	synthetic bool
}

// edge is one directed call between two nodes.
type edge struct {
	from *node
	to   *node
}

// excursion is one outside path between two inside nodes.
type excursion struct {
	from *node
	via  *node
	to   *node
}

// builder interns nodes by name and records the edges between them.
type builder struct {
	nodes map[string]*node
	edges map[edge]int
}

// compact replaces each outside excursion with a single fact that names the
// outside node the path went through, and keeps the direct calls that
// remain: inside-to-inside calls and crossing calls that never return.
func (b *builder) compact(inside func(string) bool) []Edge {
	exc := b.excursions(inside)
	covered := make(map[edge]bool, len(exc))
	out := make(map[Edge]bool, len(exc)+len(b.edges))
	for _, x := range exc {
		covered[edge{from: x.from, to: x.via}] = true
		out[Edge{Caller: x.from.name, Via: x.via.name, Callee: x.to.name, Line: b.edges[edge{from: x.from, to: x.via}]}] = true
	}
	for e, line := range b.edges {
		if !inside(e.from.pkg) {
			continue
		}
		if covered[e] {
			continue
		}
		out[Edge{Caller: e.from.name, Callee: e.to.name, Line: line}] = true
	}
	return sortEdges(out)
}

// conditional links the synthetic nodes for the conditional bodies around
// pos after prev, returning the innermost node.
func (b *builder) conditional(prog *ssa.Program, files map[string]*ast.File, pos token.Pos, pkg string, prev *node) *node {
	for _, name := range condChain(prog, files, pos) {
		file, line := splitSynthetic(name)
		next := b.node(name, pkg, file, line, true)
		b.link(prev, next, line)
		prev = next
	}
	return prev
}

// excursions returns the outside paths that leave an inside node and reach
// an inside node again, bounded by returnHops.
func (b *builder) excursions(inside func(string) bool) []excursion {
	forward := b.forward()
	var out []excursion
	for e := range b.edges {
		if !inside(e.from.pkg) {
			continue
		}
		if inside(e.to.pkg) {
			continue
		}
		for _, target := range reachedInside(forward, e.to, inside, returnHops) {
			out = append(out, excursion{from: e.from, via: e.to, to: target})
		}
	}
	return out
}

// forward returns the outgoing edges of each node.
func (b *builder) forward() map[*node][]*node {
	forward := make(map[*node][]*node, len(b.nodes))
	for e := range b.edges {
		forward[e.from] = append(forward[e.from], e.to)
	}
	return forward
}

// function interns the node for fn, recording where it is defined.
func (b *builder) function(prog *ssa.Program, fn *ssa.Function) *node {
	name := fn.RelString(nil)
	file, line := "", 0
	if pos := fn.Pos(); pos.IsValid() {
		p := prog.Fset.Position(pos)
		file = baseName(p.Filename)
		line = p.Line
	}
	return b.node(name, packagePath(fn), file, line, false)
}

// keep removes nodes outside the kept set and the edges that touch them.
// Edges leaving a leaf are dropped too: a leaf represents the crossing call
// itself, not the code behind it.
func (b *builder) keep(kept, leaves map[*node]bool) {
	for e := range b.edges {
		if isDropped(kept, leaves, e) {
			delete(b.edges, e)
		}
	}
	live := make(map[string]bool, len(b.nodes))
	for e := range b.edges {
		live[e.from.name] = true
		live[e.to.name] = true
	}
	for name := range b.nodes {
		if !live[name] {
			delete(b.nodes, name)
		}
	}
}

// link records an edge from one node to another at line.
func (b *builder) link(from, to *node, line int) {
	key := edge{from: from, to: to}
	if prev, ok := b.edges[key]; ok && hasLine(prev) {
		return
	}
	b.edges[key] = line
}

// node returns the interned node for name, creating it on first use.
func (b *builder) node(name, pkg, file string, line int, synthetic bool) *node {
	if n, ok := b.nodes[name]; ok {
		return n
	}
	n := &node{name: name, pkg: pkg, file: file, line: line, synthetic: synthetic}
	b.nodes[name] = n
	return n
}

// nodeList returns the interned nodes sorted by name.
func (b *builder) nodeList() []Node {
	out := make([]Node, 0, len(b.nodes))
	for _, n := range b.nodes {
		out = append(out, Node{
			Name:      n.name,
			Pkg:       n.pkg,
			File:      n.file,
			Line:      n.line,
			Synthetic: n.synthetic,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// pairs returns the recorded edges as caller/callee name pairs.
func (b *builder) pairs() []Edge {
	pairs := make(map[Edge]bool, len(b.edges))
	for e, line := range b.edges {
		pairs[Edge{Caller: e.from.name, Callee: e.to.name, Line: line}] = true
	}
	return sortEdges(pairs)
}

// reverse returns the incoming edges of each node.
func (b *builder) reverse() map[*node][]*node {
	reverse := make(map[*node][]*node, len(b.nodes))
	for e := range b.edges {
		reverse[e.to] = append(reverse[e.to], e.from)
	}
	return reverse
}

// trim drops outside nodes that neither lead back into the boundary nor sit
// directly under it, so callback corridors survive but dead branches do not.
func (b *builder) trim(inside func(string) bool) {
	kept := make(map[*node]bool, len(b.nodes))
	for _, n := range b.nodes {
		if inside(n.pkg) {
			kept[n] = true
		}
	}
	markReturning(b.reverse(), kept, returnHops)
	leaves := crossingLeaves(b.edges, kept, inside)
	for n := range leaves {
		kept[n] = true
	}
	b.keep(kept, leaves)
}

// atHopLimit reports whether another step would exceed the hop budget.
func atHopLimit(depth, hops int) bool {
	return depth+1 >= hops
}

// baseName returns the file name without its directory.
func baseName(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

// crossingLeaves returns the outside nodes that an inside node calls
// directly and that no kept path returns from. They stay visible as leaves,
// so a boundary-crossing call is not lost when nothing comes back.
func crossingLeaves(lines map[edge]int, kept map[*node]bool, inside func(string) bool) map[*node]bool {
	leaves := make(map[*node]bool)
	for e := range lines {
		if isCrossingLeaf(kept, inside, e) {
			leaves[e.to] = true
		}
	}
	return leaves
}

// hasLine reports whether a recorded edge already carries a call site.
func hasLine(line int) bool {
	return line != 0
}

// isCrossingLeaf reports whether e leaves the boundary for a node that no
// kept path returns from.
func isCrossingLeaf(kept map[*node]bool, inside func(string) bool, e edge) bool {
	if !inside(e.from.pkg) {
		return false
	}
	return isUnkept(kept, e.to)
}

// isDropped reports whether e has an unkept end or leaves a leaf node.
func isDropped(kept, leaves map[*node]bool, e edge) bool {
	return leaves[e.from] || isEndpointDropped(kept, e)
}

// isEndpointDropped reports whether either end of e is unkept.
func isEndpointDropped(kept map[*node]bool, e edge) bool {
	return isUnkept(kept, e.from) || isUnkept(kept, e.to)
}

// isUnkept reports whether n is outside the kept set.
func isUnkept(kept map[*node]bool, n *node) bool {
	return !kept[n]
}

// markReturning marks outside nodes that reach a kept node within hops
// calls. Unbounded reachability marks almost everything, because dynamic
// dispatch makes ordinary library code appear able to call back.
func markReturning(reverse map[*node][]*node, kept map[*node]bool, hops int) {
	type entry struct {
		n     *node
		depth int
	}
	queue := make([]entry, 0, len(kept))
	for n := range kept {
		queue = append(queue, entry{n: n})
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= hops {
			continue
		}
		for _, caller := range reverse[cur.n] {
			if kept[caller] {
				continue
			}
			kept[caller] = true
			queue = append(queue, entry{n: caller, depth: cur.depth + 1})
		}
	}
}

// newBuilder returns an empty builder.
func newBuilder() *builder {
	return &builder{
		nodes: make(map[string]*node),
		edges: make(map[edge]int),
	}
}

// reachedInside returns the inside nodes reachable from start through
// outside nodes only, within hops calls.
func reachedInside(forward map[*node][]*node, start *node, inside func(string) bool, hops int) []*node {
	type entry struct {
		n     *node
		depth int
	}
	var found []*node
	seen := map[*node]bool{start: true}
	queue := []entry{{n: start}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range forward[cur.n] {
			if inside(next.pkg) {
				found = append(found, next)
				continue
			}
			if seen[next] || atHopLimit(cur.depth, hops) {
				continue
			}
			seen[next] = true
			queue = append(queue, entry{n: next, depth: cur.depth + 1})
		}
	}
	return found
}

// sortEdges returns the edges in a stable order: caller, then via, then
// callee.
func sortEdges(set map[Edge]bool) []Edge {
	out := make([]Edge, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Caller != out[j].Caller {
			return out[i].Caller < out[j].Caller
		}
		if out[i].Via != out[j].Via {
			return out[i].Via < out[j].Via
		}
		return out[i].Callee < out[j].Callee
	})
	return out
}

// splitSynthetic returns the file and line encoded in a synthetic node name
// such as "if@main.go:12".
func splitSynthetic(name string) (string, int) {
	_, after, ok := strings.Cut(name, "@")
	if !ok {
		return "", 0
	}
	rest := after
	colon := strings.LastIndex(rest, ":")
	if colon < 0 {
		return rest, 0
	}
	line, err := strconv.Atoi(rest[colon+1:])
	if err != nil {
		return rest[:colon], 0
	}
	return rest[:colon], line
}

// withoutLeaves drops facts whose callee calls nothing further, unless the
// caller asked to keep them. A leaf is a callee that no fact leaves, so the
// result keeps only the structure that goes somewhere.
func withoutLeaves(edges []Edge, keep bool) []Edge {
	if keep {
		return edges
	}
	calls := make(map[string]bool, len(edges))
	for _, e := range edges {
		calls[e.Caller] = true
	}
	kept := make([]Edge, 0, len(edges))
	for _, e := range edges {
		if !calls[e.Callee] {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

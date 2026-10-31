package callgraph

import (
	"go/ast"
	"go/token"
	"sort"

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
	synthetic bool
}

// edge is one directed call between two nodes.
type edge struct {
	from *node
	to   *node
}

// builder interns nodes by name and records the edges between them.
type builder struct {
	nodes map[string]*node
	edges map[edge]bool
}

// newBuilder returns an empty builder.
func newBuilder() *builder {
	return &builder{
		nodes: make(map[string]*node),
		edges: make(map[edge]bool),
	}
}

// conditional links the synthetic nodes for the conditional bodies around
// pos after prev, returning the innermost node.
func (b *builder) conditional(prog *ssa.Program, files map[string]*ast.File, pos token.Pos, pkg string, prev *node) *node {
	for _, name := range condChain(prog, files, pos) {
		next := b.node(name, pkg, true)
		b.link(prev, next)
		prev = next
	}
	return prev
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

// link records an edge from one node to another.
func (b *builder) link(from, to *node) {
	b.edges[edge{from: from, to: to}] = true
}

// node returns the interned node for name, creating it on first use.
func (b *builder) node(name, pkg string, synthetic bool) *node {
	if n, ok := b.nodes[name]; ok {
		return n
	}
	n := &node{name: name, pkg: pkg, synthetic: synthetic}
	b.nodes[name] = n
	return n
}

// pairs returns the recorded edges as caller/callee name pairs, sorted and
// deduped by name.
func (b *builder) pairs() []Edge {
	pairs := make(map[Edge]bool, len(b.edges))
	for e := range b.edges {
		pairs[Edge{Caller: e.from.name, Callee: e.to.name}] = true
	}
	out := make([]Edge, 0, len(pairs))
	for e := range pairs {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Caller != out[j].Caller {
			return out[i].Caller < out[j].Caller
		}
		return out[i].Callee < out[j].Callee
	})
	return out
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

// crossingLeaves returns the outside nodes that an inside node calls
// directly and that no kept path returns from. They stay visible as leaves,
// so a boundary-crossing call is not lost when nothing comes back.
func crossingLeaves(edges map[edge]bool, kept map[*node]bool, inside func(string) bool) map[*node]bool {
	leaves := make(map[*node]bool)
	for e := range edges {
		if isCrossingLeaf(kept, inside, e) {
			leaves[e.to] = true
		}
	}
	return leaves
}

// isCrossingLeaf reports whether e leaves the boundary for a node that no
// kept path returns from.
func isCrossingLeaf(kept map[*node]bool, inside func(string) bool, e edge) bool {
	if !inside(e.from.pkg) {
		return false
	}
	return isUnkept(kept, e.to)
}

// isUnkept reports whether n is outside the kept set.
func isUnkept(kept map[*node]bool, n *node) bool {
	return !kept[n]
}

// isDropped reports whether e has an unkept end or leaves a leaf node.
func isDropped(kept, leaves map[*node]bool, e edge) bool {
	return leaves[e.from] || isEndpointDropped(kept, e)
}

// isEndpointDropped reports whether either end of e is unkept.
func isEndpointDropped(kept map[*node]bool, e edge) bool {
	return isUnkept(kept, e.from) || isUnkept(kept, e.to)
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

package callgraph

import (
	"go/ast"
	"go/token"
	"sort"

	"golang.org/x/tools/go/ssa"
)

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

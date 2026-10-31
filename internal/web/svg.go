// SVG rendering for the call graph UI. Nodes layer left to right by BFS
// depth from the entry point; every facts edge between drawn nodes draws
// a line. Labels shorten long names; titles carry the full name.
package web

import (
	"fmt"
	"html/template"
	"sort"
	"strings"

	"github.com/nnutter/tom/internal/callgraph"
)

const (
	svgPad    = 16
	svgNodeH  = 26
	svgRowGap = 10
	svgColGap = 60
	svgCharW  = 8
	svgLabelP = 16
	svgMaxLbl = 44
)

// svgGraph renders edges as a layered SVG rooted at entry, drawing at most
// maxNodes nodes.
func svgGraph(entry string, edges []callgraph.Edge, maxNodes int) string {
	adj := adjacency(edges)
	depths := bfsLayers(entry, adj)
	nodes := keptNodes(edges, entry, depths, maxNodes)
	kept := keptSet(nodes)
	layers := layerColumns(nodes, depths)
	widths := columnWidths(layers)
	var out strings.Builder
	out.WriteString(svgOpen(svgWidth(widths), svgHeight(layers)))
	out.WriteString(svgMarker())
	positions := nodePositions(layers, widths)
	writeSVGNodes(&out, entry, layers, positions)
	writeSVGEdges(&out, edges, kept, positions)
	out.WriteString("</svg>")
	return out.String()
}

// adjacency maps each caller to its sorted unique callees.
func adjacency(edges []callgraph.Edge) map[string][]string {
	sets := make(map[string]map[string]bool)
	for _, e := range edges {
		if sets[e.Caller] == nil {
			sets[e.Caller] = make(map[string]bool)
		}
		sets[e.Caller][e.Callee] = true
	}
	adj := make(map[string][]string, len(sets))
	for caller, set := range sets {
		for callee := range set {
			adj[caller] = append(adj[caller], callee)
		}
		sort.Strings(adj[caller])
	}
	return adj
}

// bfsLayers returns the BFS depth of each node reachable from entry.
func bfsLayers(entry string, adj map[string][]string) map[string]int {
	depths := map[string]int{entry: 0}
	queue := []string{entry}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, callee := range adj[next] {
			if _, ok := depths[callee]; ok {
				continue
			}
			depths[callee] = depths[next] + 1
			queue = append(queue, callee)
		}
	}
	return depths
}

// keptNodes returns the nodes to draw: entry first, then by depth and
// name, capped at maxNodes.
func keptNodes(edges []callgraph.Edge, entry string, depths map[string]int, maxNodes int) []string {
	seen := map[string]bool{entry: true}
	nodes := []string{entry}
	for _, e := range edges {
		for _, name := range []string{e.Caller, e.Callee} {
			if !seen[name] {
				seen[name] = true
				nodes = append(nodes, name)
			}
		}
	}
	sort.Slice(nodes, func(i, j int) bool {
		return nodeLess(depths, nodes[i], nodes[j])
	})
	if len(nodes) > maxNodes {
		nodes = nodes[:maxNodes]
	}
	return nodes
}

// nodeLess orders nodes by depth, then name. Unreached nodes sort last.
func nodeLess(depths map[string]int, a, b string) bool {
	if depthOf(depths, a) != depthOf(depths, b) {
		return depthOf(depths, a) < depthOf(depths, b)
	}
	return a < b
}

// depthOf returns the BFS depth of name, or a large depth if unreached.
func depthOf(depths map[string]int, name string) int {
	if d, ok := depths[name]; ok {
		return d
	}
	return len(depths)
}

// keptSet returns the drawn nodes as a set.
func keptSet(nodes []string) map[string]bool {
	kept := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		kept[n] = true
	}
	return kept
}

// layerColumns groups drawn nodes by depth, in depth order.
func layerColumns(nodes []string, depths map[string]int) [][]string {
	byDepth := make(map[int][]string)
	var order []int
	for _, n := range nodes {
		d := depthOf(depths, n)
		if byDepth[d] == nil {
			order = append(order, d)
		}
		byDepth[d] = append(byDepth[d], n)
	}
	sort.Ints(order)
	layers := make([][]string, 0, len(order))
	for _, d := range order {
		layers = append(layers, byDepth[d])
	}
	return layers
}

// columnWidths estimates each column's pixel width from its longest label.
func columnWidths(layers [][]string) []int {
	widths := make([]int, len(layers))
	for i, layer := range layers {
		for _, n := range layer {
			if w := svgLabelW(n); w > widths[i] {
				widths[i] = w
			}
		}
	}
	return widths
}

// svgLabelW estimates the pixel width of a node label.
func svgLabelW(name string) int {
	return len(shortName(name))*svgCharW + svgLabelP*2
}

// svgWidth sums column widths, gaps, and padding.
func svgWidth(widths []int) int {
	total := svgPad * 2
	for i, w := range widths {
		total += w
		if i > 0 {
			total += svgColGap
		}
	}
	return total
}

// svgHeight fits the tallest column.
func svgHeight(layers [][]string) int {
	tallest := 0
	for _, layer := range layers {
		if len(layer) > tallest {
			tallest = len(layer)
		}
	}
	return svgPad*2 + tallest*(svgNodeH+svgRowGap)
}

// svgOpen starts the SVG element.
func svgOpen(width, height int) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" font-family="monospace" font-size="12">`, width, height)
}

// svgMarker defines the edge arrowhead.
func svgMarker() string {
	return `<defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 1 L 9 5 L 0 9 z" fill="#94a3b8"/></marker></defs>`
}

// nodePositions maps each drawn node to its top-left corner.
func nodePositions(layers [][]string, widths []int) map[string][2]int {
	positions := make(map[string][2]int)
	x := svgPad
	for i, layer := range layers {
		y := svgPad
		for _, n := range layer {
			positions[n] = [2]int{x, y}
			y += svgNodeH + svgRowGap
		}
		x += widths[i] + svgColGap
	}
	return positions
}

// writeSVGNodes draws the node boxes and labels.
func writeSVGNodes(out *strings.Builder, entry string, layers [][]string, positions map[string][2]int) {
	for _, layer := range layers {
		for _, n := range layer {
			p := positions[n]
			out.WriteString(fmt.Sprintf(`<g><rect x="%d" y="%d" width="%d" height="%d" rx="4" fill="%s" stroke="#64748b"/>`,
				p[0], p[1], nodeWidth(n), svgNodeH, nodeFill(entry, n)))
			out.WriteString(fmt.Sprintf(`<text x="%d" y="%d">%s</text><title>%s</title></g>`,
				p[0]+svgLabelP, p[1]+17, template.HTMLEscapeString(shortName(n)), template.HTMLEscapeString(n)))
		}
	}
}

// nodeWidth estimates one node's pixel width from its label.
func nodeWidth(name string) int {
	return svgLabelW(name)
}

// nodeFill colors the entry and synthetic conditional nodes.
func nodeFill(entry, name string) string {
	if name == entry {
		return "#dbeafe"
	}
	if isSyntheticNode(name) {
		return "#fef3c7"
	}
	return "#f8fafc"
}

// isSyntheticNode reports whether name is a conditional node. Function and
// package names never contain @; synthetic nodes always do.
func isSyntheticNode(name string) bool {
	return strings.Contains(name, "@")
}

// writeSVGEdges draws lines for facts edges between drawn nodes.
func writeSVGEdges(out *strings.Builder, edges []callgraph.Edge, kept map[string]bool, positions map[string][2]int) {
	for _, e := range edges {
		if isDropped(kept, e) {
			continue
		}
		if e.Caller == e.Callee {
			continue
		}
		from := positions[e.Caller]
		to := positions[e.Callee]
		out.WriteString(svgEdge(e, from, to))
	}
}

// svgEdge draws one edge. A compacted path is dashed and names the node it
// passed through.
func svgEdge(e callgraph.Edge, from, to [2]int) string {
	line := fmt.Sprintf(`<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#94a3b8" marker-end="url(#arrow)"`,
		from[0]+nodeWidth(e.Caller), from[1]+svgNodeH/2, to[0], to[1]+svgNodeH/2)
	if e.Via == "" {
		return line + "/>"
	}
	line += ` stroke-dasharray="4 3"/>`
	return fmt.Sprintf("<g><title>via %s</title>%s</g>", template.HTMLEscapeString(e.Via), line)
}

// isDropped reports whether either end of e is not drawn.
func isDropped(kept map[string]bool, e callgraph.Edge) bool {
	return !kept[e.Caller] || isCalleeDropped(kept, e)
}

// isCalleeDropped reports whether the callee of e is not drawn.
func isCalleeDropped(kept map[string]bool, e callgraph.Edge) bool {
	return !kept[e.Callee]
}

func shortName(name string) string {
	if len(name) <= svgMaxLbl {
		return name
	}
	return name[:20] + "…" + name[len(name)-20:]
}

// truncated reports whether the SVG omits nodes.
func truncated(edges []callgraph.Edge, maxNodes int) bool {
	seen := make(map[string]bool)
	for _, e := range edges {
		seen[e.Caller] = true
		seen[e.Callee] = true
	}
	return len(seen) > maxNodes
}

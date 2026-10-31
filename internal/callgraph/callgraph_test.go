package callgraph

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testEntry = "github.com/nnutter/tom/internal/callgraph/testdata.Root"

func callees(edges []Edge, caller string) []string {
	var out []string
	for _, e := range edges {
		if e.Caller == caller {
			out = append(out, e.Callee)
		}
	}
	return out
}

func TestRootsRoutesConditionalsThroughSyntheticNodes(t *testing.T) {
	edges, err := Roots(context.Background(), Options{Entry: testEntry})
	require.NoError(t, err)
	require.NotEmpty(t, edges)

	// Every node is named: no empty callers or callees.
	for _, e := range edges {
		assert.NotEmpty(t, e.Caller)
		assert.NotEmpty(t, e.Callee)
	}

	// Edges are sorted and deduped.
	assert.True(t, sort.SliceIsSorted(edges, func(i, j int) bool {
		if edges[i].Caller != edges[j].Caller {
			return edges[i].Caller < edges[j].Caller
		}
		return edges[i].Callee < edges[j].Callee
	}), "edges are not sorted")
	seen := make(map[Edge]bool)
	for _, e := range edges {
		assert.False(t, seen[e], "duplicate edge %v", e)
		seen[e] = true
	}

	root := "github.com/nnutter/tom/internal/callgraph/testdata.Root"
	pos := "github.com/nnutter/tom/internal/callgraph/testdata.Positive"
	neg := "github.com/nnutter/tom/internal/callgraph/testdata.Negative"

	// The if body in Root routes through a synthetic if node.
	rootCalls := callees(edges, root)
	require.Len(t, rootCalls, 1, "Root should call only its if node, got %v", rootCalls)
	ifNode := rootCalls[0]
	assert.True(t, strings.HasPrefix(ifNode, "if@"), "expected if node, got %q", ifNode)
	assert.ElementsMatch(t, []string{pos, neg}, callees(edges, ifNode))

	// Root calls only through its if node: the length assertion above
	// already rules out direct Root -> Positive or Root -> Negative edges.

	// Positive uses for, range, and switch bodies.
	posCalls := callees(edges, pos)
	for _, kind := range []string{"for@", "range@", "switch@"} {
		assert.Contains(t, strings.Join(posCalls, "\n"), kind, "Positive should call through %s", kind)
	}
	for _, c := range posCalls {
		if strings.Contains(c, "@") {
			assert.Contains(t, callees(edges, c), "fmt.Sprint",
				"conditional node %q should call fmt.Sprint", c)
		}
	}

	// Negative uses a select body.
	negCalls := callees(edges, neg)
	require.Len(t, negCalls, 1, "Negative should call only its select node, got %v", negCalls)
	assert.True(t, strings.HasPrefix(negCalls[0], "select@"), "expected select node, got %q", negCalls[0])
	assert.Contains(t, callees(edges, negCalls[0]), "fmt.Sprint")
}

func TestRootsAcceptsModuleRelativeEntry(t *testing.T) {
	edges, err := Roots(context.Background(), Options{Entry: "internal/callgraph/testdata.Root"})
	require.NoError(t, err)
	assert.NotEmpty(t, edges)
}

func TestRootsTraversesLocalClosures(t *testing.T) {
	// A locally defined closure is traversed even though nothing calls it
	// statically, as with a cobra RunE closure stored in a struct.
	edges, err := Roots(context.Background(), Options{
		Entry: "github.com/nnutter/tom/internal/callgraph/testdata.Handler",
	})
	require.NoError(t, err)
	handler := "github.com/nnutter/tom/internal/callgraph/testdata.Handler"
	closure := handler + "$1"
	pos := "github.com/nnutter/tom/internal/callgraph/testdata.Positive"
	assert.Contains(t, callees(edges, closure), pos)
	assert.Contains(t, callees(edges, handler), "github.com/nnutter/tom/internal/callgraph/testdata.dispatch")
}

func TestRootsRepeatedCallsShareNoState(t *testing.T) {
	// Positions belong to each call's file set: a second Roots call over
	// the same files must still attribute conditional bodies.
	_, err := Roots(context.Background(), Options{
		Entry: "github.com/nnutter/tom/internal/callgraph/testdata.Handler",
	})
	require.NoError(t, err)
	edges, err := Roots(context.Background(), Options{Entry: testEntry})
	require.NoError(t, err)
	root := "github.com/nnutter/tom/internal/callgraph/testdata.Root"
	rootCalls := callees(edges, root)
	require.Len(t, rootCalls, 1)
	assert.True(t, strings.HasPrefix(rootCalls[0], "if@"))
}

func TestRootsErrors(t *testing.T) {
	for _, entry := range []string{"", "nodots", "example.com/nosuchpkg.Func", testEntry + ".Missing"} {
		_, err := Roots(context.Background(), Options{Entry: entry})
		assert.Error(t, err, "entry %q", entry)
	}
}

func TestRootsContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Roots(ctx, Options{Entry: testEntry})
	assert.Error(t, err)
}

func TestFormatEdges(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, FormatEdges(&buf, []Edge{
		{Caller: "a.Main", Callee: "if@main.go:1"},
		{Caller: "if@main.go:1", Callee: "fmt.Println"},
	}))
	assert.Equal(t, "calls(\"a.Main\", \"if@main.go:1\").\ncalls(\"if@main.go:1\", \"fmt.Println\").\n", buf.String())
}

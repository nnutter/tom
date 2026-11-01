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

// isTestdataNode reports whether name belongs to the testdata package.
func isTestdataNode(name string) bool {
	return strings.HasPrefix(name, "github.com/nnutter/tom/internal/callgraph/testdata.") || strings.Contains(name, "@calltest.go:")
}

func TestParseBoundary(t *testing.T) {
	for _, want := range []Boundary{BoundaryPackage, BoundaryModule, BoundaryStdlib, BoundaryAll} {
		got, err := ParseBoundary(string(want))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	got, err := ParseBoundary("ALL")
	require.NoError(t, err)
	assert.Equal(t, BoundaryAll, got)
	_, err = ParseBoundary("bogus")
	require.Error(t, err)
	assert.Len(t, Boundaries(), 4)
}

func TestIsStdlibPath(t *testing.T) {
	for _, path := range []string{"fmt", "os", "internal/abi", "net/http"} {
		assert.True(t, isStdlibPath(path), path)
	}
	for _, path := range []string{"github.com/spf13/pflag", "gopkg.in/yaml.v3", "github.com/nnutter/tom"} {
		assert.False(t, isStdlibPath(path), path)
	}
}

func TestCompactCollapsesOutsidePath(t *testing.T) {
	entry := "github.com/nnutter/tom/internal/callgraph/testdata.Sorted"
	facts, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryModule, Leaves: true})
	require.NoError(t, err)
	require.Len(t, facts, 1)
	assert.Equal(t, entry, facts[0].Caller)
	assert.Equal(t, "sort.Slice", facts[0].Via)
	assert.Equal(t, entry+"$1", facts[0].Callee)
}

func TestNoCompactKeepsThePath(t *testing.T) {
	entry := "github.com/nnutter/tom/internal/callgraph/testdata.Sorted"
	facts, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryModule, NoCompact: true, Leaves: true})
	require.NoError(t, err)
	require.Greater(t, len(facts), 1)
	for _, f := range facts {
		assert.Empty(t, f.Via, "no fact should be compacted")
	}
	assert.True(t, hasEdgeInto(facts, entry+"$1"))
}

func TestCompactionIsDefault(t *testing.T) {
	dflt, err := Roots(context.Background(), Options{Entry: testEntry})
	require.NoError(t, err)
	explicit, err := Roots(context.Background(), Options{Entry: testEntry, NoCompact: false})
	require.NoError(t, err)
	assert.Equal(t, explicit, dflt)
}

func TestDeepRevealsCallbackBehindFramework(t *testing.T) {
	// Sorted hands a closure to sort.Slice. A static graph cannot see it;
	// deep traversal follows the dynamic call and keeps the corridor.
	entry := "github.com/nnutter/tom/internal/callgraph/testdata.Sorted"
	deep, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryModule, Leaves: true})
	require.NoError(t, err)
	shallow, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryModule, NoDeep: true, Leaves: true})
	require.NoError(t, err)

	callback := entry + "$1"
	assert.True(t, hasEdgeInto(deep, callback), "deep must reach the callback")
	assert.False(t, hasEdgeInto(shallow, callback), "shallow stops at the boundary")
}

func TestDeepIsDefault(t *testing.T) {
	dflt, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryModule})
	require.NoError(t, err)
	deep, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryModule, NoDeep: false})
	require.NoError(t, err)
	assert.Equal(t, deep, dflt)
}

func TestDeepIsNoOpWhenNothingIsOutside(t *testing.T) {
	deep, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryAll})
	require.NoError(t, err)
	shallow, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryAll, NoDeep: true})
	require.NoError(t, err)
	assert.Equal(t, shallow, deep)
}

func TestDeepKeepsEverythingShallowKeeps(t *testing.T) {
	for _, b := range []Boundary{BoundaryPackage, BoundaryModule, BoundaryStdlib} {
		deep, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: b})
		require.NoError(t, err)
		shallow, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: b, NoDeep: true})
		require.NoError(t, err)
		kept := make(map[Edge]bool, len(deep))
		for _, e := range deep {
			kept[e] = true
		}
		for _, e := range shallow {
			assert.True(t, kept[e], "boundary %s dropped %v", b, e)
		}
	}
}

// reachedFromOutside reports whether code outside the module calls name.
func reachedFromOutside(edges []Edge, name string) bool {
	for _, e := range edges {
		if !strings.HasSuffix(e.Callee, name) {
			continue
		}
		if !strings.HasPrefix(leavePoint(e), "github.com/nnutter/tom") {
			return true
		}
	}
	return false
}

// leavePoint returns the node where a fact left the module: the via node for
// a compacted path, or the caller for a direct call.
func leavePoint(e Edge) string {
	if e.Via != "" {
		return e.Via
	}
	return e.Caller
}

// hasCalleePrefix reports whether any edge targets a name with the prefix.
func hasCalleePrefix(edges []Edge, prefix string) bool {
	for _, e := range edges {
		if strings.HasPrefix(e.Callee[:min(len(e.Callee), len(prefix))], prefix) {
			return true
		}
	}
	return false
}

// hasEdgeInto reports whether any edge in edges targets name.
func hasEdgeInto(edges []Edge, name string) bool {
	for _, e := range edges {
		if e.Callee == name {
			return true
		}
	}
	return false
}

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
	edges, err := Roots(context.Background(), Options{Entry: testEntry, Leaves: true})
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

func TestResolve(t *testing.T) {
	canonical, err := Resolve("", "internal/callgraph/testdata.Root")
	require.NoError(t, err)
	assert.Equal(t, testEntry, canonical)
	_, err = Resolve("", "nodots")
	assert.Error(t, err)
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

func TestBoundaryPackageStopsAtPackageExit(t *testing.T) {
	edges, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryPackage})
	require.NoError(t, err)
	require.NotEmpty(t, edges)
	// Every caller is in the entry package; calls leaving it are leaves.
	for _, e := range edges {
		assert.True(t, isTestdataNode(e.Caller), "caller %q crosses the package boundary", e.Caller)
	}
	// The call to fmt leaves the package, so it appears but descends no further.
	assert.Empty(t, callees(edges, "fmt.Sprint"), "fmt.Sprint should be a leaf")
	// Positive is in the same package, so its body is still mapped.
	pos := "github.com/nnutter/tom/internal/callgraph/testdata.Positive"
	assert.NotEmpty(t, callees(edges, pos))
}

func TestBoundaryModuleStopsAtModuleExit(t *testing.T) {
	edges, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryModule})
	require.NoError(t, err)
	for _, e := range edges {
		assert.True(t, isTestdataNode(e.Caller), "caller %q crosses the module boundary", e.Caller)
	}
	assert.Empty(t, callees(edges, "fmt.Sprint"), "fmt.Sprint should be a leaf")
}

func TestBoundaryDefaultIsModule(t *testing.T) {
	dflt, err := Roots(context.Background(), Options{Entry: testEntry})
	require.NoError(t, err)
	module, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryModule})
	require.NoError(t, err)
	assert.Equal(t, module, dflt)
}

func TestBoundaryAllDescendsEverywhere(t *testing.T) {
	edges, err := Roots(context.Background(), Options{Entry: testEntry, Boundary: BoundaryAll})
	require.NoError(t, err)
	assert.NotEmpty(t, callees(edges, "fmt.Sprint"), "fmt.Sprint should be mapped under the all boundary")
}

func TestBoundaryStdlibDescendsDependenciesButNotStdlib(t *testing.T) {
	entry := "github.com/nnutter/tom/internal/callgraph/testdata.Dep"
	module, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryModule})
	require.NoError(t, err)
	stdlib, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryStdlib})
	require.NoError(t, err)
	all, err := Roots(context.Background(), Options{Entry: entry, Boundary: BoundaryAll})
	require.NoError(t, err)

	// The third-party call is a leaf under the module boundary and a
	// mapped node under the stdlib boundary.
	pflagCall := "(*github.com/spf13/pflag.FlagSet).BoolP"
	assert.Empty(t, callees(module, pflagCall))
	assert.NotEmpty(t, callees(stdlib, pflagCall))

	// The standard library is entered but never descended.
	assert.Less(t, len(module), len(stdlib))
	assert.Less(t, len(stdlib), len(all))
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

	var through bytes.Buffer
	require.NoError(t, FormatEdges(&through, []Edge{
		{Caller: "a.Main", Via: "sort.Slice", Callee: "a.less"},
	}))
	assert.Equal(t, "through(\"a.Main\", \"sort.Slice\", \"a.less\").\n", through.String())
}

func TestCorridorReachesHandlerBehindFramework(t *testing.T) {
	// fang.Execute dispatches through cobra to a command's RunE closure,
	// which lives in this package. The corridor is five frames deep, so a
	// shorter bound silently turns the framework into a leaf.
	facts, err := Roots(context.Background(), Options{
		Entry:    "github.com/nnutter/tom/cmd.Execute",
		Boundary: BoundaryModule,
	})
	require.NoError(t, err)
	// Outside code must reach each handler, which is the corridor the
	// bound protects.
	for _, want := range []string{"NewMapCmd$1", "NewCallsCmd$1", "NewWebCmd$1"} {
		assert.True(t, reachedFromOutside(facts, want),
			"the framework must reach the %s handler", want)
	}
}

func TestLeavesAreDroppedByDefault(t *testing.T) {
	// Root's only calls into fmt are leaves: nothing calls on from them.
	plain, err := Roots(context.Background(), Options{Entry: testEntry})
	require.NoError(t, err)
	for _, e := range plain {
		assert.False(t, strings.HasPrefix(e.Callee, "fmt."),
			"a leaf call survived: %v", e)
	}
	withLeaves, err := Roots(context.Background(), Options{Entry: testEntry, Leaves: true})
	require.NoError(t, err)
	assert.True(t, hasCalleePrefix(withLeaves, "fmt."), "--leaves keeps the dead-end calls")
	assert.Greater(t, len(withLeaves), len(plain))
}

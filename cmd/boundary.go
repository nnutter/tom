package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/pflag"

	"github.com/nnutter/tom/internal/callgraph"
)

// boundaryValue is a pflag.Value accepting a call graph boundary as one of
// package, module, or all.
type boundaryValue struct {
	boundary callgraph.Boundary
}

var _ pflag.Value = (*boundaryValue)(nil)

// newBoundaryValue returns a boundary flag value with the default set.
func newBoundaryValue() *boundaryValue {
	b, err := callgraph.ParseBoundary(string(callgraph.BoundaryModule))
	if err != nil {
		panic(err)
	}
	return &boundaryValue{boundary: b}
}

// Set parses s as a boundary name.
func (b *boundaryValue) Set(s string) error {
	parsed, err := callgraph.ParseBoundary(s)
	if err != nil {
		return err
	}
	b.boundary = parsed
	return nil
}

// String returns the boundary name.
func (b *boundaryValue) String() string {
	return string(b.boundary)
}

// Type reports the accepted boundary values for usage text.
func (b *boundaryValue) Type() string {
	names := make([]string, 0, len(callgraph.Boundaries()))
	for _, boundary := range callgraph.Boundaries() {
		names = append(names, string(boundary))
	}
	return strings.Join(names, "|")
}

// boundaryCompletions lists boundary choices for shell completion, pairing
// each value with its description.
func boundaryCompletions() []string {
	return []string{
		fmt.Sprintf("%s\t%s", callgraph.BoundaryPackage, "stop at calls leaving the entry point's package"),
		fmt.Sprintf("%s\t%s", callgraph.BoundaryModule, "stop at calls leaving the entry point's module"),
		fmt.Sprintf("%s\t%s", callgraph.BoundaryStdlib, "stop at calls entering the standard library"),
		fmt.Sprintf("%s\t%s", callgraph.BoundaryAll, "descend through every reachable call"),
	}
}

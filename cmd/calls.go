package cmd

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/tom/internal/callgraph"
)

// NewCallsCmd builds the calls subcommand, which renders the call graph
// reachable from an entry point as calls facts.
func NewCallsCmd() *cobra.Command {
	boundary := newBoundaryValue()
	cmd := &cobra.Command{
		Use:   "calls <entry>",
		Short: "Generate a call graph from an entry point",
		Long: `Render the call graph reachable from an entry point as one
calls fact per edge, for LLM consumption.

The entry names a package-qualified function or method:
  example.com/mod/pkg.Func         a package-level function
  example.com/mod/pkg.Type.Method  a method

The package part may be module-relative, as in go list. Calls made
inside a conditional body (if, for, range, switch, select) route
through a synthetic node named for the construct, e.g.
calls("example.com/mod/main.main", "if@main.go:12").

The boundary stops descent where calls leave a scope. Calls that
cross it still appear as edges; their callees are leaves:
  package  stop at calls leaving the entry point's package
  module   stop at calls leaving the entry point's module (default)
  stdlib   stop at calls entering the standard library
  all      descend through every reachable call`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			edges, err := callgraph.Roots(cmd.Context(), callgraph.Options{
				Entry:    args[0],
				Boundary: boundary.boundary,
			})
			if err != nil {
				return err
			}
			return callgraph.FormatEdges(cmd.OutOrStdout(), edges)
		},
	}
	cmd.Flags().Var(boundary, "boundary", "stop descent at "+boundary.Type())
	_ = cmd.RegisterFlagCompletionFunc("boundary", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		return boundaryCompletions(), cobra.ShellCompDirectiveNoFileComp
	})
	return cmd
}

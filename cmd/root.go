// Package cmd implements the tom command line interface.
package cmd

import (
	"context"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"
)

// NewRootCmd builds the tom root command. version is shown by the
// --version flag; main passes the build-time main.version value here.
func NewRootCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tom",
		Version: version,
		Short:   "Generate text maps of Go source code structure",
		Long: `tom (tomography) renders the structure of Go source code as
text maps with successively deeper slices for LLM consumption.

Run "tom map" to map a module or package.`,
		SilenceUsage: true,
	}
	cmd.AddCommand(NewMapCmd())
	cmd.AddCommand(NewCallsCmd())
	cmd.AddCommand(NewWebCmd())
	return cmd
}

// Execute runs the tom CLI with Fang-enhanced help and errors.
func Execute(version string) error {
	return fang.Execute(context.Background(), NewRootCmd(version), fang.WithVersion(version))
}

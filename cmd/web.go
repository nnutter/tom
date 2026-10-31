package cmd

import (
	"net/http"

	"github.com/spf13/cobra"

	"github.com/nnutter/tom/internal/web"
)

// NewWebCmd builds the web subcommand, which serves the call graph UI.
func NewWebCmd() *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "web",
		Short: "Serve the call graph web UI",
		Long: `Serve the call graph browser UI: enter an entry point and
browse its calls facts and graph. Analysis runs on demand in the
server process, starting from its working directory.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			srv := &http.Server{Addr: addr, Handler: web.NewServer().Handler()}
			return srv.ListenAndServe()
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":8080", "address to listen on")
	return cmd
}

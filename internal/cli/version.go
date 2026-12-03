package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sssamridhi/repodoctor/internal/version"
)

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version and build information",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "repodoctor %s\n", version.String())
		},
	}
}

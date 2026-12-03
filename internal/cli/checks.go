package cli

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks"
)

func newChecksCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "checks",
		Short: "List the available checks and the rules they emit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			reg, err := check.NewRegistry(checks.Default()...)
			if err != nil {
				return fail(err)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for i, c := range reg.All() {
				if i > 0 {
					fmt.Fprintln(tw)
				}
				fmt.Fprintf(tw, "%s\t\t%s\n", c.ID(), c.Description())
				for _, r := range c.Rules() {
					fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.ID, r.Severity, r.Summary)
				}
			}
			return tw.Flush()
		},
	}
}

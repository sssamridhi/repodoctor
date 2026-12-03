package cli

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/plugin"
)

// pluginGlob describes plugin executable names in help texts.
const pluginGlob = plugin.Prefix + "<id>"

func newChecksCommand() *cobra.Command {
	var noPlugins bool
	cmd := &cobra.Command{
		Use:   "checks",
		Short: "List the available checks and the rules they emit",
		Long: `checks lists the built-in checks and any plugins found on PATH (executables
named ` + pluginGlob + `), with every rule each one can emit.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			reg, err := check.NewRegistry(availableChecks(cmd.Context(), noPlugins, cmd.ErrOrStderr())...)
			if err != nil {
				return fail(err)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for i, c := range reg.All() {
				if i > 0 {
					fmt.Fprintln(tw)
				}
				fmt.Fprintf(tw, "%s\t\t%s\n", c.ID(), c.Description())
				if p, ok := c.(*plugin.Plugin); ok {
					fmt.Fprintf(tw, "  \t\t%s\n", p.Path())
				}
				for _, r := range c.Rules() {
					fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.ID, r.Severity, r.Summary)
				}
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&noPlugins, "no-plugins", false, "list only the built-in checks")
	return cmd
}

package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks"
	"github.com/sssamridhi/repodoctor/internal/plugin"
)

// availableChecks returns the built-in checks followed by the plugins
// found on PATH. Plugins that fail to load, or whose ID is already taken,
// are skipped with a warning on warn.
func availableChecks(ctx context.Context, noPlugins bool, warn io.Writer) []check.Check {
	all := checks.Default()
	if noPlugins {
		return all
	}
	taken := map[string]bool{}
	for _, c := range all {
		taken[c.ID()] = true
	}
	plugins, errs := plugin.Discover(ctx, os.Getenv("PATH"))
	for _, err := range errs {
		fmt.Fprintf(warn, "repodoctor: skipping %v\n", err)
	}
	for _, p := range plugins {
		if taken[p.ID()] {
			fmt.Fprintf(warn, "repodoctor: skipping plugin %s: a built-in check has the same ID\n", p.Path())
			continue
		}
		taken[p.ID()] = true
		all = append(all, p)
	}
	return all
}

// rulesOf lists every rule the given checks can emit, in order, for SARIF
// rule metadata.
func rulesOf(cs []check.Check) []check.Rule {
	var rules []check.Rule
	for _, c := range cs {
		rules = append(rules, c.Rules()...)
	}
	return rules
}

// Package largefiles flags big files that would be committed. Large blobs
// bloat every clone forever, and GitHub rejects files over 100 MB.
package largefiles

import (
	"context"
	"fmt"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
)

// Default size thresholds, overridable in .repodoctor.yml. GitHub warns at
// 50 MiB and refuses pushes over 100 MiB.
const (
	WarnBytes  int64 = 5 << 20
	ErrorBytes int64 = 50 << 20
)

// Rules emitted by this check.
var (
	RuleLarge = check.Rule{
		ID: "largefiles.large", Severity: diag.Warn,
		Summary: "File larger than the warning threshold (default 5 MiB)",
	}
	RuleHuge = check.Rule{
		ID: "largefiles.huge", Severity: diag.Error,
		Summary: "File larger than the error threshold (default 50 MiB)",
	}
)

// Check implements check.Check.
type Check struct{}

// New returns the largefiles check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "largefiles" }

// Description implements check.Check.
func (Check) Description() string {
	return "Flags large files that are tracked or not gitignored"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule { return []check.Rule{RuleLarge, RuleHuge} }

// Run implements check.Check.
func (Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	warn, huge := rc.Config.LargeFileWarnBytes(), rc.Config.LargeFileErrorBytes()
	var out []diag.Diagnostic
	for _, f := range rc.Index.Files() {
		if f.Size < warn || !rc.Committable(f.Path) {
			continue
		}
		rule := RuleLarge
		desc := "Every clone downloads every version of this file forever, even after it is deleted."
		if f.Size >= huge {
			rule = RuleHuge
			desc = "GitHub warns about files over 50 MiB and rejects pushes containing files over 100 MiB. " + desc
		}
		out = append(out, rule.Diag(diag.Diagnostic{
			Title:          fmt.Sprintf("%s is %s", f.Base(), HumanSize(f.Size)),
			Description:    desc,
			File:           f.Path,
			Recommendation: "Store it with Git LFS, publish it as a release asset, or add it to .gitignore if it is a build artifact.",
		}))
	}
	return out, nil
}

// HumanSize formats a byte count with binary units: "12.3 MiB".
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

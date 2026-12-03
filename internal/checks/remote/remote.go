// Package remote checks what only the hosting service knows: whether the
// repository is archived, described, protected and recently active. It
// produces nothing for local scans.
package remote

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
)

// Rules emitted by this check.
var (
	RuleRepository = check.Rule{
		ID: "remote.repository", Severity: diag.Info,
		Summary: "Hosting service metadata",
	}
	RuleArchived = check.Rule{
		ID: "remote.archived", Severity: diag.Warn,
		Summary: "Repository is archived",
	}
	RuleDescriptionMissing = check.Rule{
		ID: "remote.description-missing", Severity: diag.Warn,
		Summary: "Repository has no description",
	}
	RuleUnprotected = check.Rule{
		ID: "remote.branch-unprotected", Severity: diag.Warn,
		Summary: "Default branch has no protection rules",
	}
	RuleLicenseUnrecognized = check.Rule{
		ID: "remote.license-unrecognized", Severity: diag.Warn,
		Summary: "The hosting service cannot identify the license",
	}
	RuleInactive = check.Rule{
		ID: "remote.inactive", Severity: diag.Warn,
		Summary: "No pushes for longer than the staleness threshold",
	}
)

// Check implements check.Check.
type Check struct {
	// Now returns the current time; tests replace it.
	Now func() time.Time
}

// New returns the remote check.
func New() check.Check { return Check{Now: time.Now} }

// ID implements check.Check.
func (Check) ID() string { return "remote" }

// Description implements check.Check.
func (Check) Description() string {
	return "Checks hosting metadata (archived, description, branch protection, activity); remote scans only"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleRepository, RuleArchived, RuleDescriptionMissing, RuleUnprotected, RuleLicenseUnrecognized, RuleInactive}
}

// Run implements check.Check.
func (c Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	m := rc.Remote
	if m == nil {
		return nil, nil
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}

	facts := []string{fmt.Sprintf("%d star%s", m.Stars, plural(m.Stars)), fmt.Sprintf("%d open issue%s", m.OpenIssues, plural(m.OpenIssues))}
	if m.Fork {
		facts = append(facts, "fork")
	}
	if m.Private {
		facts = append(facts, "private")
	}
	if len(m.Topics) > 0 {
		facts = append(facts, "topics: "+strings.Join(m.Topics, ", "))
	}
	out := []diag.Diagnostic{RuleRepository.Diag(diag.Diagnostic{
		Title:       fmt.Sprintf("%s at %s", m.FullName, m.Ref),
		Description: strings.Join(facts, " · ") + ".",
	})}

	if m.Archived {
		out = append(out, RuleArchived.Diag(diag.Diagnostic{
			Title:          "Repository is archived",
			Description:    "The repository is read-only and no longer maintained. It will not receive security fixes.",
			Recommendation: "Prefer a maintained fork or alternative before depending on it.",
		}))
	}
	if m.Description == "" {
		out = append(out, RuleDescriptionMissing.Diag(diag.Diagnostic{
			Title:          "No repository description",
			Description:    "The description is shown in search results and repository lists; without it, people cannot tell what the project is at a glance.",
			Recommendation: "Add a one-sentence description and a few topics in the repository settings.",
		}))
	}
	if m.Protected != nil && !*m.Protected && !m.Archived {
		out = append(out, RuleUnprotected.Diag(diag.Diagnostic{
			Title:          fmt.Sprintf("Branch %s is not protected", m.DefaultBranch),
			Description:    "Anyone with write access can push directly to the default branch, force-push over history, or merge without CI passing.",
			Recommendation: "Add a branch protection rule or ruleset that requires pull requests and passing status checks.",
		}))
	}
	if m.License == "NOASSERTION" || m.License == "other" {
		out = append(out, RuleLicenseUnrecognized.Diag(diag.Diagnostic{
			Title:          "License file not recognized",
			Description:    "A license file exists but GitHub cannot match it to a known license, so the repository shows no license and tools that check licenses will flag it.",
			Recommendation: "Use the unmodified text of a standard license from https://choosealicense.com.",
		}))
	}
	staleAfter := time.Duration(rc.Config.StaleAfterDays()) * 24 * time.Hour
	if !m.PushedAt.IsZero() && now().Sub(m.PushedAt) > staleAfter && !m.Archived {
		days := int(now().Sub(m.PushedAt).Hours() / 24)
		out = append(out, RuleInactive.Diag(diag.Diagnostic{
			Title:          fmt.Sprintf("No pushes for %d days", days),
			Description:    "The repository has not been updated in a long time; dependencies and base images are probably outdated.",
			Recommendation: "Update dependencies, or archive the repository if it is no longer maintained.",
		}))
	}
	return out, nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Package gitcheck reports on the repository's git state: history
// statistics, staleness, a missing .gitignore, and files that are committed
// even though .gitignore now excludes them.
package gitcheck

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
		ID: "git.repository", Severity: diag.Info,
		Summary: "Git history statistics",
	}
	RuleNotRepository = check.Rule{
		ID: "git.not-repository", Severity: diag.Info,
		Summary: "Not a git work tree, or git is not installed",
	}
	RuleStale = check.Rule{
		ID: "git.stale", Severity: diag.Warn,
		Summary: "No commits for longer than the staleness threshold (default 365 days)",
	}
	RuleGitignoreMissing = check.Rule{
		ID: "git.gitignore-missing", Severity: diag.Warn,
		Summary: "No .gitignore at the repository root",
	}
	RuleTrackedIgnored = check.Rule{
		ID: "git.tracked-ignored", Severity: diag.Warn,
		Summary: "Files are committed although .gitignore excludes them",
	}
)

// Check implements check.Check.
type Check struct {
	// Now returns the current time; tests replace it.
	Now func() time.Time
}

// New returns the git check.
func New() check.Check { return Check{Now: time.Now} }

// ID implements check.Check.
func (Check) ID() string { return "git" }

// Description implements check.Check.
func (Check) Description() string {
	return "Reports git history statistics, staleness and .gitignore problems"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleRepository, RuleNotRepository, RuleStale, RuleGitignoreMissing, RuleTrackedIgnored}
}

// Run implements check.Check.
func (c Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic
	if !rc.Index.Has(".gitignore") {
		out = append(out, RuleGitignoreMissing.Diag(diag.Diagnostic{
			Title:          ".gitignore missing",
			Description:    "Without a .gitignore, build output, dependency folders, editor files and local .env files are easy to commit by accident.",
			Recommendation: "Add a .gitignore; github.com/github/gitignore has templates for every major language.",
		}))
	}

	if !rc.HasGit() {
		return append(out, RuleNotRepository.Diag(diag.Diagnostic{
			Title:       "Not a git repository",
			Description: "The directory is not inside a git work tree, or git is not installed. Checks fall back to .gitignore rules to decide what would be committed.",
		})), nil
	}

	s := rc.Git.Summary
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	title := fmt.Sprintf("%d commit%s by %d contributor%s", s.Commits, plural(s.Commits), s.Contributors, plural(s.Contributors))
	if s.Branch != "" && s.Branch != "HEAD" {
		title += " on " + s.Branch
	}
	desc := fmt.Sprintf("%d tracked files.", s.TrackedFiles)
	if !s.LastCommit.IsZero() {
		desc = fmt.Sprintf("Last commit %s; %d tracked files.", Age(now().Sub(s.LastCommit)), s.TrackedFiles)
	}
	if s.Commits == 0 {
		title = "Git repository with no commits yet"
	}
	out = append(out, RuleRepository.Diag(diag.Diagnostic{Title: title, Description: desc}))

	staleAfter := time.Duration(rc.Config.StaleAfterDays()) * 24 * time.Hour
	if !s.LastCommit.IsZero() && now().Sub(s.LastCommit) > staleAfter {
		out = append(out, RuleStale.Diag(diag.Diagnostic{
			Title:          "Last commit was " + Age(now().Sub(s.LastCommit)),
			Description:    "The repository has not changed in a long time. Dependencies and base images are likely outdated and may carry known vulnerabilities.",
			Recommendation: "Update dependencies, or mark the project as archived or unmaintained in its README.",
		}))
	}

	var ignored []string
	for _, f := range rc.Index.Files() {
		if rc.Tracked(f.Path) && rc.Ignored(f.Path) {
			ignored = append(ignored, f.Path)
		}
	}
	if len(ignored) > 0 {
		examples := ignored[:min(5, len(ignored))]
		out = append(out, RuleTrackedIgnored.Diag(diag.Diagnostic{
			Title:          fmt.Sprintf("%d committed file%s match .gitignore", len(ignored), plural(len(ignored))),
			Description:    fmt.Sprintf("These files were committed before a .gitignore rule excluded them, so git keeps tracking them: %s.", strings.Join(examples, ", ")),
			File:           ignored[0],
			Recommendation: "Run `git rm --cached <file>` for each file that should not be in the repository.",
		}))
	}
	return out, nil
}

// Age renders a duration as a rough human age: "3 hours ago", "2 years ago".
func Age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return ago(int(d/time.Minute), "minute")
	case d < 24*time.Hour:
		return ago(int(d/time.Hour), "hour")
	case d < 60*24*time.Hour:
		return ago(int(d/(24*time.Hour)), "day")
	case d < 730*24*time.Hour:
		return ago(int(d/(30*24*time.Hour)), "month")
	default:
		return ago(int(d/(365*24*time.Hour)), "year")
	}
}

func ago(n int, unit string) string {
	return fmt.Sprintf("%d %s%s ago", n, unit, plural(n))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

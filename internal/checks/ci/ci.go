// Package ci finds continuous-integration configuration and lints GitHub
// Actions workflows for the most common supply-chain mistakes.
//
// Workflows are scanned line by line rather than parsed as YAML. The
// constructs checked here (uses:, permissions:, pull_request_target) are
// written one per line in practice, and avoiding a YAML dependency keeps the
// binary standard-library only.
package ci

import (
	"context"
	"fmt"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/content"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RulePresent = check.Rule{
		ID: "ci.present", Severity: diag.Info,
		Summary: "CI configuration found",
	}
	RuleMissing = check.Rule{
		ID: "ci.missing", Severity: diag.Warn,
		Summary: "No CI configuration found",
	}
	RuleUnpinnedAction = check.Rule{
		ID: "ci.unpinned-action", Severity: diag.Warn,
		Summary: "Action referenced by a branch or without a version",
	}
	RulePermissionsMissing = check.Rule{
		ID: "ci.permissions-missing", Severity: diag.Warn,
		Summary: "Workflow does not restrict GITHUB_TOKEN permissions",
	}
	RulePullRequestTarget = check.Rule{
		ID: "ci.pull-request-target", Severity: diag.Error,
		Summary: "pull_request_target workflow checks out untrusted code",
	}
	RuleDependencyUpdates = check.Rule{
		ID: "ci.dependency-updates-missing", Severity: diag.Warn,
		Summary: "No Dependabot or Renovate configuration",
	}
)

// dependencyBots are the files that configure automated dependency updates.
var dependencyBots = []string{
	".github/dependabot.yml", ".github/dependabot.yaml",
	"renovate.json", "renovate.json5", ".renovaterc", ".renovaterc.json",
	".github/renovate.json", ".github/renovate.json5", ".gitlab/renovate.json",
}

// providers maps CI systems to the files that configure them.
var providers = []struct {
	name  string
	match func(f repo.File) bool
}{
	{"GitHub Actions", IsWorkflow},
	{"GitLab CI", func(f repo.File) bool { return f.Path == ".gitlab-ci.yml" }},
	{"CircleCI", func(f repo.File) bool { return f.Path == ".circleci/config.yml" }},
	{"Jenkins", func(f repo.File) bool { return f.Path == "Jenkinsfile" }},
	{"Azure Pipelines", func(f repo.File) bool { return f.Path == "azure-pipelines.yml" }},
	{"Travis CI", func(f repo.File) bool { return f.Path == ".travis.yml" }},
	{"Bitbucket Pipelines", func(f repo.File) bool { return f.Path == "bitbucket-pipelines.yml" }},
	{"Buildkite", func(f repo.File) bool { return strings.HasPrefix(f.Path, ".buildkite/pipeline.") }},
}

// IsWorkflow reports whether f is a GitHub Actions workflow file.
func IsWorkflow(f repo.File) bool {
	return f.Dir() == ".github/workflows" && (f.Ext() == ".yml" || f.Ext() == ".yaml")
}

// Check implements check.Check.
type Check struct{}

// New returns the ci check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "ci" }

// Description implements check.Check.
func (Check) Description() string {
	return "Finds CI configuration and lints GitHub Actions workflows"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RulePresent, RuleMissing, RuleUnpinnedAction, RulePermissionsMissing, RulePullRequestTarget, RuleDependencyUpdates}
}

// Run implements check.Check.
func (Check) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic
	for _, p := range providers {
		files := rc.Index.Match(p.match)
		if len(files) == 0 {
			continue
		}
		d := diag.Diagnostic{Title: p.name + " configured", File: files[0].Path}
		if len(files) > 1 {
			d.Title = fmt.Sprintf("%s configured (%d workflows)", p.name, len(files))
			d.File = ""
			d.Description = fmt.Sprintf("Found %d %s configuration files.", len(files), p.name)
		} else {
			d.Description = fmt.Sprintf("%s runs from %s.", p.name, files[0].Path)
		}
		out = append(out, RulePresent.Diag(d))
	}
	if len(out) == 0 {
		return []diag.Diagnostic{RuleMissing.Diag(diag.Diagnostic{
			Title:          "No CI configuration found",
			Description:    "Nothing builds or tests this repository automatically, so regressions are only caught when someone happens to run the tests locally.",
			Recommendation: "Add a workflow under .github/workflows that builds the project and runs its tests on every push and pull request.",
		})}, nil
	}

	if len(rc.Index.Match(IsWorkflow)) > 0 && len(rc.Profile.Manifests) > 0 && !hasDependencyBot(rc.Index) {
		out = append(out, RuleDependencyUpdates.Diag(diag.Diagnostic{
			Title:          "Dependencies are not updated automatically",
			Description:    "The project has dependency manifests but no Dependabot or Renovate configuration, so outdated and vulnerable dependencies are only noticed when someone looks.",
			Recommendation: "Add .github/dependabot.yml with an entry per package ecosystem (and one for github-actions), or a renovate.json.",
		}))
	}

	lint, err := content.Scan(ctx, rc.Index, rc.Index.Match(IsWorkflow), content.Options{}, LintWorkflow)
	return append(out, lint...), err
}

func hasDependencyBot(ix *repo.Index) bool {
	for _, name := range dependencyBots {
		if ix.Has(name) {
			return true
		}
	}
	return false
}

// LintWorkflow returns the findings for one GitHub Actions workflow.
func LintWorkflow(f repo.File, data []byte) []diag.Diagnostic {
	var out []diag.Diagnostic
	hasPermissions := false
	prTargetLine := 0
	checkoutHeadLine := 0

	content.Lines(data, func(n int, raw []byte) bool {
		line := stripComment(string(raw))
		trimmed := strings.TrimSpace(line)
		key := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))

		switch {
		case strings.HasPrefix(key, "permissions:"):
			hasPermissions = true
		case strings.Contains(trimmed, "pull_request_target") && prTargetLine == 0:
			prTargetLine = n
		case strings.Contains(trimmed, "github.event.pull_request.head.") && checkoutHeadLine == 0:
			checkoutHeadLine = n
		}

		if !strings.HasPrefix(key, "uses:") {
			return true
		}
		ref := strings.Trim(strings.TrimSpace(strings.TrimPrefix(key, "uses:")), `"'`)
		if ref == "" || strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
			return true
		}
		action, version, hasVersion := strings.Cut(ref, "@")
		if hasVersion && !isBranch(version) {
			return true
		}
		title := fmt.Sprintf("%s is not pinned to a version", action)
		if hasVersion {
			title = fmt.Sprintf("%s is pinned to branch %s", action, version)
		}
		out = append(out, RuleUnpinnedAction.Diag(diag.Diagnostic{
			Title:          title,
			Description:    "A branch reference runs whatever code the action's owner pushes next, without review. A compromised or careless update executes in your workflow with its secrets.",
			File:           f.Path,
			Line:           n,
			Recommendation: fmt.Sprintf("Pin %s to a release tag, or better, to a full commit SHA with the tag in a comment.", action),
		}))
		return true
	})

	if !hasPermissions {
		out = append(out, RulePermissionsMissing.Diag(diag.Diagnostic{
			Title:          "No permissions block in " + f.Base(),
			Description:    "Without a permissions block the workflow's GITHUB_TOKEN gets the repository's default scope, which is often read-write. A compromised step can then push code or publish releases.",
			File:           f.Path,
			Recommendation: "Add `permissions: contents: read` at the top level and grant more only to the jobs that need it.",
		}))
	}
	if prTargetLine > 0 && checkoutHeadLine > 0 {
		out = append(out, RulePullRequestTarget.Diag(diag.Diagnostic{
			Title:          "pull_request_target checks out the pull request's code",
			Description:    "pull_request_target runs with write permissions and secrets, and this workflow checks out the untrusted head of the pull request. Anyone who opens a pull request can run code with those privileges.",
			File:           f.Path,
			Line:           checkoutHeadLine,
			Recommendation: "Use the pull_request trigger for building untrusted code, or split the workflow so the privileged part never executes pull request code.",
		}))
	}
	return out
}

func isBranch(v string) bool {
	switch strings.ToLower(v) {
	case "main", "master", "head", "develop", "dev", "trunk", "latest":
		return true
	}
	return false
}

// stripComment removes a trailing YAML comment. A '#' only starts a
// comment at the beginning of the line or after whitespace.
func stripComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return s[:i]
		}
	}
	return s
}

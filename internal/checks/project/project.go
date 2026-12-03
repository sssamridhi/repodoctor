// Package project reports the languages, package managers and dependency
// manifests a repository uses, and flags manifests that lack a lockfile.
package project

import (
	"context"
	"fmt"
	"path"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RuleLanguage = check.Rule{
		ID: "project.language", Severity: diag.Info,
		Summary: "Programming language detected",
	}
	RulePackageManager = check.Rule{
		ID: "project.package-manager", Severity: diag.Info,
		Summary: "Package manager detected",
	}
	RuleLockfileMissing = check.Rule{
		ID: "project.lockfile-missing", Severity: diag.Warn,
		Summary: "Dependency manifest has no lockfile",
	}
	RuleUnknown = check.Rule{
		ID: "project.unknown", Severity: diag.Warn,
		Summary: "Could not determine the project type",
	}
)

// Check implements check.Check.
type Check struct{}

// New returns the project check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "project" }

// Description implements check.Check.
func (Check) Description() string {
	return "Detects languages, package managers and dependency manifests"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleLanguage, RulePackageManager, RuleLockfileMissing, RuleUnknown}
}

// lockfileExpected lists package managers whose ecosystem expects a
// committed lockfile for reproducible installs, with the file to suggest
// and the command that generates it.
var lockfileExpected = map[string]struct{ file, command string }{
	"npm":      {"package-lock.json", "npm install"},
	"pnpm":     {"pnpm-lock.yaml", "pnpm install"},
	"yarn":     {"yarn.lock", "yarn install"},
	"bun":      {"bun.lock", "bun install"},
	"poetry":   {"poetry.lock", "poetry lock"},
	"pdm":      {"pdm.lock", "pdm lock"},
	"uv":       {"uv.lock", "uv lock"},
	"pipenv":   {"Pipfile.lock", "pipenv lock"},
	"cargo":    {"Cargo.lock", "cargo generate-lockfile"},
	"bundler":  {"Gemfile.lock", "bundle install"},
	"composer": {"composer.lock", "composer install"},
	"mix":      {"mix.lock", "mix deps.get"},
	"pub":      {"pubspec.lock", "dart pub get"},
}

// Run implements check.Check.
func (Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	p := rc.Profile
	if len(p.Languages) == 0 {
		return []diag.Diagnostic{RuleUnknown.Diag(diag.Diagnostic{
			Title:          "Could not determine the project type",
			Description:    "No dependency manifest (go.mod, package.json, pyproject.toml, Cargo.toml, ...) and no recognizable source files were found.",
			Recommendation: "If this is a code repository, add the ecosystem's manifest so tools and contributors can identify it.",
		})}, nil
	}

	var out []diag.Diagnostic
	for _, l := range p.Languages {
		out = append(out, RuleLanguage.Diag(diag.Diagnostic{
			Title:       l.Name + " project detected",
			Description: fmt.Sprintf("%s detected from %s.", l.Name, l.Evidence),
			File:        evidenceFile(rc.Index, l),
		}))
	}
	for _, pm := range p.PackageManagers {
		d := diag.Diagnostic{Title: pm.Name + " detected", File: pm.Manifest}
		if pm.Lockfile != "" {
			d.Description = fmt.Sprintf("%s manages dependencies declared in %s; lockfile %s is present.", pm.Name, pm.Manifest, pm.Lockfile)
		} else {
			d.Description = fmt.Sprintf("%s manages dependencies declared in %s.", pm.Name, pm.Manifest)
		}
		out = append(out, RulePackageManager.Diag(d))

		want, expected := lockfileExpected[pm.Name]
		if !expected || pm.Lockfile != "" {
			continue
		}
		out = append(out, RuleLockfileMissing.Diag(diag.Diagnostic{
			Title:          fmt.Sprintf("%s has no %s", path.Base(pm.Manifest), want.file),
			Description:    fmt.Sprintf("%s is managed by %s but no lockfile was found next to it, so installs are not reproducible and CI may resolve different versions than developers.", pm.Manifest, pm.Name),
			File:           pm.Manifest,
			Recommendation: fmt.Sprintf("Run `%s` to generate %s and commit it.", want.command, want.file),
		}))
	}
	return out, nil
}

// evidenceFile returns the manifest path when the evidence is a file, and
// "" when it is a description such as "3 source files".
func evidenceFile(ix *repo.Index, l repo.Language) string {
	if ix.Has(l.Evidence) {
		return l.Evidence
	}
	return ""
}

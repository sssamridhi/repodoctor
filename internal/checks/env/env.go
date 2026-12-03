// Package env checks environment-file hygiene: .env files that git would
// not ignore, and missing .env.example templates.
package env

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RuleFileIgnored = check.Rule{
		ID: "env.file-ignored", Severity: diag.Info,
		Summary: ".env file present and ignored by git",
	}
	RuleFileNotIgnored = check.Rule{
		ID: "env.file-not-ignored", Severity: diag.Warn,
		Summary: ".env file is not ignored by git",
	}
	RuleFileTracked = check.Rule{
		ID: "env.file-tracked", Severity: diag.Error,
		Summary: ".env file is committed to git",
	}
	RuleExampleMissing = check.Rule{
		ID: "env.example-missing", Severity: diag.Warn,
		Summary: "No .env.example next to an .env file",
	}
)

// Check implements check.Check.
type Check struct{}

// New returns the env check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "env" }

// Description implements check.Check.
func (Check) Description() string {
	return "Checks that .env files are gitignored and documented by an .env.example"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleFileIgnored, RuleFileNotIgnored, RuleFileTracked, RuleExampleMissing}
}

// templateSuffixes mark .env files that are meant to be committed.
var templateSuffixes = []string{".example", ".sample", ".template", ".dist", ".defaults", ".schema"}

// IsEnvFile reports whether f is an environment file that may hold secrets:
// .env, .env.local, .env.production and so on, but not templates.
func IsEnvFile(f repo.File) bool {
	b := f.Base()
	if b != ".env" && !strings.HasPrefix(b, ".env.") {
		return false
	}
	return !IsTemplate(b)
}

// IsTemplate reports whether a base name is an .env template such as
// .env.example.
func IsTemplate(base string) bool {
	l := strings.ToLower(base)
	if !strings.HasPrefix(l, ".env") {
		return false
	}
	for _, s := range templateSuffixes {
		if strings.HasSuffix(l, s) {
			return true
		}
	}
	return false
}

// Run implements check.Check.
func (Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	envFiles := rc.Index.Match(IsEnvFile)
	if len(envFiles) == 0 {
		return nil, nil
	}
	var out []diag.Diagnostic
	for _, f := range envFiles {
		if rc.Tracked(f.Path) {
			out = append(out, RuleFileTracked.Diag(diag.Diagnostic{
				Title:          f.Base() + " is committed to git",
				Description:    fmt.Sprintf("%s is tracked by git, so every clone of the repository contains it, and it stays in history even after it is deleted.", f.Path),
				File:           f.Path,
				Recommendation: "Run `git rm --cached " + f.Path + "`, add it to .gitignore, and rotate every secret it contains. Rewriting history (git filter-repo) is the only way to remove it from past commits.",
			}))
			continue
		}
		if rc.Ignored(f.Path) {
			out = append(out, RuleFileIgnored.Diag(diag.Diagnostic{
				Title:       f.Base() + " is ignored by git",
				Description: fmt.Sprintf("%s exists and matches a .gitignore rule, so it will not be committed.", f.Path),
				File:        f.Path,
			}))
			continue
		}
		out = append(out, RuleFileNotIgnored.Diag(diag.Diagnostic{
			Title:          f.Base() + " is not ignored by git",
			Description:    fmt.Sprintf("%s exists but no .gitignore rule matches it. Environment files usually hold credentials, and once committed they stay in history.", f.Path),
			File:           f.Path,
			Recommendation: "Add `.env` and `.env.*` (keeping `!.env.example`) to .gitignore. If the file is already committed, remove it with `git rm --cached` and rotate every secret it contains.",
		}))
	}

	// One template per directory is enough; report against the first env
	// file in each directory that lacks one.
	seen := map[string]bool{}
	for _, f := range envFiles {
		dir := f.Dir()
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if hasTemplate(rc.Index, dir) {
			continue
		}
		out = append(out, RuleExampleMissing.Diag(diag.Diagnostic{
			Title:          "No .env.example next to " + f.Base(),
			Description:    fmt.Sprintf("%s is present but there is no committed template listing the variables it needs, so new contributors have to guess the configuration.", f.Path),
			File:           f.Path,
			Recommendation: "Commit an .env.example with every variable name and a placeholder or safe default value.",
		}))
	}
	return out, nil
}

func hasTemplate(ix *repo.Index, dir string) bool {
	return slices.ContainsFunc(ix.Files(), func(f repo.File) bool {
		return f.Dir() == dir && IsTemplate(f.Base())
	})
}

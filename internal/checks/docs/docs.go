// Package docs checks for the documentation every repository should carry
// at its root: a README that says something, and a license.
package docs

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RuleReadme = check.Rule{
		ID: "docs.readme", Severity: diag.Info,
		Summary: "README found",
	}
	RuleReadmeMissing = check.Rule{
		ID: "docs.readme-missing", Severity: diag.Warn,
		Summary: "No README at the repository root",
	}
	RuleReadmeShort = check.Rule{
		ID: "docs.readme-short", Severity: diag.Warn,
		Summary: "README has almost no content",
	}
	RuleLicense = check.Rule{
		ID: "docs.license", Severity: diag.Info,
		Summary: "License found",
	}
	RuleLicenseMissing = check.Rule{
		ID: "docs.license-missing", Severity: diag.Warn,
		Summary: "No license at the repository root",
	}
)

// MinReadmeWords is the threshold below which a README is considered a
// placeholder. A title plus one sentence is about this long.
const MinReadmeWords = 25

// Check implements check.Check.
type Check struct{}

// New returns the docs check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "docs" }

// Description implements check.Check.
func (Check) Description() string {
	return "Checks for a README with real content and a license at the repository root"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleReadme, RuleReadmeMissing, RuleReadmeShort, RuleLicense, RuleLicenseMissing}
}

// rootFile returns the first root-level file whose lower-cased name, with
// any extension removed, is one of stems.
func rootFile(ix *repo.Index, stems ...string) (repo.File, bool) {
	for _, f := range ix.Files() {
		if f.Depth() != 0 {
			continue
		}
		name := strings.ToLower(f.Base())
		stem, _, _ := strings.Cut(name, ".")
		for _, s := range stems {
			if stem == s {
				return f, true
			}
		}
	}
	return repo.File{}, false
}

// Run implements check.Check.
func (Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic

	if f, ok := rootFile(rc.Index, "readme"); ok {
		b, err := rc.Index.Read(f.Path)
		words := MinReadmeWords // treat unreadable (huge) READMEs as fine
		if err == nil {
			words = len(strings.FieldsFunc(string(b), func(r rune) bool {
				return unicode.IsSpace(r) || r == '#' || r == '=' || r == '-' || r == '*'
			}))
		}
		if words < MinReadmeWords {
			out = append(out, RuleReadmeShort.Diag(diag.Diagnostic{
				Title:          fmt.Sprintf("%s has only %d word%s", f.Base(), words, plural(words)),
				Description:    "The README is the first thing visitors and new contributors read. A near-empty one leaves them guessing what the project does and how to run it.",
				File:           f.Path,
				Recommendation: "Describe what the project does, how to install and run it, and how to run its tests.",
			}))
		} else {
			out = append(out, RuleReadme.Diag(diag.Diagnostic{
				Title:       "README found",
				Description: fmt.Sprintf("%s has %d words.", f.Path, words),
				File:        f.Path,
			}))
		}
	} else {
		out = append(out, RuleReadmeMissing.Diag(diag.Diagnostic{
			Title:          "README missing",
			Description:    "There is no README at the repository root, so nobody can tell what the project is for or how to use it without reading the code.",
			Recommendation: "Add a README.md describing the project, installation, usage and how to run the tests.",
		}))
	}

	if f, ok := rootFile(rc.Index, "license", "licence", "copying", "unlicense"); ok {
		out = append(out, RuleLicense.Diag(diag.Diagnostic{
			Title:       "License found",
			Description: fmt.Sprintf("%s states the terms under which the code may be used.", f.Path),
			File:        f.Path,
		}))
	} else {
		out = append(out, RuleLicenseMissing.Diag(diag.Diagnostic{
			Title:          "License missing",
			Description:    "Without a license, default copyright applies: others may not legally use, modify or redistribute the code, even if the repository is public.",
			Recommendation: "Add a LICENSE file. https://choosealicense.com explains the common options.",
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

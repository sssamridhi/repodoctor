// Package tests reports, for each detected language, which test framework
// is configured and how many test files exist, and warns when a language
// has no tests at all.
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RuleFramework = check.Rule{
		ID: "tests.framework", Severity: diag.Info,
		Summary: "Test framework configured",
	}
	RuleFiles = check.Rule{
		ID: "tests.files", Severity: diag.Info,
		Summary: "Test files found",
	}
	RuleMissing = check.Rule{
		ID: "tests.missing", Severity: diag.Warn,
		Summary: "No tests found for a detected language",
	}
	RuleNoTestScript = check.Rule{
		ID: "tests.no-test-script", Severity: diag.Warn,
		Summary: "package.json has no usable test script",
	}
)

// Check implements check.Check.
type Check struct{}

// New returns the tests check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "tests" }

// Description implements check.Check.
func (Check) Description() string {
	return "Detects test frameworks and test files for each language"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleFramework, RuleFiles, RuleMissing, RuleNoTestScript}
}

// ecosystem describes how one language family organizes its tests.
type ecosystem struct {
	name      string   // label used in titles: "Go", "Python", ...
	languages []string // profile languages that belong to it
	isTest    func(f repo.File) bool
	framework func(ix *repo.Index) (name, evidence string)
}

var ecosystems = []ecosystem{
	{
		name:      "Go",
		languages: []string{"Go"},
		isTest:    func(f repo.File) bool { return strings.HasSuffix(f.Path, "_test.go") },
		framework: func(*repo.Index) (string, string) { return "go test", "go.mod" },
	},
	{
		name:      "Python",
		languages: []string{"Python"},
		isTest: func(f repo.File) bool {
			b := f.Base()
			return f.Ext() == ".py" && (strings.HasPrefix(b, "test_") || strings.HasSuffix(b, "_test.py"))
		},
		framework: pythonFramework,
	},
	{
		name:      "JavaScript/TypeScript",
		languages: []string{"JavaScript", "TypeScript"},
		isTest: func(f repo.File) bool {
			b := strings.ToLower(f.Base())
			if strings.Contains(f.Path, "__tests__/") {
				return true
			}
			for _, part := range []string{".test.", ".spec."} {
				if strings.Contains(b, part) {
					return true
				}
			}
			return false
		},
		framework: jsFramework,
	},
	{
		name:      "Rust",
		languages: []string{"Rust"},
		isTest: func(f repo.File) bool {
			return f.Ext() == ".rs" && (strings.HasPrefix(f.Path, "tests/") || strings.Contains(f.Path, "/tests/"))
		},
		framework: func(*repo.Index) (string, string) { return "cargo test", "Cargo.toml" },
	},
	{
		name:      "JVM",
		languages: []string{"Java", "Kotlin", "Scala"},
		isTest: func(f repo.File) bool {
			return strings.Contains("/"+f.Path, "/src/test/") && (f.Ext() == ".java" || f.Ext() == ".kt" || f.Ext() == ".scala")
		},
		framework: jvmFramework,
	},
	{
		name:      "Ruby",
		languages: []string{"Ruby"},
		isTest: func(f repo.File) bool {
			return strings.HasSuffix(f.Path, "_spec.rb") || strings.HasSuffix(f.Path, "_test.rb")
		},
		framework: func(ix *repo.Index) (string, string) {
			if ix.Has(".rspec") || ix.Has("spec/spec_helper.rb") {
				return "RSpec", firstExisting(ix, ".rspec", "spec/spec_helper.rb")
			}
			return "", ""
		},
	},
	{
		name:      "PHP",
		languages: []string{"PHP"},
		isTest:    func(f repo.File) bool { return strings.HasSuffix(f.Path, "Test.php") },
		framework: func(ix *repo.Index) (string, string) {
			if p := firstExisting(ix, "phpunit.xml", "phpunit.xml.dist"); p != "" {
				return "PHPUnit", p
			}
			return "", ""
		},
	},
	{
		name:      ".NET",
		languages: []string{"C#", "F#"},
		isTest: func(f repo.File) bool {
			b := f.Base()
			return (f.Ext() == ".cs" || f.Ext() == ".fs") && (strings.HasSuffix(b, "Tests"+f.Ext()) || strings.HasSuffix(b, "Test"+f.Ext()))
		},
		framework: func(*repo.Index) (string, string) { return "", "" },
	},
}

// Run implements check.Check.
func (Check) Run(_ context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic
	for _, eco := range ecosystems {
		if !detected(rc.Profile, eco.languages) {
			continue
		}
		testFiles := rc.Index.Match(eco.isTest)
		fw, evidence := eco.framework(rc.Index)
		if fw != "" {
			out = append(out, RuleFramework.Diag(diag.Diagnostic{
				Title:       fw + " configured",
				Description: fmt.Sprintf("%s tests run with %s.", eco.name, fw),
				File:        evidence,
			}))
		}
		if len(testFiles) == 0 {
			out = append(out, RuleMissing.Diag(diag.Diagnostic{
				Title:          "No " + eco.name + " tests found",
				Description:    fmt.Sprintf("The repository contains %s code but no files that follow the ecosystem's test naming conventions.", eco.name),
				Recommendation: "Add tests for the most important behavior and run them in CI.",
			}))
			continue
		}
		out = append(out, RuleFiles.Diag(diag.Diagnostic{
			Title:       fmt.Sprintf("%d %s test file%s", len(testFiles), eco.name, plural(len(testFiles))),
			Description: fmt.Sprintf("Found %d test files, for example %s.", len(testFiles), testFiles[0].Path),
		}))
	}
	out = append(out, testScripts(rc.Index)...)
	return out, nil
}

// testScripts warns about package.json files whose "test" script is missing
// or is npm's placeholder that always fails.
func testScripts(ix *repo.Index) []diag.Diagnostic {
	var out []diag.Diagnostic
	for _, f := range ix.Base("package.json") {
		pj, ok := readPackageJSON(ix, f.Path)
		if !ok {
			continue
		}
		script := pj.Scripts["test"]
		if script != "" && !strings.Contains(script, "no test specified") {
			continue
		}
		title := "No test script in " + f.Path
		if script != "" {
			title = "Placeholder test script in " + f.Path
		}
		out = append(out, RuleNoTestScript.Diag(diag.Diagnostic{
			Title:          title,
			Description:    "`npm test` is the conventional entry point that contributors and CI run. Without a real test script it does nothing useful.",
			File:           f.Path,
			Recommendation: `Set "scripts": {"test": "..."} to the command that runs the test suite.`,
		}))
	}
	return out
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func readPackageJSON(ix *repo.Index, rel string) (packageJSON, bool) {
	var pj packageJSON
	b, err := ix.Read(rel)
	if err != nil || json.Unmarshal(b, &pj) != nil {
		return pj, false
	}
	return pj, true
}

func pythonFramework(ix *repo.Index) (string, string) {
	if p := firstExisting(ix, "pytest.ini", "conftest.py"); p != "" {
		return "pytest", p
	}
	for rel, needle := range map[string]string{
		"pyproject.toml": "[tool.pytest",
		"setup.cfg":      "[tool:pytest]",
		"tox.ini":        "[pytest]",
	} {
		if fileContains(ix, rel, needle) {
			return "pytest", rel
		}
	}
	for _, f := range ix.Match(func(f repo.File) bool {
		return f.Depth() == 0 && strings.HasPrefix(f.Base(), "requirements") && f.Ext() == ".txt"
	}) {
		if fileContains(ix, f.Path, "pytest") {
			return "pytest", f.Path
		}
	}
	if fileContains(ix, "pyproject.toml", "pytest") {
		return "pytest", "pyproject.toml"
	}
	return "", ""
}

// jsFrameworks are checked in order against root package.json dependencies.
var jsFrameworks = []struct{ dep, name string }{
	{"vitest", "Vitest"},
	{"jest", "Jest"},
	{"mocha", "Mocha"},
	{"ava", "AVA"},
	{"jasmine", "Jasmine"},
	{"@playwright/test", "Playwright"},
	{"cypress", "Cypress"},
}

func jsFramework(ix *repo.Index) (string, string) {
	pj, ok := readPackageJSON(ix, "package.json")
	if !ok {
		return "", ""
	}
	for _, fw := range jsFrameworks {
		if _, ok := pj.DevDependencies[fw.dep]; ok {
			return fw.name, "package.json"
		}
		if _, ok := pj.Dependencies[fw.dep]; ok {
			return fw.name, "package.json"
		}
	}
	if strings.Contains(pj.Scripts["test"], "node --test") {
		return "node:test", "package.json"
	}
	return "", ""
}

func jvmFramework(ix *repo.Index) (string, string) {
	for _, rel := range []string{"pom.xml", "build.gradle", "build.gradle.kts"} {
		if fileContains(ix, rel, "junit") {
			return "JUnit", rel
		}
	}
	return "", ""
}

func detected(p repo.Profile, langs []string) bool {
	for _, l := range langs {
		if p.HasLanguage(l) {
			return true
		}
	}
	return false
}

func firstExisting(ix *repo.Index, rels ...string) string {
	for _, r := range rels {
		if ix.Has(r) {
			return r
		}
	}
	return ""
}

func fileContains(ix *repo.Index, rel, needle string) bool {
	b, err := ix.Read(rel)
	return err == nil && bytes.Contains(bytes.ToLower(b), bytes.ToLower([]byte(needle)))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

package project_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/project"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func run(t *testing.T, files map[string]string) []diag.Diagnostic {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rc := &check.Context{Root: root, Index: ix, Profile: repo.Detect(ix)}
	ds, err := project.New().Run(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	diag.Sort(ds)
	return ds
}

func ids(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+"@"+d.Location())
	}
	return strings.Join(out, " ")
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(project.New()); err != nil {
		t.Fatal(err)
	}
}

func TestGoProject(t *testing.T) {
	ds := run(t, map[string]string{"go.mod": "module x", "go.sum": "", "main.go": "package main"})
	if got := ids(ds); got != "project.language@go.mod project.package-manager@go.mod" {
		t.Errorf("diagnostics = %q", got)
	}
	if ds[0].Title != "Go project detected" || ds[0].Severity != diag.Info {
		t.Errorf("language diagnostic = %+v", ds[0])
	}
	if !strings.Contains(ds[1].Description, "go.sum is present") {
		t.Errorf("package manager description = %q", ds[1].Description)
	}
}

func TestNpmWithoutLockfile(t *testing.T) {
	ds := run(t, map[string]string{"package.json": "{}"})
	if got := ids(ds); got != "project.language@package.json project.lockfile-missing@package.json project.package-manager@package.json" {
		t.Errorf("diagnostics = %q", got)
	}
	var missing diag.Diagnostic
	for _, d := range ds {
		if d.ID == "project.lockfile-missing" {
			missing = d
		}
	}
	if missing.Severity != diag.Warn || missing.Title != "package.json has no package-lock.json" || !strings.Contains(missing.Recommendation, "npm install") {
		t.Errorf("lockfile diagnostic = %+v", missing)
	}
}

func TestPnpmWithLockfile(t *testing.T) {
	ds := run(t, map[string]string{"package.json": "{}", "pnpm-lock.yaml": ""})
	for _, d := range ds {
		if d.ID == "project.lockfile-missing" {
			t.Errorf("unexpected lockfile warning: %+v", d)
		}
	}
}

func TestPoetryWithoutLockfile(t *testing.T) {
	ds := run(t, map[string]string{"pyproject.toml": "[tool.poetry]\n"})
	found := false
	for _, d := range ds {
		if d.ID == "project.lockfile-missing" && strings.Contains(d.Recommendation, "poetry lock") {
			found = true
		}
	}
	if !found {
		t.Errorf("expected poetry lockfile warning, got %q", ids(ds))
	}
}

func TestPipHasNoLockfileExpectation(t *testing.T) {
	ds := run(t, map[string]string{"requirements.txt": "flask"})
	if got := ids(ds); got != "project.language@requirements.txt project.package-manager@requirements.txt" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestExtensionOnlyLanguageHasNoFile(t *testing.T) {
	ds := run(t, map[string]string{"a.py": "", "b.py": "", "c.py": ""})
	if len(ds) != 1 || ds[0].File != "" || !strings.Contains(ds[0].Description, "3 source files") {
		t.Errorf("diagnostics = %+v", ds)
	}
}

func TestUnknownProject(t *testing.T) {
	ds := run(t, map[string]string{"README.md": "# hi"})
	if len(ds) != 1 || ds[0].ID != "project.unknown" || ds[0].Severity != diag.Warn {
		t.Errorf("diagnostics = %+v", ds)
	}
}

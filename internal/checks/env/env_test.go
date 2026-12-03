package env_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/env"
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
	ds, err := env.New().Run(context.Background(), rc)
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
	if _, err := check.NewRegistry(env.New()); err != nil {
		t.Fatal(err)
	}
}

func TestNoEnvFiles(t *testing.T) {
	ds := run(t, map[string]string{"go.mod": "module x", ".env.example": "X=\n"})
	if len(ds) != 0 {
		t.Errorf("expected nothing, got %q", ids(ds))
	}
}

func TestIgnoredWithExample(t *testing.T) {
	ds := run(t, map[string]string{
		".env":         "SECRET=1\n",
		".env.example": "SECRET=\n",
		".gitignore":   "node_modules/\n.env\n",
	})
	if got := ids(ds); got != "env.file-ignored@.env" {
		t.Errorf("diagnostics = %q", got)
	}
	if ds[0].Severity != diag.Info {
		t.Errorf("severity = %v", ds[0].Severity)
	}
}

func TestNotIgnoredNoExample(t *testing.T) {
	ds := run(t, map[string]string{".env": "SECRET=1\n"})
	if got := ids(ds); got != "env.example-missing@.env env.file-not-ignored@.env" {
		t.Errorf("diagnostics = %q", got)
	}
	for _, d := range ds {
		if d.Severity != diag.Warn || d.Recommendation == "" {
			t.Errorf("diagnostic should be a WARN with a recommendation: %+v", d)
		}
	}
}

func TestNegatedTemplateStillIgnoresEnv(t *testing.T) {
	ds := run(t, map[string]string{
		".env":         "A=1\n",
		".env.example": "A=\n",
		".gitignore":   ".env*\n!.env.example\n",
	})
	if got := ids(ds); got != "env.file-ignored@.env" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestNestedGitignore(t *testing.T) {
	ds := run(t, map[string]string{
		"app/.env":           "A=1\n",
		"app/.env.sample":    "A=\n",
		"app/.gitignore":     ".env\n",
		"other/.env":         "B=1\n",
		"other/.env.example": "B=\n",
	})
	if got := ids(ds); got != "env.file-ignored@app/.env env.file-not-ignored@other/.env" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestVariantsAndOneExampleWarningPerDirectory(t *testing.T) {
	ds := run(t, map[string]string{
		".env":                  "A=1\n",
		".env.local":            "A=2\n",
		".env.production.local": "A=3\n",
		".gitignore":            "/.env\n",
	})
	want := "env.example-missing@.env env.file-ignored@.env env.file-not-ignored@.env.local env.file-not-ignored@.env.production.local"
	if got := ids(ds); got != want {
		t.Errorf("diagnostics:\n got %s\nwant %s", got, want)
	}
}

func TestIsEnvFileAndIsTemplate(t *testing.T) {
	envFiles := map[string]bool{
		".env":                  true,
		".env.local":            true,
		".env.production":       true,
		"config/.env":           true,
		".env.example":          false,
		".env.sample":           false,
		".env.template":         false,
		".env.dist":             false,
		".envrc":                false,
		"env.example":           false,
		"environment.yml":       false,
		".env.production.local": true,
	}
	for name, want := range envFiles {
		if got := env.IsEnvFile(repo.File{Path: name}); got != want {
			t.Errorf("IsEnvFile(%q) = %v, want %v", name, got, want)
		}
	}
	if !env.IsTemplate(".ENV.EXAMPLE") || env.IsTemplate("readme.example") {
		t.Error("IsTemplate should be case-insensitive and require the .env prefix")
	}
}

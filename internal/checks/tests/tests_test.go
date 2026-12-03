package tests_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/tests"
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
	ds, err := tests.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func titles(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+":"+d.Title)
	}
	return strings.Join(out, " | ")
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(tests.New()); err != nil {
		t.Fatal(err)
	}
}

func TestGo(t *testing.T) {
	got := titles(run(t, map[string]string{"go.mod": "module x", "a.go": "", "a_test.go": "", "b/b_test.go": ""}))
	if got != "tests.framework:go test configured | tests.files:2 Go test files" {
		t.Errorf("got %q", got)
	}
	got = titles(run(t, map[string]string{"go.mod": "module x", "a.go": ""}))
	if got != "tests.framework:go test configured | tests.missing:No Go tests found" {
		t.Errorf("got %q", got)
	}
}

func TestPython(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"pytest.ini", map[string]string{"requirements.txt": "flask", "pytest.ini": "", "tests/test_app.py": ""}, "tests.framework:pytest configured | tests.files:1 Python test file"},
		{"pyproject table", map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n", "app_test.py": ""}, "tests.framework:pytest configured | tests.files:1 Python test file"},
		{"requirements", map[string]string{"requirements-dev.txt": "pytest==8.0\n", "setup.py": "", "test_x.py": ""}, "tests.framework:pytest configured | tests.files:1 Python test file"},
		{"no tests", map[string]string{"requirements.txt": "flask", "app.py": ""}, "tests.missing:No Python tests found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := titles(run(t, tc.files)); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJavaScript(t *testing.T) {
	got := titles(run(t, map[string]string{
		"package.json":          `{"scripts":{"test":"vitest run"},"devDependencies":{"vitest":"^2.0.0"}}`,
		"src/app.test.ts":       "",
		"src/__tests__/x.js":    "",
		"src/component.spec.js": "",
	}))
	if got != "tests.framework:Vitest configured | tests.files:3 JavaScript/TypeScript test files" {
		t.Errorf("got %q", got)
	}
	got = titles(run(t, map[string]string{
		"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`,
		"index.js":     "",
	}))
	if got != "tests.missing:No JavaScript/TypeScript tests found | tests.no-test-script:Placeholder test script in package.json" {
		t.Errorf("got %q", got)
	}
	got = titles(run(t, map[string]string{"package.json": `{"name":"x"}`, "a.test.js": ""}))
	if !strings.Contains(got, "tests.no-test-script:No test script in package.json") {
		t.Errorf("got %q", got)
	}
}

func TestJVMAndRust(t *testing.T) {
	got := titles(run(t, map[string]string{
		"pom.xml":                    "<dependency><artifactId>junit-jupiter</artifactId></dependency>",
		"src/main/java/App.java":     "",
		"src/test/java/AppTest.java": "",
	}))
	if got != "tests.framework:JUnit configured | tests.files:1 JVM test file" {
		t.Errorf("got %q", got)
	}
	got = titles(run(t, map[string]string{"Cargo.toml": "", "src/main.rs": "", "tests/it.rs": ""}))
	if got != "tests.framework:cargo test configured | tests.files:1 Rust test file" {
		t.Errorf("got %q", got)
	}
}

func TestUnknownLanguageProducesNothing(t *testing.T) {
	if ds := run(t, map[string]string{"README.md": "# x"}); len(ds) != 0 {
		t.Errorf("got %q", titles(ds))
	}
}

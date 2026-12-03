package repo_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func detect(t *testing.T, files map[string]string) repo.Profile {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return repo.Detect(ix)
}

func names(p repo.Profile) (langs, pms []string) {
	for _, l := range p.Languages {
		langs = append(langs, l.Name)
	}
	for _, m := range p.PackageManagers {
		pms = append(pms, m.Name)
	}
	return langs, pms
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		langs []string
		pms   []string
	}{
		{"go", map[string]string{"go.mod": "module x", "go.sum": "", "main.go": ""}, []string{"Go"}, []string{"go modules"}},
		{"node pnpm lockfile", map[string]string{"package.json": "{}", "pnpm-lock.yaml": ""}, []string{"JavaScript"}, []string{"pnpm"}},
		{"node packageManager field", map[string]string{"package.json": `{"packageManager":"yarn@4.1.0"}`}, []string{"JavaScript"}, []string{"yarn"}},
		{"node no lockfile", map[string]string{"package.json": "{}"}, []string{"JavaScript"}, []string{"npm"}},
		{"typescript", map[string]string{"package.json": "{}", "tsconfig.json": "{}"}, []string{"JavaScript", "TypeScript"}, []string{"npm"}},
		{"python poetry", map[string]string{"pyproject.toml": "[tool.poetry]\nname = 'x'", "poetry.lock": ""}, []string{"Python"}, []string{"poetry"}},
		{"python uv via lockfile", map[string]string{"pyproject.toml": "[project]", "uv.lock": ""}, []string{"Python"}, []string{"uv"}},
		{"python requirements", map[string]string{"requirements.txt": "flask"}, []string{"Python"}, []string{"pip"}},
		{"rust", map[string]string{"Cargo.toml": "", "Cargo.lock": "", "src/main.rs": ""}, []string{"Rust"}, []string{"cargo"}},
		{"csharp by extension", map[string]string{"App/App.csproj": "<Project/>"}, []string{"C#"}, []string{"nuget"}},
		{"java maven and gradle dedupes language", map[string]string{"pom.xml": "", "build.gradle": ""}, []string{"Java"}, []string{"gradle", "maven"}},
		{"extension only above threshold", map[string]string{"a.py": "", "b.py": "", "c.py": ""}, []string{"Python"}, nil},
		{"extension only single file allowed when nothing else", map[string]string{"run.sh": ""}, []string{"Shell"}, nil},
		{"extension below threshold with manifest", map[string]string{"go.mod": "", "a.py": "", "b.py": ""}, []string{"Go"}, []string{"go modules"}},
		{"monorepo shallowest first", map[string]string{"services/api/package.json": "{}", "package.json": "{}", "go.mod": ""}, []string{"Go", "JavaScript"}, []string{"go modules", "npm", "npm"}},
		{"empty", map[string]string{}, nil, nil},
		{"docs only", map[string]string{"README.md": "# hi"}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := detect(t, tc.files)
			langs, pms := names(p)
			if strings.Join(langs, ",") != strings.Join(tc.langs, ",") {
				t.Errorf("languages = %v, want %v", langs, tc.langs)
			}
			if strings.Join(pms, ",") != strings.Join(tc.pms, ",") {
				t.Errorf("package managers = %v, want %v", pms, tc.pms)
			}
		})
	}
}

func TestDetectDetails(t *testing.T) {
	p := detect(t, map[string]string{
		"go.mod":  "module x",
		"go.sum":  "",
		"main.go": "",
		"util.go": "",
	})
	if len(p.Languages) != 1 || p.Languages[0].Evidence != "go.mod" || p.Languages[0].Files != 2 {
		t.Errorf("Go language = %+v", p.Languages)
	}
	if len(p.PackageManagers) != 1 || p.PackageManagers[0].Lockfile != "go.sum" || p.PackageManagers[0].Manifest != "go.mod" {
		t.Errorf("package manager = %+v", p.PackageManagers)
	}
	if strings.Join(p.Manifests, ",") != "go.mod" {
		t.Errorf("manifests = %v", p.Manifests)
	}
	if !p.HasLanguage("go") || p.HasLanguage("Rust") || !p.HasPackageManager("GO MODULES") {
		t.Error("Has* helpers should be case-insensitive")
	}
	if got := p.Summary(); got != "Go (go.mod) · go modules" {
		t.Errorf("Summary = %q", got)
	}
	if got := (repo.Profile{}).Summary(); got != "unknown project type" {
		t.Errorf("empty Summary = %q", got)
	}
}

func TestDetectMonorepoLockfiles(t *testing.T) {
	p := detect(t, map[string]string{
		"package.json":           "{}",
		"pnpm-lock.yaml":         "",
		"apps/web/package.json":  "{}",
		"apps/web/tsconfig.json": "{}",
	})
	if len(p.PackageManagers) != 2 {
		t.Fatalf("package managers = %+v", p.PackageManagers)
	}
	if p.PackageManagers[0].Manifest != "package.json" || p.PackageManagers[0].Lockfile != "pnpm-lock.yaml" {
		t.Errorf("root package manager = %+v", p.PackageManagers[0])
	}
	if p.PackageManagers[1].Manifest != "apps/web/package.json" || p.PackageManagers[1].Lockfile != "" {
		t.Errorf("nested package manager = %+v", p.PackageManagers[1])
	}
	if p.Languages[1].Name != "TypeScript" || p.Languages[1].Evidence != "apps/web/tsconfig.json" {
		t.Errorf("languages = %+v", p.Languages)
	}
}

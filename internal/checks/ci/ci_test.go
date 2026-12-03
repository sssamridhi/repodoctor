package ci_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/ci"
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
	ds, err := ci.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	diag.Sort(ds)
	return ds
}

func locs(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+"@"+d.Location())
	}
	return strings.Join(out, " ")
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(ci.New()); err != nil {
		t.Fatal(err)
	}
}

func TestMissing(t *testing.T) {
	ds := run(t, map[string]string{"main.go": "package main"})
	if got := locs(ds); got != "ci.missing@" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestOtherProviders(t *testing.T) {
	ds := run(t, map[string]string{".gitlab-ci.yml": "test:\n  script: make test\n", "Jenkinsfile": "pipeline {}"})
	if got := locs(ds); got != "ci.present@.gitlab-ci.yml ci.present@Jenkinsfile" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestCleanWorkflow(t *testing.T) {
	ds := run(t, map[string]string{".github/workflows/ci.yml": `name: CI
on: [push]
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@0aaccfd150d50ccaeb58ebd88d36e91967a5f35b # v5.4.0
      - uses: ./.github/actions/local
      - uses: docker://alpine:3.20
      - run: go test ./...  # uses: not-an-action@main
`})
	if got := locs(ds); got != "ci.present@.github/workflows/ci.yml" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestBadWorkflow(t *testing.T) {
	ds := run(t, map[string]string{
		".github/workflows/build.yaml": `on: pull_request_target
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha }}
      - uses: "some-org/deploy-action@main"
      - uses: other/action
      - name: lint
        uses: third/party@master
`,
		".github/workflows/release.yml": "on: push\npermissions: {}\njobs: {}\n",
	})
	want := strings.Join([]string{
		"ci.present@",
		"ci.permissions-missing@.github/workflows/build.yaml",
		"ci.pull-request-target@.github/workflows/build.yaml:8",
		"ci.unpinned-action@.github/workflows/build.yaml:9",
		"ci.unpinned-action@.github/workflows/build.yaml:10",
		"ci.unpinned-action@.github/workflows/build.yaml:12",
	}, " ")
	if got := locs(ds); got != want {
		t.Errorf("diagnostics:\n got %s\nwant %s", got, want)
	}
	if ds[0].Title != "GitHub Actions configured (2 workflows)" {
		t.Errorf("present title = %q", ds[0].Title)
	}
	for _, d := range ds {
		if d.Line == 9 && d.Title != "some-org/deploy-action is pinned to branch main" {
			t.Errorf("unpinned title = %q", d.Title)
		}
		if d.Line == 10 && d.Title != "other/action is not pinned to a version" {
			t.Errorf("unpinned title = %q", d.Title)
		}
	}
}

func TestIsWorkflow(t *testing.T) {
	cases := map[string]bool{
		".github/workflows/ci.yml":      true,
		".github/workflows/ci.yaml":     true,
		".github/workflows/sub/x.yml":   false,
		".github/dependabot.yml":        false,
		"docs/.github/workflows/ci.yml": false,
	}
	for p, want := range cases {
		if got := ci.IsWorkflow(repo.File{Path: p}); got != want {
			t.Errorf("IsWorkflow(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestDependencyUpdates(t *testing.T) {
	workflow := "permissions:\n  contents: read\njobs: {}\n"
	ds := run(t, map[string]string{".github/workflows/ci.yml": workflow, "go.mod": "module x\n"})
	if got := locs(ds); got != "ci.dependency-updates-missing@ ci.present@.github/workflows/ci.yml" {
		t.Errorf("without a bot: %q", got)
	}
	for _, bot := range []string{".github/dependabot.yml", "renovate.json", ".github/renovate.json5"} {
		ds := run(t, map[string]string{".github/workflows/ci.yml": workflow, "go.mod": "module x\n", bot: "{}"})
		if got := locs(ds); got != "ci.present@.github/workflows/ci.yml" {
			t.Errorf("with %s: %q", bot, got)
		}
	}
	// Projects outside GitHub Actions are not told to use Dependabot.
	ds = run(t, map[string]string{".gitlab-ci.yml": "x: 1\n", "go.mod": "module x\n"})
	if got := locs(ds); got != "ci.present@.gitlab-ci.yml" {
		t.Errorf("gitlab: %q", got)
	}
}

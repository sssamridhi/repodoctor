package docs_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/docs"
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
	ds, err := docs.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func ids(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+"@"+d.Location())
	}
	return strings.Join(out, " ")
}

var longReadme = "# Project\n\n" + strings.Repeat("This sentence explains the project in plain words. ", 5)

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(docs.New()); err != nil {
		t.Fatal(err)
	}
}

func TestDocs(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"complete", map[string]string{"README.md": longReadme, "LICENSE": "MIT"}, "docs.readme@README.md docs.license@LICENSE"},
		{"missing both", map[string]string{"main.go": ""}, "docs.readme-missing@ docs.license-missing@"},
		{"short readme", map[string]string{"README.md": "# Title\n\nTODO", "LICENSE.txt": "MIT"}, "docs.readme-short@README.md docs.license@LICENSE.txt"},
		{"variant names", map[string]string{"readme.rst": longReadme, "COPYING": "GPL"}, "docs.readme@readme.rst docs.license@COPYING"},
		{"nested files do not count", map[string]string{"docs/README.md": longReadme, "vendor2/LICENSE": "MIT"}, "docs.readme-missing@ docs.license-missing@"},
		{"british spelling", map[string]string{"README": longReadme, "LICENCE.md": "MIT"}, "docs.readme@README docs.license@LICENCE.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ids(run(t, tc.files)); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestShortReadmeTitleCountsWords(t *testing.T) {
	ds := run(t, map[string]string{"README.md": "# My Tool\n\n---\n\nComing soon."})
	if ds[0].Title != "README.md has only 4 words" {
		t.Errorf("title = %q", ds[0].Title)
	}
}

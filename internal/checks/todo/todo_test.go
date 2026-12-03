package todo_test

import (
	"context"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/todo"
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
	ds, err := todo.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func TestCounts(t *testing.T) {
	ds := run(t, map[string]string{
		"a.go":       "// TODO: one\n// TODO(sam): two\n// FIXME: three\n",
		"b.py":       "# HACK: four\nx = 'TODO list'  # not a marker\n",
		"c.md":       "TODO: prose is not counted\n",
		".gitignore": "gen/\n",
		"gen/x.go":   "// TODO: generated and ignored\n",
		"Makefile":   "# TODO: build file\n",
	})
	if len(ds) != 1 {
		t.Fatalf("diagnostics = %+v", ds)
	}
	d := ds[0]
	if d.ID != "todo.summary" || d.Severity != diag.Info {
		t.Errorf("diagnostic = %+v", d)
	}
	if d.Title != "5 TODO/FIXME/HACK markers in 3 files" {
		t.Errorf("title = %q", d.Title)
	}
	if d.Description != "3 TODO, 1 FIXME, 1 HACK. Most markers: a.go (3), Makefile (1), b.py (1)." {
		t.Errorf("description = %q", d.Description)
	}
	if _, err := check.NewRegistry(todo.New()); err != nil {
		t.Fatal(err)
	}
}

func TestSingular(t *testing.T) {
	ds := run(t, map[string]string{"a.go": "// TODO: only one\n"})
	if ds[0].Title != "1 TODO/FIXME/HACK marker in 1 file" {
		t.Errorf("title = %q", ds[0].Title)
	}
}

func TestNone(t *testing.T) {
	ds := run(t, map[string]string{"a.go": "package a\n"})
	if len(ds) != 1 || ds[0].Title != "No TODO/FIXME/HACK markers" {
		t.Errorf("diagnostics = %+v", ds)
	}
}

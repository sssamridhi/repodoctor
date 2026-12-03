package repo_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func paths(files []repo.File) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func TestBuild(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":                    "module x\n",
		"main.go":                   "package main\n",
		".git/HEAD":                 "ref: refs/heads/main\n",
		"node_modules/pkg/index.js": "x",
		"sub/dir/README.md":         "hi",
		"sub/Dockerfile":            "FROM scratch",
	})
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"go.mod", "main.go", "sub/Dockerfile", "sub/dir/README.md"}
	if got := paths(ix.Files()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Files() = %v, want %v", got, want)
	}
	if ix.Len() != 4 {
		t.Errorf("Len() = %d", ix.Len())
	}
	st := ix.Stats()
	if st.Files != 4 || st.SkippedDirs != 2 || st.Directories != 2 {
		t.Errorf("Stats = %+v", st)
	}
	if st.TotalBytes != int64(len("module x\n")+len("package main\n")+len("hi")+len("FROM scratch")) {
		t.Errorf("TotalBytes = %d", st.TotalBytes)
	}
	if !filepath.IsAbs(ix.Root()) {
		t.Errorf("Root() = %q is not absolute", ix.Root())
	}

	if f, ok := ix.Get("sub/Dockerfile"); !ok || f.Size != int64(len("FROM scratch")) {
		t.Errorf("Get(sub/Dockerfile) = %+v, %v", f, ok)
	}
	if ix.Has("node_modules/pkg/index.js") {
		t.Error("node_modules should have been skipped")
	}
	if got := paths(ix.Base("README.md")); strings.Join(got, ",") != "sub/dir/README.md" {
		t.Errorf("Base(README.md) = %v", got)
	}
	if got := paths(ix.BaseFold("dockerfile")); strings.Join(got, ",") != "sub/Dockerfile" {
		t.Errorf("BaseFold(dockerfile) = %v", got)
	}
	if got := paths(ix.Ext(".go")); strings.Join(got, ",") != "main.go" {
		t.Errorf("Ext(.go) = %v", got)
	}
	if got := ix.Abs("sub/Dockerfile"); got != filepath.Join(ix.Root(), "sub", "Dockerfile") {
		t.Errorf("Abs = %q", got)
	}

	b, err := ix.Read("go.mod")
	if err != nil || string(b) != "module x\n" {
		t.Errorf("Read(go.mod) = %q, %v", b, err)
	}
	if _, err := ix.Read("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read(missing) err = %v, want ErrNotExist", err)
	}
	f, err := ix.Open("main.go")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := ix.Open("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open(missing) err = %v", err)
	}
}

func TestBuildErrors(t *testing.T) {
	if _, err := repo.Build(context.Background(), filepath.Join(t.TempDir(), "nope"), repo.Options{}); err == nil {
		t.Error("missing directory should fail")
	}
	root := testutil.WriteTree(t, map[string]string{"file.txt": "x"})
	if _, err := repo.Build(context.Background(), filepath.Join(root, "file.txt"), repo.Options{}); err == nil {
		t.Error("a file is not a directory and should fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repo.Build(ctx, root, repo.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: err = %v", err)
	}
}

func TestReadCap(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"big.bin": strings.Repeat("x", 10), "small.txt": "ok"})
	ix, err := repo.Build(context.Background(), root, repo.Options{MaxReadSize: 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Read("big.bin"); !errors.Is(err, repo.ErrTooLarge) {
		t.Errorf("Read(big.bin) err = %v, want ErrTooLarge", err)
	}
	if b, err := ix.Read("small.txt"); err != nil || string(b) != "ok" {
		t.Errorf("Read(small.txt) = %q, %v", b, err)
	}
}

func TestSkipDirsOverride(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"node_modules/a.js": "",
		"sub/b.txt":         "",
	})
	ix, err := repo.Build(context.Background(), root, repo.Options{SkipDirs: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !ix.Has("node_modules/a.js") {
		t.Error("an empty skip list should skip nothing")
	}
	ix, err = repo.Build(context.Background(), root, repo.Options{SkipDirs: []string{"sub"}})
	if err != nil {
		t.Fatal(err)
	}
	if ix.Has("sub/b.txt") || !ix.Has("node_modules/a.js") {
		t.Errorf("custom skip list not honored: %v", paths(ix.Files()))
	}
}

func TestFileHelpers(t *testing.T) {
	f := repo.File{Path: "a/b/C.Go"}
	if f.Base() != "C.Go" || f.Ext() != ".go" || f.Dir() != "a/b" || f.Depth() != 2 {
		t.Errorf("helpers: base=%q ext=%q dir=%q depth=%d", f.Base(), f.Ext(), f.Dir(), f.Depth())
	}
	r := repo.File{Path: "x"}
	if r.Dir() != "." || r.Depth() != 0 || r.Ext() != "" {
		t.Errorf("root helpers: dir=%q depth=%d ext=%q", r.Dir(), r.Depth(), r.Ext())
	}
	if got := repo.Sibling(f, "x.txt"); got != "a/b/x.txt" {
		t.Errorf("Sibling = %q", got)
	}
	if got := repo.Sibling(r, "x.txt"); got != "x.txt" {
		t.Errorf("Sibling(root) = %q", got)
	}
}

// makeTree writes dirs*perDir small files for benchmarks.
func makeTree(tb testing.TB, dirs, perDir int) string {
	tb.Helper()
	root := tb.TempDir()
	for d := 0; d < dirs; d++ {
		dir := filepath.Join(root, fmt.Sprintf("pkg%03d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		for i := 0; i < perDir; i++ {
			name := filepath.Join(dir, fmt.Sprintf("file%03d.go", i))
			if err := os.WriteFile(name, []byte("package x\n"), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return root
}

func BenchmarkBuild(b *testing.B) {
	root := makeTree(b, 50, 40) // 2,000 files
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := repo.Build(ctx, root, repo.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDetect(b *testing.B) {
	root := makeTree(b, 20, 50)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		repo.Detect(ix)
	}
}

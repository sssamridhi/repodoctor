package content_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/content"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func index(t testing.TB, root string, opts repo.Options) *repo.Index {
	t.Helper()
	ix, err := repo.Build(context.Background(), root, opts)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestScanOrderAndSkips(t *testing.T) {
	files := map[string]string{
		"bin.dat": "abc\x00def",
		"big.txt": strings.Repeat("x", 100),
	}
	for i := 0; i < 30; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("line one\nfile %d\n", i)
	}
	root := testutil.WriteTree(t, files)
	ix := index(t, root, repo.Options{MaxReadSize: 50})

	var visited []string
	got, err := content.Scan(context.Background(), ix, ix.Files(), content.Options{Workers: 4}, func(f repo.File, data []byte) []diag.Diagnostic {
		return []diag.Diagnostic{{ID: "x.y", File: f.Path}}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range got {
		visited = append(visited, d.File)
	}
	if len(visited) != 30 || visited[0] != "f00.txt" || visited[29] != "f29.txt" {
		t.Errorf("visited %d files in order %v", len(visited), visited)
	}
	for _, v := range visited {
		if v == "bin.dat" || v == "big.txt" {
			t.Errorf("%s should have been skipped", v)
		}
	}
}

func TestScanReadErrorIsReported(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"a.txt": "a", "b.txt": "b"})
	ix := index(t, root, repo.Options{})
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := content.Scan(context.Background(), ix, ix.Files(), content.Options{}, func(f repo.File, _ []byte) []diag.Diagnostic {
		return []diag.Diagnostic{{File: f.Path}}
	})
	if err == nil {
		t.Error("expected an error for the deleted file")
	}
	if len(got) != 1 || got[0].File != "b.txt" {
		t.Errorf("remaining files should still be scanned: %+v", got)
	}
}

func TestScanCancelled(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"a.txt": "a"})
	ix := index(t, root, repo.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := content.Scan(ctx, ix, ix.Files(), content.Options{}, func(repo.File, []byte) []diag.Diagnostic { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestScanEmpty(t *testing.T) {
	ix := index(t, t.TempDir(), repo.Options{})
	got, err := content.Scan(context.Background(), ix, nil, content.Options{}, func(repo.File, []byte) []diag.Diagnostic { return nil })
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestIsBinary(t *testing.T) {
	if content.IsBinary([]byte("hello\nworld")) || !content.IsBinary([]byte("a\x00b")) || content.IsBinary(nil) {
		t.Error("IsBinary misclassified")
	}
	late := append([]byte(strings.Repeat("a", 9000)), 0)
	if content.IsBinary(late) {
		t.Error("a NUL past the sniff window should not count")
	}
}

func TestLines(t *testing.T) {
	var got []string
	content.Lines([]byte("a\r\nb\n\nc"), func(n int, line []byte) bool {
		got = append(got, fmt.Sprintf("%d:%s", n, line))
		return true
	})
	if strings.Join(got, ",") != "1:a,2:b,3:,4:c" {
		t.Errorf("Lines = %v", got)
	}
	count := 0
	content.Lines([]byte("a\nb\nc\n"), func(int, []byte) bool { count++; return count < 2 })
	if count != 2 {
		t.Errorf("early stop: count = %d", count)
	}
}

func BenchmarkScan(b *testing.B) {
	root := b.TempDir()
	body := strings.Repeat("func example() { return nil } // a typical line of code\n", 200)
	for i := 0; i < 500; i++ {
		p := filepath.Join(root, fmt.Sprintf("d%02d", i%20), fmt.Sprintf("f%03d.go", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	ix := index(b, root, repo.Options{})
	visit := func(f repo.File, data []byte) []diag.Diagnostic {
		n := 0
		content.Lines(data, func(int, []byte) bool { n++; return true })
		return nil
	}
	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := content.Scan(context.Background(), ix, ix.Files(), content.Options{Workers: workers}, visit); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

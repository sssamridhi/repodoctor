package largefiles_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/largefiles"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

// sparse creates a file of the given size without writing its contents.
func sparse(t *testing.T, root, rel string, size int64) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func TestLargeFiles(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{".gitignore": "*.iso\n", "small.txt": "x"})
	sparse(t, root, "data/model.bin", largefiles.WarnBytes+1)
	sparse(t, root, "video.mp4", largefiles.ErrorBytes)
	sparse(t, root, "image.iso", largefiles.ErrorBytes*2)
	sparse(t, root, "almost.bin", largefiles.WarnBytes-1)

	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := largefiles.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range ds {
		got = append(got, d.ID+"@"+d.File+"="+d.Title)
	}
	want := []string{
		"largefiles.large@data/model.bin=model.bin is 5.0 MiB",
		"largefiles.huge@video.mp4=video.mp4 is 50.0 MiB",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
	if ds[1].Severity != diag.Error {
		t.Errorf("huge file severity = %v", ds[1].Severity)
	}
	if _, err := check.NewRegistry(largefiles.New()); err != nil {
		t.Fatal(err)
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[int64]string{
		0:             "0 B",
		1023:          "1023 B",
		1024:          "1.0 KiB",
		1536:          "1.5 KiB",
		5 << 20:       "5.0 MiB",
		3 << 30:       "3.0 GiB",
		(1 << 40) * 2: "2.0 TiB",
	}
	for n, want := range cases {
		if got := largefiles.HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

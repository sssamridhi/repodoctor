package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// tarball builds a gzipped tar from name → content. Names ending in "/"
// become directories.
func tarball(t testing.TB, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		h := &tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(files[name]))}
		if strings.HasSuffix(name, "/") {
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o755, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(files[name])); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// listFiles returns every regular file under dir, slash-separated.
func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestExtract(t *testing.T) {
	data := tarball(t, map[string]string{
		"acme-widget-abc/":               "",
		"acme-widget-abc/README.md":      "# Widget\n",
		"acme-widget-abc/cmd/":           "",
		"acme-widget-abc/cmd/main.go":    "package main\n",
		"acme-widget-abc/deep/a/b/c.txt": "c",
		"pax_global_header":              "ignored",
	})
	dest := t.TempDir()
	if err := Extract(bytes.NewReader(data), dest, Limits{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"README.md", "cmd/main.go", "deep/a/b/c.txt"}
	if got := listFiles(t, dest); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("files = %v, want %v", got, want)
	}
	b, err := os.ReadFile(filepath.Join(dest, "cmd", "main.go"))
	if err != nil || string(b) != "package main\n" {
		t.Errorf("main.go = %q, %v", b, err)
	}
}

func TestExtractTraversal(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	data := tarball(t, map[string]string{
		"repo/../../escape.txt":    "x",
		"repo/../sibling/evil.txt": "x",
		"/abs/evil2.txt":           "x",
		"repo/ok.txt":              "ok",
		`repo\..\..\win.txt`:       "x",
	})
	if err := Extract(bytes.NewReader(data), dest, Limits{}); err != nil {
		t.Fatal(err)
	}
	// Nothing may appear next to dest.
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "dest" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("files escaped the destination: %v", names)
	}
	if _, err := os.Stat(filepath.Join(dest, "ok.txt")); err != nil {
		t.Errorf("ok.txt missing: %v", err)
	}
}

func TestExtractSkipsLinks(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range []*tar.Header{
		{Name: "repo/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "repo/hard", Typeflag: tar.TypeLink, Linkname: "repo/file"},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()

	dest := t.TempDir()
	if err := Extract(&buf, dest, Limits{}); err != nil {
		t.Fatal(err)
	}
	if got := listFiles(t, dest); len(got) != 0 {
		t.Errorf("links were extracted: %v", got)
	}
}

func TestExtractLimits(t *testing.T) {
	data := tarball(t, map[string]string{
		"repo/a.txt": strings.Repeat("a", 600),
		"repo/b.txt": strings.Repeat("b", 600),
	})
	if err := Extract(bytes.NewReader(data), t.TempDir(), Limits{MaxBytes: 1000}); !errors.Is(err, ErrArchiveTooLarge) {
		t.Errorf("byte limit: err = %v", err)
	}
	if err := Extract(bytes.NewReader(data), t.TempDir(), Limits{MaxFiles: 1}); !errors.Is(err, ErrArchiveTooLarge) {
		t.Errorf("file limit: err = %v", err)
	}
	if err := Extract(bytes.NewReader(data), t.TempDir(), Limits{MaxBytes: 1200, MaxFiles: 2}); err != nil {
		t.Errorf("at the limits: err = %v", err)
	}
}

func TestExtractNotGzip(t *testing.T) {
	if err := Extract(strings.NewReader("plain text"), t.TempDir(), Limits{}); err == nil {
		t.Error("expected an error for non-gzip input")
	}
}

func TestSafeJoin(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "d")
	if _, err := safeJoin(dest, "../x"); err == nil {
		t.Error("safeJoin accepted ../x")
	}
	if got, err := safeJoin(dest, "a/b"); err != nil || got != filepath.Join(dest, "a", "b") {
		t.Errorf("safeJoin(a/b) = %q, %v", got, err)
	}
}

// Package repo builds an immutable, in-memory index of a repository's files
// and detects the technologies it uses. Checks read from the index instead
// of walking the filesystem themselves, so the tree is traversed exactly
// once and the result can be shared between goroutines without locking.
package repo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// File describes one regular file in the index.
type File struct {
	// Path is slash-separated and relative to the index root.
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// Base returns the file name without directories.
func (f File) Base() string { return path.Base(f.Path) }

// Ext returns the lower-cased extension including the dot, or "".
func (f File) Ext() string { return strings.ToLower(path.Ext(f.Path)) }

// Dir returns the slash-separated directory, "." for the root.
func (f File) Dir() string { return path.Dir(f.Path) }

// Depth returns how many directories deep the file is; 0 for the root.
func (f File) Depth() int { return strings.Count(f.Path, "/") }

// Stats summarizes what the walk saw.
type Stats struct {
	Files       int   `json:"files"`
	Directories int   `json:"directories"`
	TotalBytes  int64 `json:"total_bytes"`
	// SkippedDirs counts directories pruned by the skip list, such as
	// node_modules or .git.
	SkippedDirs int `json:"skipped_dirs"`
	// ExcludedFiles counts files dropped by Options.Exclude.
	ExcludedFiles int `json:"excluded_files,omitempty"`
}

// Options tunes how the index is built.
type Options struct {
	// SkipDirs lists directory names pruned wherever they appear. Nil means
	// DefaultSkipDirs; an empty, non-nil slice skips nothing.
	SkipDirs []string
	// MaxReadSize caps Index.Read. Zero means DefaultMaxReadSize.
	MaxReadSize int64
	// Exclude, when set, prunes paths (slash-separated, relative to the
	// root) from the index. Used for the config file's ignore_paths.
	Exclude func(rel string, isDir bool) bool
}

// DefaultMaxReadSize is the largest file Index.Read will load (4 MiB).
const DefaultMaxReadSize int64 = 4 << 20

// DefaultSkipDirs are directory names that are never worth scanning:
// version-control metadata, dependency caches and build output.
var DefaultSkipDirs = []string{
	".git", ".hg", ".svn",
	"node_modules", "bower_components", "vendor",
	".venv", "venv", "__pycache__", ".mypy_cache", ".pytest_cache", ".tox", ".ruff_cache",
	".gradle", ".terraform", ".dart_tool", "Pods", "DerivedData",
	".next", ".nuxt", ".cache", ".parcel-cache", ".turbo",
	"dist", "build", "target", "coverage",
}

// ErrTooLarge is returned by Read for files above the configured cap.
var ErrTooLarge = errors.New("file exceeds read limit")

// Index is an immutable snapshot of the files under a root directory.
type Index struct {
	root    string
	files   []File
	byPath  map[string]int
	stats   Stats
	maxRead int64
}

// Build walks root once and returns the index. Symbolic links are not
// followed; only regular files are recorded. The walk stops early if ctx is
// cancelled.
func Build(ctx context.Context, root string, opts Options) (*Index, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", abs)
	}

	skipList := opts.SkipDirs
	if skipList == nil {
		skipList = DefaultSkipDirs
	}
	skip := make(map[string]bool, len(skipList))
	for _, name := range skipList {
		skip[name] = true
	}

	ix := &Index{
		root:    abs,
		byPath:  make(map[string]int),
		maxRead: opts.MaxReadSize,
	}
	if ix.maxRead <= 0 {
		ix.maxRead = DefaultMaxReadSize
	}

	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			// Unreadable entries are skipped rather than failing the scan.
			if d != nil && d.IsDir() && p != abs {
				return fs.SkipDir
			}
			if p == abs {
				return walkErr
			}
			return nil
		}
		if p == abs {
			return nil
		}
		rel, err := filepath.Rel(abs, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skip[d.Name()] || (opts.Exclude != nil && opts.Exclude(rel, true)) {
				ix.stats.SkippedDirs++
				return fs.SkipDir
			}
			ix.stats.Directories++
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if opts.Exclude != nil && opts.Exclude(rel, false) {
			ix.stats.ExcludedFiles++
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		ix.files = append(ix.files, File{Path: rel, Size: fi.Size()})
		ix.stats.TotalBytes += fi.Size()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", abs, err)
	}

	slices.SortFunc(ix.files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	for i, f := range ix.files {
		ix.byPath[f.Path] = i
	}
	ix.stats.Files = len(ix.files)
	return ix, nil
}

// Root returns the absolute path the index was built from.
func (ix *Index) Root() string { return ix.root }

// Files returns every indexed file sorted by path. The slice is shared and
// must not be modified.
func (ix *Index) Files() []File { return ix.files }

// Len returns the number of indexed files.
func (ix *Index) Len() int { return len(ix.files) }

// Stats returns the walk statistics.
func (ix *Index) Stats() Stats { return ix.stats }

// Get looks up a file by its slash-separated relative path.
func (ix *Index) Get(rel string) (File, bool) {
	i, ok := ix.byPath[rel]
	if !ok {
		return File{}, false
	}
	return ix.files[i], true
}

// Has reports whether rel exists in the index.
func (ix *Index) Has(rel string) bool {
	_, ok := ix.byPath[rel]
	return ok
}

// Abs converts a relative slash path into an absolute OS path.
func (ix *Index) Abs(rel string) string {
	return filepath.Join(ix.root, filepath.FromSlash(rel))
}

// Base returns every file whose name (in any directory) equals name.
func (ix *Index) Base(name string) []File {
	return ix.Match(func(f File) bool { return f.Base() == name })
}

// BaseFold is Base with case-insensitive matching, for files such as
// README.md or Dockerfile whose casing varies between projects.
func (ix *Index) BaseFold(name string) []File {
	return ix.Match(func(f File) bool { return strings.EqualFold(f.Base(), name) })
}

// Ext returns every file with the given lower-cased extension (".py").
func (ix *Index) Ext(ext string) []File {
	return ix.Match(func(f File) bool { return f.Ext() == ext })
}

// Match returns every file for which pred is true, in path order.
func (ix *Index) Match(pred func(File) bool) []File {
	var out []File
	for _, f := range ix.files {
		if pred(f) {
			out = append(out, f)
		}
	}
	return out
}

// Read loads a file's contents, refusing files larger than the read cap so
// that a stray multi-gigabyte artifact cannot exhaust memory.
func (ix *Index) Read(rel string) ([]byte, error) {
	f, ok := ix.Get(rel)
	if !ok {
		return nil, fmt.Errorf("%s: %w", rel, fs.ErrNotExist)
	}
	if f.Size > ix.maxRead {
		return nil, fmt.Errorf("%s (%d bytes): %w", rel, f.Size, ErrTooLarge)
	}
	return os.ReadFile(ix.Abs(rel))
}

// Open opens a file for streaming reads. The caller must close it.
func (ix *Index) Open(rel string) (*os.File, error) {
	if !ix.Has(rel) {
		return nil, fmt.Errorf("%s: %w", rel, fs.ErrNotExist)
	}
	return os.Open(ix.Abs(rel))
}

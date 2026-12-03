package github

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits protect against hostile or accidentally huge archives.
type Limits struct {
	// MaxBytes caps the total uncompressed size. Zero means 1 GiB.
	MaxBytes int64
	// MaxFiles caps the number of files. Zero means 200,000.
	MaxFiles int
}

// ErrArchiveTooLarge is returned when an archive exceeds Limits.
var ErrArchiveTooLarge = errors.New("archive exceeds size limits")

// Extract unpacks a gzipped tarball from GitHub into dest. GitHub wraps
// everything in a single "owner-repo-sha/" directory, which is stripped.
// Only regular files and directories are written; symbolic links, hard
// links and devices are skipped, and any entry that would land outside
// dest is rejected.
func Extract(r io.Reader, dest string, lim Limits) error {
	if lim.MaxBytes == 0 {
		lim.MaxBytes = 1 << 30
	}
	if lim.MaxFiles == 0 {
		lim.MaxFiles = 200_000
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("not a gzip archive: %w", err)
	}
	defer gz.Close()

	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var total int64
	files := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		rel := stripFirst(h.Name)
		if rel == "" {
			continue
		}
		target, err := safeJoin(destAbs, rel)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			files++
			total += h.Size
			if files > lim.MaxFiles || total > lim.MaxBytes {
				return ErrArchiveTooLarge
			}
			if err := writeFile(target, tr, h.Size); err != nil {
				return err
			}
		default:
			// Links and special files are skipped: they are not needed to
			// analyze the repository and links are a classic escape vector.
		}
	}
}

// stripFirst removes the leading directory GitHub adds to every entry.
func stripFirst(name string) string {
	name = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	_, rest, ok := strings.Cut(name, "/")
	if !ok {
		return ""
	}
	return rest
}

// safeJoin joins rel to dest and rejects results outside dest.
func safeJoin(dest, rel string) (string, error) {
	target := filepath.Join(dest, filepath.FromSlash(rel))
	if target != dest && !strings.HasPrefix(target, dest+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry %q escapes the destination", rel)
	}
	return target, nil
}

func writeFile(target string, r io.Reader, size int64) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.CopyN(f, r, size); err != nil {
		f.Close()
		return fmt.Errorf("extract %s: %w", target, err)
	}
	return f.Close()
}

// Package content scans file contents concurrently. Checks that need to look
// inside files (secrets, TODO markers, test detection) hand it a file list
// and a visitor; it reads files in a bounded worker pool, skips binary and
// oversized files, and returns findings in file order so the output never
// depends on scheduling.
package content

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"sync"

	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Visitor inspects one text file and returns its findings. It is called
// from several goroutines at once and must not share mutable state.
type Visitor func(f repo.File, data []byte) []diag.Diagnostic

// Options tunes a scan.
type Options struct {
	// Workers bounds concurrent file reads. Zero means runtime.NumCPU().
	Workers int
}

// sniffLen is how many leading bytes are checked for binary content, the
// same heuristic git uses.
const sniffLen = 8000

// IsBinary reports whether data looks binary: a NUL byte in the first 8000
// bytes.
func IsBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), sniffLen)], 0) >= 0
}

// Scan reads every file in files and passes the text ones to visit.
// Binary files and files above the index's read cap are skipped silently;
// other read errors are joined into the returned error while the scan
// continues. On cancellation it returns what it has and ctx.Err().
func Scan(ctx context.Context, ix *repo.Index, files []repo.File, opts Options, visit Visitor) ([]diag.Diagnostic, error) {
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	workers = min(workers, max(1, len(files)))

	results := make([][]diag.Diagnostic, len(files))
	errs := make([]error, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f := files[i]
				data, err := ix.Read(f.Path)
				switch {
				case errors.Is(err, repo.ErrTooLarge):
					continue
				case err != nil:
					errs[i] = err
					continue
				case IsBinary(data):
					continue
				}
				results[i] = visit(f, data)
			}
		}()
	}

feed:
	for i := range files {
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()

	var out []diag.Diagnostic
	for _, r := range results {
		out = append(out, r...)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, errors.Join(errs...)
}

// Lines calls fn for each line of data with its 1-based number. Line
// endings (\n or \r\n) are stripped. Iteration stops when fn returns false.
func Lines(data []byte, fn func(n int, line []byte) bool) {
	n := 0
	for len(data) > 0 {
		n++
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line, data = data, nil
		} else {
			line, data = data[:i], data[i+1:]
		}
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if !fn(n, line) {
			return
		}
	}
}

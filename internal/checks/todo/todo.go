// Package todo counts TODO, FIXME and HACK markers in source files. The
// count is reported as information; it is a measure of acknowledged debt,
// not a problem in itself.
package todo

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/content"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RuleSummary = check.Rule{
		ID: "todo.summary", Severity: diag.Info,
		Summary: "Count of TODO / FIXME / HACK markers",
	}
)

// Markers are the words counted, in report order.
var Markers = []string{"TODO", "FIXME", "HACK"}

// marker matches the conventional forms "TODO:" and "TODO(owner):", so the
// words appearing in prose or identifiers are not counted.
var marker = regexp.MustCompile(`\b(TODO|FIXME|HACK)(?:\([^)]*\))?:`)

// sourceExts are the files worth counting markers in: code and build
// files, not prose or data.
var sourceExts = map[string]bool{
	".go": true, ".py": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true,
	".ts": true, ".tsx": true, ".mts": true, ".rs": true, ".java": true, ".kt": true,
	".rb": true, ".php": true, ".cs": true, ".swift": true, ".c": true, ".h": true,
	".cc": true, ".cpp": true, ".hpp": true, ".scala": true, ".ex": true, ".exs": true,
	".dart": true, ".lua": true, ".sh": true, ".bash": true, ".ps1": true, ".sql": true,
	".vue": true, ".svelte": true, ".tf": true, ".yml": true, ".yaml": true, ".toml": true,
	".css": true, ".scss": true, ".html": true, ".zig": true, ".hs": true, ".erl": true,
}

// Check implements check.Check.
type Check struct{}

// New returns the todo check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "todo" }

// Description implements check.Check.
func (Check) Description() string { return "Counts TODO, FIXME and HACK markers in source files" }

// Rules implements check.Check.
func (Check) Rules() []check.Rule { return []check.Rule{RuleSummary} }

type fileCount struct {
	path string
	n    int
}

// Run implements check.Check.
func (Check) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	files := rc.Index.Match(func(f repo.File) bool {
		return (sourceExts[f.Ext()] || f.Base() == "Dockerfile" || f.Base() == "Makefile") && rc.Committable(f.Path)
	})

	var mu sync.Mutex
	totals := map[string]int{}
	var perFile []fileCount
	_, err := content.Scan(ctx, rc.Index, files, content.Options{}, func(f repo.File, data []byte) []diag.Diagnostic {
		local := map[string]int{}
		n := 0
		content.Lines(data, func(_ int, line []byte) bool {
			for _, m := range marker.FindAllSubmatch(line, -1) {
				local[string(m[1])]++
				n++
			}
			return true
		})
		if n > 0 {
			mu.Lock()
			for k, v := range local {
				totals[k] += v
			}
			perFile = append(perFile, fileCount{f.Path, n})
			mu.Unlock()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	total := 0
	var parts []string
	for _, m := range Markers {
		total += totals[m]
		parts = append(parts, fmt.Sprintf("%d %s", totals[m], m))
	}
	if total == 0 {
		return []diag.Diagnostic{RuleSummary.Diag(diag.Diagnostic{
			Title:       "No TODO/FIXME/HACK markers",
			Description: fmt.Sprintf("Searched %d source file%s.", len(files), plural(len(files))),
		})}, nil
	}

	slices.SortFunc(perFile, func(a, b fileCount) int {
		if c := cmp.Compare(b.n, a.n); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})
	var top []string
	for _, fc := range perFile[:min(5, len(perFile))] {
		top = append(top, fmt.Sprintf("%s (%d)", fc.path, fc.n))
	}
	return []diag.Diagnostic{RuleSummary.Diag(diag.Diagnostic{
		Title:          fmt.Sprintf("%d TODO/FIXME/HACK marker%s in %d file%s", total, plural(total), len(perFile), plural(len(perFile))),
		Description:    fmt.Sprintf("%s. Most markers: %s.", strings.Join(parts, ", "), strings.Join(top, ", ")),
		Recommendation: "Turn long-lived markers into tracked issues so they are prioritized rather than forgotten.",
	})}, nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

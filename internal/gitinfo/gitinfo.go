// Package gitinfo asks git about the repository being scanned: which files
// are tracked, and a few statistics about its history. Everything here is
// optional. When git is not installed or the directory is not inside a
// work tree, Load returns nil and callers fall back to .gitignore rules.
package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Info is what git knows about the scanned directory.
type Info struct {
	// Tracked holds every file git tracks below the scanned directory, as
	// slash paths relative to it.
	Tracked map[string]bool `json:"-"`
	// Summary is the statistics shown in reports.
	Summary Summary `json:"summary"`
}

// Summary holds repository statistics.
type Summary struct {
	Branch       string    `json:"branch,omitempty"`
	Commits      int       `json:"commits"`
	Contributors int       `json:"contributors"`
	TrackedFiles int       `json:"tracked_files"`
	FirstCommit  time.Time `json:"first_commit,omitzero"`
	LastCommit   time.Time `json:"last_commit,omitzero"`
}

// IsTracked reports whether rel is tracked. It is false for a nil Info.
func (i *Info) IsTracked(rel string) bool {
	return i != nil && i.Tracked[rel]
}

// ErrNotRepository is returned when the directory is not in a git work tree.
var ErrNotRepository = errors.New("not a git repository")

// Runner runs git with the given arguments in dir and returns stdout. It is
// a variable so tests can substitute a fake.
type Runner func(ctx context.Context, dir string, args ...string) ([]byte, error)

// ExecRunner runs the real git binary.
func ExecRunner(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return out, nil
}

// Load collects tracked files and statistics for dir. It returns
// ErrNotRepository when dir is not inside a work tree, and exec.ErrNotFound
// (wrapped) when git is not installed.
func Load(ctx context.Context, dir string, run Runner) (*Info, error) {
	if run == nil {
		run = ExecRunner
	}
	out, err := run(ctx, dir, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, err
		}
		return nil, ErrNotRepository
	}
	if strings.TrimSpace(string(out)) != "true" {
		return nil, ErrNotRepository
	}

	info := &Info{Tracked: map[string]bool{}}
	out, err = run(ctx, dir, "ls-files", "-z", "--cached")
	if err != nil {
		return nil, err
	}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			info.Tracked[string(p)] = true
		}
	}
	info.Summary.TrackedFiles = len(info.Tracked)

	// The remaining statistics are best effort: a repository with no
	// commits yet has tracked files but no history.
	if out, err := run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Summary.Branch = strings.TrimSpace(string(out))
	}
	if out, err := run(ctx, dir, "rev-list", "--count", "HEAD"); err == nil {
		info.Summary.Commits, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	if out, err := run(ctx, dir, "log", "--format=%aE"); err == nil {
		info.Summary.Contributors = countDistinct(out)
	}
	if out, err := run(ctx, dir, "log", "-1", "--format=%cI"); err == nil {
		info.Summary.LastCommit, _ = time.Parse(time.RFC3339, strings.TrimSpace(string(out)))
	}
	if out, err := run(ctx, dir, "log", "--reverse", "--format=%cI", "--max-parents=0"); err == nil {
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		info.Summary.FirstCommit, _ = time.Parse(time.RFC3339, strings.TrimSpace(first))
	}
	return info, nil
}

// countDistinct counts distinct non-empty lines, case-insensitively. Only
// the count is kept; author emails are never stored or reported.
func countDistinct(out []byte) int {
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if l := strings.ToLower(strings.TrimSpace(sc.Text())); l != "" {
			seen[l] = true
		}
	}
	return len(seen)
}

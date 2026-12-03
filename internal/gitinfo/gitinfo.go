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
	"strings"
	"sync"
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
	Commit       string    `json:"commit,omitempty"` // HEAD commit hash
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

	// The three queries are independent, so they run concurrently: on
	// Windows each git process costs a couple of hundred milliseconds.
	var lsOut, branchOut, logOut []byte
	var lsErr, branchErr, logErr error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); lsOut, lsErr = run(ctx, dir, "ls-files", "-z", "--cached") }()
	go func() { defer wg.Done(); branchOut, branchErr = run(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD") }()
	go func() { defer wg.Done(); logOut, logErr = run(ctx, dir, "log", "--format=%H%x09%aE%x09%cI") }()
	wg.Wait()
	if lsErr != nil {
		return nil, lsErr
	}

	info := &Info{Tracked: map[string]bool{}}
	for _, p := range bytes.Split(lsOut, []byte{0}) {
		if len(p) > 0 {
			info.Tracked[string(p)] = true
		}
	}
	info.Summary.TrackedFiles = len(info.Tracked)

	// History is best effort: a repository with no commits yet has tracked
	// files but no HEAD, so these two queries fail.
	if branchErr == nil {
		info.Summary.Branch = strings.TrimSpace(string(branchOut))
	}
	if logErr == nil {
		parseLog(logOut, &info.Summary)
	}
	return info, nil
}

// parseLog reads "author-email<TAB>commit-date" lines, newest first, and
// fills the commit count, contributor count and first/last commit dates.
// Only the number of distinct emails is kept; the emails are discarded.
func parseLog(out []byte, s *Summary) {
	authors := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.SplitN(sc.Text(), "\t", 3)
		if len(fields) != 3 {
			continue
		}
		hash, email, date := fields[0], fields[1], fields[2]
		if s.Commits == 0 {
			s.Commit = strings.TrimSpace(hash) // git log lists HEAD first
		}
		s.Commits++
		if e := strings.ToLower(strings.TrimSpace(email)); e != "" {
			authors[e] = true
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(date))
		if err != nil {
			continue
		}
		if s.LastCommit.IsZero() || t.After(s.LastCommit) {
			s.LastCommit = t
		}
		if s.FirstCommit.IsZero() || t.Before(s.FirstCommit) {
			s.FirstCommit = t
		}
	}
	s.Contributors = len(authors)
}

package gitinfo_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

// fake returns canned output keyed by the joined arguments.
func fake(responses map[string]string, fail map[string]error) gitinfo.Runner {
	return func(_ context.Context, _ string, args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		if err, ok := fail[key]; ok {
			return nil, err
		}
		if out, ok := responses[key]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("unexpected: " + key)
	}
}

func TestLoadWithFakeGit(t *testing.T) {
	run := fake(map[string]string{
		"rev-parse --is-inside-work-tree": "true\n",
		"ls-files -z --cached":            "a.go\x00dir/b.go\x00.env\x00",
		"rev-parse --abbrev-ref HEAD":     "main\n",
		// Newest first, like git log. Lines without a tab are skipped; a bad
		// date still counts the commit and its author.
		"log --format=%H%x09%aE%x09%cI": "h1\ta@x.io\t2026-11-30T12:00:00+00:00\n" +
			"h2\tB@x.io\t2025-06-01T00:00:00+00:00\n" +
			"h3\tb@x.io\t2025-01-02T03:04:05+00:00\n" +
			"broken line\n" +
			"h4\tc@x.io\tnot-a-date\n",
	}, nil)
	info, err := gitinfo.Load(context.Background(), ".", run)
	if err != nil {
		t.Fatal(err)
	}
	s := info.Summary
	if s.Branch != "main" || s.Commit != "h1" || s.Commits != 4 || s.Contributors != 3 || s.TrackedFiles != 3 {
		t.Errorf("summary = %+v", s)
	}
	if !s.LastCommit.Equal(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)) || s.FirstCommit.Year() != 2025 {
		t.Errorf("dates = %v / %v", s.FirstCommit, s.LastCommit)
	}
	if !info.IsTracked("dir/b.go") || info.IsTracked("missing.go") {
		t.Error("IsTracked wrong")
	}
	var nilInfo *gitinfo.Info
	if nilInfo.IsTracked("a.go") {
		t.Error("nil Info tracks nothing")
	}
}

func TestLoadNotRepository(t *testing.T) {
	run := fake(nil, map[string]error{"rev-parse --is-inside-work-tree": errors.New("fatal: not a git repository")})
	if _, err := gitinfo.Load(context.Background(), ".", run); !errors.Is(err, gitinfo.ErrNotRepository) {
		t.Errorf("err = %v", err)
	}
	run = fake(map[string]string{"rev-parse --is-inside-work-tree": "false\n"}, nil)
	if _, err := gitinfo.Load(context.Background(), ".", run); !errors.Is(err, gitinfo.ErrNotRepository) {
		t.Errorf("bare repo err = %v", err)
	}
	run = fake(nil, map[string]error{"rev-parse --is-inside-work-tree": exec.ErrNotFound})
	if _, err := gitinfo.Load(context.Background(), ".", run); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing git err = %v", err)
	}
}

func TestLoadEmptyHistory(t *testing.T) {
	run := fake(map[string]string{
		"rev-parse --is-inside-work-tree": "true\n",
		"ls-files -z --cached":            "a.go\x00",
	}, nil)
	info, err := gitinfo.Load(context.Background(), ".", run)
	if err != nil {
		t.Fatal(err)
	}
	if info.Summary.Commits != 0 || info.Summary.TrackedFiles != 1 || !info.Summary.LastCommit.IsZero() {
		t.Errorf("summary = %+v", info.Summary)
	}
}

// TestLoadRealGit runs against a real repository when git is installed.
func TestLoadRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := testutil.WriteTree(t, map[string]string{"a.txt": "a", "sub/b.txt": "b", "untracked.txt": "u"})
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "a.txt", "sub/b.txt")
	git("commit", "-q", "-m", "init")

	info, err := gitinfo.Load(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsTracked("a.txt") || !info.IsTracked("sub/b.txt") || info.IsTracked("untracked.txt") {
		t.Errorf("tracked = %v", info.Tracked)
	}
	if info.Summary.Commits != 1 || info.Summary.Contributors != 1 || info.Summary.Branch != "main" {
		t.Errorf("summary = %+v", info.Summary)
	}

	// A subdirectory sees paths relative to itself.
	sub, err := gitinfo.Load(context.Background(), filepath.Join(root, "sub"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sub.IsTracked("b.txt") || len(sub.Tracked) != 1 {
		t.Errorf("sub tracked = %v", sub.Tracked)
	}

	if _, err := gitinfo.Load(context.Background(), t.TempDir(), nil); !errors.Is(err, gitinfo.ErrNotRepository) {
		t.Errorf("plain dir err = %v", err)
	}
}

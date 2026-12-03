package gitcheck_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/gitcheck"
	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

var now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func run(t *testing.T, files map[string]string, git *gitinfo.Info, cfg *config.Config) []diag.Diagnostic {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rc := check.NewContext(ix)
	rc.Git = git
	rc.Config = cfg
	ds, err := gitcheck.Check{Now: func() time.Time { return now }}.Run(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func titles(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+":"+d.Title)
	}
	return strings.Join(out, " | ")
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(gitcheck.New()); err != nil {
		t.Fatal(err)
	}
}

func TestNotRepository(t *testing.T) {
	got := titles(run(t, map[string]string{".gitignore": "x"}, nil, nil))
	if got != "git.not-repository:Not a git repository" {
		t.Errorf("got %q", got)
	}
	got = titles(run(t, map[string]string{"a": ""}, nil, nil))
	if got != "git.gitignore-missing:.gitignore missing | git.not-repository:Not a git repository" {
		t.Errorf("got %q", got)
	}
}

func TestHealthyRepository(t *testing.T) {
	info := &gitinfo.Info{
		Tracked: map[string]bool{".gitignore": true, "a.go": true},
		Summary: gitinfo.Summary{Branch: "main", Commits: 12, Contributors: 1, TrackedFiles: 2, LastCommit: now.Add(-3 * time.Hour)},
	}
	ds := run(t, map[string]string{".gitignore": "bin/\n", "a.go": ""}, info, nil)
	if got := titles(ds); got != "git.repository:12 commits by 1 contributor on main" {
		t.Errorf("got %q", got)
	}
	if ds[0].Description != "Last commit 3 hours ago; 2 tracked files." {
		t.Errorf("description = %q", ds[0].Description)
	}
}

func TestStaleAndTrackedIgnored(t *testing.T) {
	info := &gitinfo.Info{
		Tracked: map[string]bool{".gitignore": true, "bin/app": true, "debug.log": true, "a.go": true},
		Summary: gitinfo.Summary{Branch: "HEAD", Commits: 1, Contributors: 2, LastCommit: now.Add(-800 * 24 * time.Hour)},
	}
	files := map[string]string{".gitignore": "bin/\n*.log\n", "bin/app": "", "debug.log": "", "a.go": ""}
	got := titles(run(t, files, info, nil))
	want := "git.repository:1 commit by 2 contributors | git.stale:Last commit was 2 years ago | git.tracked-ignored:2 committed files match .gitignore"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	cfg, err := config.Parse(strings.NewReader("thresholds:\n  stale_after_days: 1000\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(run(t, files, info, cfg)); strings.Contains(got, "git.stale") {
		t.Errorf("configured threshold ignored: %q", got)
	}
}

func TestNoCommits(t *testing.T) {
	info := &gitinfo.Info{Tracked: map[string]bool{}, Summary: gitinfo.Summary{}}
	got := titles(run(t, map[string]string{".gitignore": ""}, info, nil))
	if got != "git.repository:Git repository with no commits yet" {
		t.Errorf("got %q", got)
	}
}

func TestAge(t *testing.T) {
	cases := map[time.Duration]string{
		10 * time.Second:      "just now",
		time.Minute:           "1 minute ago",
		90 * time.Minute:      "1 hour ago",
		26 * time.Hour:        "1 day ago",
		45 * 24 * time.Hour:   "45 days ago",
		90 * 24 * time.Hour:   "3 months ago",
		1000 * 24 * time.Hour: "2 years ago",
	}
	for d, want := range cases {
		if got := gitcheck.Age(d); got != want {
			t.Errorf("Age(%v) = %q, want %q", d, got, want)
		}
	}
}

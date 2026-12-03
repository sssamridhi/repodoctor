package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks"
	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/engine"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

type stub struct {
	id    string
	rules []check.Rule
	run   func(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error)
}

func (s stub) ID() string          { return s.id }
func (s stub) Description() string { return "stub " + s.id }
func (s stub) Rules() []check.Rule { return s.rules }
func (s stub) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	return s.run(ctx, rc)
}

func rules(ids ...string) []check.Rule {
	var out []check.Rule
	for _, id := range ids {
		out = append(out, check.Rule{ID: id, Severity: diag.Warn, Summary: id})
	}
	return out
}

func ids(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID)
	}
	return strings.Join(out, ",")
}

func TestScanOrdersOutputDeterministically(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"go.mod": "module x", "a.txt": "", "b.txt": ""})
	slow := stub{id: "slow", rules: rules("slow.a", "slow.b"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		time.Sleep(20 * time.Millisecond)
		return []diag.Diagnostic{
			{ID: "slow.b", File: "b.txt", Severity: diag.Warn},
			{ID: "slow.a", File: "a.txt", Severity: diag.Info},
		}, nil
	}}
	fast := stub{id: "fast", rules: rules("fast.x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		return []diag.Diagnostic{{ID: "fast.x", Severity: diag.Error}}, nil
	}}

	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{slow, fast}, Jobs: 4, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(rep.Diagnostics); got != "slow.a,slow.b,fast.x" {
		t.Errorf("order = %q", got)
	}
	if strings.Join(rep.Checks, ",") != "slow,fast" {
		t.Errorf("Checks = %v", rep.Checks)
	}
	if rep.Summary != (diag.Summary{Info: 1, Warn: 1, Error: 1, Score: 87, Grade: "B"}) {
		t.Errorf("Summary = %+v", rep.Summary)
	}
	if !rep.Profile.HasLanguage("Go") || rep.Stats.Files != 3 {
		t.Errorf("profile/stats: %+v %+v", rep.Profile, rep.Stats)
	}
	if !filepath.IsAbs(rep.Path) || rep.Tool.Name != "repodoctor" || rep.Tool.Version != "test" {
		t.Errorf("report header: %+v", rep.Tool)
	}
	if rep.StartedAt.IsZero() || rep.DurationMS < 0 {
		t.Errorf("timing: %v %d", rep.StartedAt, rep.DurationMS)
	}
	if len(rep.CheckErrors) != 0 {
		t.Errorf("unexpected check errors: %+v", rep.CheckErrors)
	}
}

func TestScanPanicBecomesCheckError(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	boom := stub{id: "boom", rules: rules("boom.x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		panic("kaboom")
	}}
	ok := stub{id: "ok", rules: rules("ok.x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		return []diag.Diagnostic{{ID: "ok.x"}}, nil
	}}
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{boom, ok}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.CheckErrors) != 1 || rep.CheckErrors[0].Check != "boom" || !strings.Contains(rep.CheckErrors[0].Error, "panic: kaboom") {
		t.Errorf("CheckErrors = %+v", rep.CheckErrors)
	}
	if ids(rep.Diagnostics) != "ok.x" {
		t.Errorf("diagnostics = %q", ids(rep.Diagnostics))
	}
}

func TestScanCheckErrorKeepsPartialResults(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	partial := stub{id: "partial", rules: rules("partial.x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		return []diag.Diagnostic{{ID: "partial.x"}}, errors.New("could not read something")
	}}
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{partial}})
	if err != nil {
		t.Fatal(err)
	}
	if ids(rep.Diagnostics) != "partial.x" || len(rep.CheckErrors) != 1 || rep.CheckErrors[0].Error != "could not read something" {
		t.Errorf("report = %+v", rep)
	}
}

func TestScanDropsUndeclaredRules(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	sloppy := stub{id: "sloppy", rules: rules("sloppy.ok"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		return []diag.Diagnostic{{ID: "sloppy.ok"}, {ID: "sloppy.undeclared"}}, nil
	}}
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{sloppy}})
	if err != nil {
		t.Fatal(err)
	}
	if ids(rep.Diagnostics) != "sloppy.ok" {
		t.Errorf("diagnostics = %q", ids(rep.Diagnostics))
	}
	if len(rep.CheckErrors) != 1 || !strings.Contains(rep.CheckErrors[0].Error, `undeclared rule "sloppy.undeclared"`) {
		t.Errorf("CheckErrors = %+v", rep.CheckErrors)
	}
}

func TestScanNormalizesLocations(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"sub/file.txt": ""})
	messy := stub{id: "messy", rules: rules("messy.x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
		return []diag.Diagnostic{{ID: "messy.x", File: "./sub/file.txt", Line: -4}}, nil
	}}
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{messy}})
	if err != nil {
		t.Fatal(err)
	}
	if d := rep.Diagnostics[0]; d.File != "sub/file.txt" || d.Line != 0 {
		t.Errorf("normalized = %+v", d)
	}
}

func TestScanErrors(t *testing.T) {
	if _, err := engine.Scan(context.Background(), filepath.Join(t.TempDir(), "missing"), engine.Options{}); err == nil {
		t.Error("missing path should fail")
	}
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := engine.Scan(ctx, root, engine.Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled scan err = %v", err)
	}
}

func TestScanCancelledDuringChecks(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	ctx, cancel := context.WithCancel(context.Background())
	hang := stub{id: "hang", rules: rules("hang.x"), run: func(ctx context.Context, _ *check.Context) ([]diag.Diagnostic, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	_, err := engine.Scan(ctx, root, engine.Options{Checks: []check.Check{hang}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestScanBoundsConcurrency(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	var running, peak atomic.Int32
	var cs []check.Check
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("c%d", i)
		cs = append(cs, stub{id: id, rules: rules(id + ".x"), run: func(context.Context, *check.Context) ([]diag.Diagnostic, error) {
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			running.Add(-1)
			return nil, nil
		}})
	}
	if _, err := engine.Scan(context.Background(), root, engine.Options{Checks: cs, Jobs: 2}); err != nil {
		t.Fatal(err)
	}
	if p := peak.Load(); p > 2 || p < 1 {
		t.Errorf("peak concurrency = %d, want 1..2", p)
	}
}

func TestScanEmptyDiagnosticsMarshalAsArray(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"x": ""})
	rep, err := engine.Scan(context.Background(), root, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"diagnostics":[]`) || !strings.Contains(string(b), `"checks":[]`) {
		t.Errorf("empty slices should marshal as [] : %s", b)
	}
}

func TestScanWithDefaultChecks(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"go.mod":     "module example.com/app\n",
		"go.sum":     "",
		"main.go":    "package main\n",
		"Dockerfile": "FROM golang\nCOPY . .\n",
		".env":       "SECRET=1\n",
	})
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: checks.Default()})
	if err != nil {
		t.Fatal(err)
	}
	want := "project.language,project.package-manager,git.gitignore-missing,git.not-repository,docs.license-missing,docs.readme-missing,tests.missing,tests.framework,ci.missing,docker.dockerignore-missing,docker.present,docker.root-user,docker.unpinned-base-image,env.example-missing,env.file-not-ignored,todo.summary"
	if got := ids(rep.Diagnostics); got != want {
		t.Errorf("default checks:\n got %s\nwant %s", got, want)
	}
	if rep.Summary.Score != 70 {
		t.Errorf("score = %d, want 70 (10 warnings)", rep.Summary.Score)
	}
}

func benchTree(b *testing.B) string {
	b.Helper()
	root := b.TempDir()
	files := map[string]string{
		"go.mod":       "module example.com/app\n",
		"go.sum":       "",
		"Dockerfile":   "FROM golang:1.22\nWORKDIR /app\nCOPY . .\nRUN go build -o app .\nUSER 65532\nENTRYPOINT [\"/app/app\"]\n",
		".env":         "X=1\n",
		".env.example": "X=\n",
		".gitignore":   ".env\n",
	}
	for i := 0; i < 25; i++ {
		for j := 0; j < 20; j++ {
			files[fmt.Sprintf("pkg%02d/file%02d.go", i, j)] = "package x\n"
		}
	}
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func BenchmarkScan(b *testing.B) {
	root := benchTree(b)
	ctx := context.Background()
	opts := engine.Options{Checks: checks.Default()}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := engine.Scan(ctx, root, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func TestScanUsesGitAndConfig(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		".gitignore":  ".env\n",
		".env":        "A=1\n",
		"skip/me.txt": "",
		"keep.txt":    "",
	})
	cfg, err := config.Parse(strings.NewReader("ignore_paths: [skip/]\nrules:\n  disable: [env.example-missing]\n"))
	if err != nil {
		t.Fatal(err)
	}
	runner := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "rev-parse --is-inside-work-tree":
			return []byte("true\n"), nil
		case "ls-files -z --cached":
			return []byte(".gitignore\x00.env\x00keep.txt\x00"), nil
		case "log --format=%H%x09%aE%x09%cI":
			return []byte("h1\ta@x.io\t2026-01-01T00:00:00Z\nh2\ta@x.io\t2025-01-01T00:00:00Z\nh3\tb@x.io\t2024-01-01T00:00:00Z\n"), nil
		}
		return nil, errors.New("no history")
	}
	rep, err := engine.Scan(context.Background(), root, engine.Options{
		Checks: checks.Default(), Config: cfg, Git: true, GitRunner: runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Git == nil || rep.Git.Commits != 3 || rep.Git.TrackedFiles != 3 {
		t.Errorf("git summary = %+v", rep.Git)
	}
	if rep.Stats.SkippedDirs != 1 {
		t.Errorf("ignore_paths should prune skip/: %+v", rep.Stats)
	}
	got := ids(rep.Diagnostics)
	if !strings.Contains(got, "env.file-tracked") || strings.Contains(got, "env.example-missing") || strings.Contains(got, "env.file-ignored") {
		t.Errorf("diagnostics = %s", got)
	}
}

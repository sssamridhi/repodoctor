package history_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/history"
	"github.com/sssamridhi/repodoctor/internal/hosting"
)

func open(t *testing.T) (*history.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "history.db")
	s, err := history.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func report(score int, ds ...diag.Diagnostic) *diag.Report {
	r := &diag.Report{
		Tool:        diag.Tool{Name: "repodoctor", Version: "test"},
		Path:        "/src/app",
		StartedAt:   time.Date(2026, 3, 4, 5, 6, 7, 8000, time.UTC),
		DurationMS:  12,
		Diagnostics: ds,
		Git:         &gitinfo.Summary{Branch: "main", Commit: "abc123"},
	}
	r.Summary = diag.Summarize(ds)
	r.Summary.Score = score
	return r
}

func warn(id, file, title string) diag.Diagnostic {
	return diag.Diagnostic{ID: id, Severity: diag.Warn, File: file, Title: title}
}

func TestSaveListGet(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)

	first := report(97, warn("docs.readme-missing", "", "No README"))
	id1, err := s.Save(ctx, "/src/app", first)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.Save(ctx, "/src/app", report(100))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, "/src/other", report(50)); err != nil {
		t.Fatal(err)
	}

	scans, err := s.List(ctx, "/src/app", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(scans) != 2 || scans[0].ID != id2 || scans[1].ID != id1 {
		t.Fatalf("List = %+v, want newest first", scans)
	}
	sc := scans[1]
	if sc.Target != "/src/app" || sc.Commit != "abc123" || sc.Branch != "main" || sc.ToolVersion != "test" ||
		sc.Summary.Score != 97 || sc.Summary.Warn != 1 || sc.DurationMS != 12 ||
		!sc.StartedAt.Equal(first.StartedAt) {
		t.Errorf("scan = %+v", sc)
	}

	if all, _ := s.List(ctx, "", 0); len(all) != 3 {
		t.Errorf("List(all) = %d scans, want 3", len(all))
	}
	if one, _ := s.List(ctx, "/src/app", 1); len(one) != 1 || one[0].ID != id2 {
		t.Errorf("List(limit 1) = %+v", one)
	}

	_, r, err := s.Get(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Severity != diag.Warn || r.Diagnostics[0].ID != "docs.readme-missing" {
		t.Errorf("round-tripped report = %+v", r.Diagnostics)
	}

	latest, _, err := s.Latest(ctx, "/src/app")
	if err != nil || latest.ID != id2 {
		t.Errorf("Latest = %+v, %v", latest, err)
	}
}

func TestNotFound(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	if _, _, err := s.Get(ctx, 42); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("Get: %v", err)
	}
	if _, _, err := s.Latest(ctx, "/nowhere"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("Latest: %v", err)
	}
	if _, err := s.Save(ctx, "", report(1)); err == nil {
		t.Error("Save with an empty target succeeded")
	}
}

func TestRemoteRef(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	r := report(90)
	r.Git = nil
	r.Remote = &hosting.Metadata{FullName: "acme/widget", Ref: "v2"}
	id, err := s.Save(ctx, "github.com/acme/widget", r)
	if err != nil {
		t.Fatal(err)
	}
	sc, _, err := s.Get(ctx, id)
	if err != nil || sc.Branch != "v2" || sc.Commit != "" {
		t.Errorf("scan = %+v, %v", sc, err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	s, path := open(t)
	if _, err := s.Save(ctx, "/src/app", report(80)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s2, err := history.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if scans, err := s2.List(ctx, "", 0); err != nil || len(scans) != 1 {
		t.Errorf("after reopen: %d scans, %v", len(scans), err)
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	for i := range 5 {
		if _, err := s.Save(ctx, "/a", report(i)); err != nil {
			t.Fatal(err)
		}
	}
	s.Save(ctx, "/b", report(1))
	n, err := s.Prune(ctx, "/a", 2)
	if err != nil || n != 3 {
		t.Fatalf("Prune = %d, %v", n, err)
	}
	scans, _ := s.List(ctx, "/a", 0)
	if len(scans) != 2 || scans[0].Summary.Score != 4 || scans[1].Summary.Score != 3 {
		t.Errorf("kept %+v", scans)
	}
	if b, _ := s.List(ctx, "/b", 0); len(b) != 1 {
		t.Error("Prune touched another target")
	}
}

func TestConcurrentSaves(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Save(ctx, "/a", report(1)); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if scans, _ := s.List(ctx, "/a", 0); len(scans) != 8 {
		t.Errorf("saved %d scans, want 8", len(scans))
	}
}

func TestCompare(t *testing.T) {
	info := diag.Diagnostic{ID: "tests.files", Severity: diag.Info, Title: "17 test files"}
	older := report(80,
		info,
		warn("docs.readme-missing", "", "No README"),
		warn("todo.marker", "a.go", "TODO"),
		warn("todo.marker", "a.go", "TODO"),
		diag.Diagnostic{ID: "secrets.token", Severity: diag.Error, File: "k.go", Line: 3, Title: "AWS key"},
	)
	newerInfo := info
	newerInfo.Title = "18 test files"
	moved := diag.Diagnostic{ID: "secrets.token", Severity: diag.Error, File: "k.go", Line: 30, Title: "AWS key"}
	newer := report(77,
		newerInfo,
		warn("todo.marker", "a.go", "TODO"),
		moved,
		warn("docker.root-user", "Dockerfile", "Runs as root"),
	)

	d := history.Compare(older, newer)
	if d.ScoreDelta != -3 {
		t.Errorf("ScoreDelta = %d", d.ScoreDelta)
	}
	if len(d.New) != 1 || d.New[0].ID != "docker.root-user" {
		t.Errorf("New = %+v", d.New)
	}
	// One README fix and one of the two identical TODOs; the moved secret
	// and the INFO count change are not differences.
	if len(d.Fixed) != 2 || d.Fixed[0].ID != "docs.readme-missing" || d.Fixed[1].ID != "todo.marker" {
		t.Errorf("Fixed = %+v", d.Fixed)
	}

	same := history.Compare(older, older)
	if len(same.New)+len(same.Fixed) != 0 || same.ScoreDelta != 0 {
		t.Errorf("self-compare = %+v", same)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv(history.EnvDB, filepath.Join("x", "h.db"))
	if p, err := history.DefaultPath(); err != nil || p != filepath.Join("x", "h.db") {
		t.Errorf("DefaultPath = %q, %v", p, err)
	}
	t.Setenv(history.EnvDB, "")
	if p, err := history.DefaultPath(); err == nil && filepath.Base(p) != "history.db" {
		t.Errorf("DefaultPath = %q", p)
	}
}

func BenchmarkSave(b *testing.B) {
	ctx := context.Background()
	s, err := history.Open(ctx, filepath.Join(b.TempDir(), "h.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ds := make([]diag.Diagnostic, 50)
	for i := range ds {
		ds[i] = warn("todo.marker", "a.go", "TODO")
	}
	r := report(50, ds...)
	b.ResetTimer()
	for b.Loop() {
		if _, err := s.Save(ctx, "/bench", r); err != nil {
			b.Fatal(err)
		}
	}
}

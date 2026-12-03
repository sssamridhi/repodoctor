package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

func TestHistoryWorkflow(t *testing.T) {
	db := filepath.Join(t.TempDir(), "h.db")
	dir := goProject(t)

	// Empty history.
	code, out, stderr := run(t, "history", dir, "--db", db)
	if code != 0 || !strings.Contains(out, "No stored scans") {
		t.Fatalf("empty history: exit %d, %q %q", code, out, stderr)
	}

	// First scan: healthy.
	code, _, stderr = run(t, "scan", dir, "--save", "--db", db, "--no-git")
	if code != 0 || !strings.Contains(stderr, "Saved as scan #1") {
		t.Fatalf("first scan: exit %d, stderr %q", code, stderr)
	}
	// Second scan after a regression: README removed.
	if err := os.Remove(filepath.Join(dir, "README.md")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = run(t, "scan", dir, "--save", "--db", db, "--no-git", "--format", "json")
	if code != 0 || !strings.Contains(stderr, "Saved as scan #2") {
		t.Fatalf("second scan: exit %d, stderr %q", code, stderr)
	}

	code, out, _ = run(t, "history", dir, "--db", db)
	if code != 0 || !strings.Contains(out, "ID") || strings.Count(out, "\n") < 4 {
		t.Errorf("history table: exit %d\n%s", code, out)
	}

	code, out, _ = run(t, "history", dir, "--db", db, "--format", "json")
	var scans []struct {
		ID      int64        `json:"id"`
		Summary diag.Summary `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &scans); err != nil || code != 0 {
		t.Fatalf("history json: %v\n%s", err, out)
	}
	if len(scans) != 2 || scans[0].ID != 2 || scans[0].Summary.Score >= scans[1].Summary.Score {
		t.Errorf("scans = %+v", scans)
	}

	code, out, _ = run(t, "history", dir, "--db", db, "--diff")
	if code != 0 || !strings.Contains(out, "New (1)") || !strings.Contains(out, "docs.readme-missing") ||
		!strings.Contains(out, "Health 100 -> 97 (-3)") {
		t.Errorf("diff: exit %d\n%s", code, out)
	}

	code, out, _ = run(t, "history", dir, "--db", db, "--diff", "--from", "2", "--to", "1", "--format", "json")
	var d struct {
		New   []diag.Diagnostic `json:"new"`
		Fixed []diag.Diagnostic `json:"fixed"`
		Delta int               `json:"score_delta"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil || code != 0 {
		t.Fatalf("diff json: %v\n%s", err, out)
	}
	if len(d.New) != 0 || len(d.Fixed) != 1 || d.Delta != 3 {
		t.Errorf("reverse diff = %+v", d)
	}

	// report re-renders the latest scan, or one by ID.
	code, out, _ = run(t, "report", dir, "--db", db, "--format", "json")
	var rep diag.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != 0 {
		t.Fatalf("report: %v\n%s", err, out)
	}
	if rep.Summary.Score != 97 {
		t.Errorf("latest report score = %d", rep.Summary.Score)
	}
	code, out, _ = run(t, "report", "--id", "1", "--db", db, "--no-color")
	if code != 0 || !strings.Contains(out, "Health 100/100") {
		t.Errorf("report --id 1: exit %d\n%s", code, out)
	}

	code, out, _ = run(t, "history", "--all", "--db", db)
	if code != 0 || !strings.Contains(out, "TARGET") {
		t.Errorf("history --all: exit %d\n%s", code, out)
	}
}

func TestHistoryErrors(t *testing.T) {
	db := filepath.Join(t.TempDir(), "h.db")
	dir := goProject(t)
	run(t, "scan", dir, "--save", "--db", db, "--no-git")

	tests := []struct {
		args []string
		want string
	}{
		{[]string{"history", dir, "--db", db, "--diff"}, "needs two stored scans"},
		{[]string{"history", dir, "--db", db, "--diff", "--from", "1"}, "--from and --to"},
		{[]string{"history", dir, "--db", db, "--diff", "--from", "1", "--to", "9"}, "no stored scan with ID 9"},
		{[]string{"history", "--all", dir, "--db", db}, "--all"},
		{[]string{"history", "--db", db, "--format", "xml"}, "unknown format"},
		{[]string{"report", filepath.Join(dir, "missing"), "--db", db}, "--save first"},
		{[]string{"report", dir, "--id", "1", "--db", db}, "not both"},
		{[]string{"report", "--id", "5", "--db", db}, "no stored scan"},
		{[]string{"report", dir, "--db", db, "--format", "xml"}, "unknown format"},
	}
	for _, tt := range tests {
		code, _, stderr := run(t, tt.args...)
		if code != 2 || !strings.Contains(stderr, tt.want) {
			t.Errorf("%v: exit %d, stderr %q; want 2 and %q", tt.args, code, stderr, tt.want)
		}
	}
}

func TestHistoryUsesEnvDB(t *testing.T) {
	db := filepath.Join(t.TempDir(), "env.db")
	t.Setenv("REPODOCTOR_DB", db)
	dir := goProject(t)
	if code, _, stderr := run(t, "scan", dir, "--save", "--no-git"); code != 0 {
		t.Fatalf("scan: %s", stderr)
	}
	if _, err := os.Stat(db); err != nil {
		t.Errorf("REPODOCTOR_DB not used: %v", err)
	}
}

func TestGitHubSave(t *testing.T) {
	api := fakeGitHub(t, map[string]string{"README.md": "# Widget\n"})
	db := filepath.Join(t.TempDir(), "h.db")
	code, _, stderr := run(t, "github", "acme/widget", "--api-url", api, "--save", "--db", db, "--fail-on", "never")
	if code != 0 || !strings.Contains(stderr, "repodoctor history github.com/acme/widget") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	// Any spelling of the repository finds the stored scan.
	for _, arg := range []string{"acme/widget", "https://github.com/ACME/Widget"} {
		code, out, stderr := run(t, "history", arg, "--db", db)
		if code != 0 || !strings.Contains(out, "github.com/acme/widget") {
			t.Errorf("history %s: exit %d\n%s%s", arg, code, out, stderr)
		}
	}
}

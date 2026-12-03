package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/checks"
)

func TestScanSARIF(t *testing.T) {
	dir := envProject(t)
	code, out, stderr := run(t, "scan", dir, "--format", "sarif", "--fail-on", "never", "--no-git")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var doc struct {
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID string `json:"ruleId"`
				Level  string `json:"level"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid SARIF: %v\n%s", err, out)
	}
	want := 0
	for _, c := range checks.Default() {
		want += len(c.Rules())
	}
	if doc.Version != "2.1.0" || len(doc.Runs) != 1 || len(doc.Runs[0].Tool.Driver.Rules) != want {
		t.Fatalf("SARIF has %d rules, want every declared rule (%d)", len(doc.Runs[0].Tool.Driver.Rules), want)
	}
	found := false
	for _, r := range doc.Runs[0].Results {
		if r.Level == "note" {
			t.Errorf("INFO finding %s in SARIF", r.RuleID)
		}
		if strings.HasPrefix(r.RuleID, "env.") {
			found = true
		}
	}
	if !found {
		t.Errorf("env finding missing from SARIF results: %+v", doc.Runs[0].Results)
	}
}

func TestScanMarkdown(t *testing.T) {
	dir := goProject(t)
	code, out, stderr := run(t, "scan", dir, "--format", "markdown", "--no-git")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.HasPrefix(out, "<!-- repodoctor-report -->") || !strings.Contains(out, "RepoDoctor: 100/100 (A)") {
		t.Errorf("markdown:\n%s", out)
	}
}

func TestReportFormats(t *testing.T) {
	db := filepath.Join(t.TempDir(), "h.db")
	dir := envProject(t)
	if code, _, stderr := run(t, "scan", dir, "--save", "--db", db, "--fail-on", "never", "--no-git"); code != 0 {
		t.Fatalf("scan: %s", stderr)
	}
	sarif := filepath.Join(t.TempDir(), "out.sarif")
	code, out, stderr := run(t, "report", dir, "--db", db, "--format", "sarif", "--output", sarif)
	if code != 0 || !strings.Contains(out, "Report written to") {
		t.Fatalf("report sarif: exit %d %s %s", code, out, stderr)
	}
	b, err := os.ReadFile(sarif)
	if err != nil || !json.Valid(b) || !strings.Contains(string(b), `"version": "2.1.0"`) {
		t.Errorf("sarif file: %v\n%s", err, b)
	}
	code, out, _ = run(t, "report", dir, "--db", db, "--format", "markdown")
	if code != 0 || !strings.Contains(out, "| ⚠️ |") {
		t.Errorf("report markdown: exit %d\n%s", code, out)
	}
}

package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

func sample() *diag.Report {
	ds := []diag.Diagnostic{
		{ID: "project.language", Severity: diag.Info, Title: "Go project detected", Description: "Go detected from go.mod.", File: "go.mod"},
		{ID: "docker.unpinned-base-image", Severity: diag.Warn, Title: "Base image golang has no tag", Description: "Unpinned.", File: "Dockerfile", Line: 1, Recommendation: "Pin it && rebuild."},
		{ID: "env.file-not-ignored", Severity: diag.Error, Title: ".env is not ignored by git", File: ".env"},
	}
	return &diag.Report{
		Tool:      diag.Tool{Name: "repodoctor", Version: "0.1.0"},
		Path:      "/work/app",
		StartedAt: time.Date(2026, 9, 27, 10, 0, 0, 0, time.UTC),
		Profile: repo.Profile{
			Languages:       []repo.Language{{Name: "Go", Evidence: "go.mod", Files: 3}},
			PackageManagers: []repo.PackageManager{{Name: "go modules", Manifest: "go.mod", Lockfile: "go.sum"}},
			Manifests:       []string{"go.mod"},
		},
		Stats:       repo.Stats{Files: 12},
		Checks:      []string{"project", "docker", "env"},
		Diagnostics: ds,
		Summary:     diag.Summarize(ds),
	}
}

func TestWriteTable(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTable(&buf, sample(), TableOptions{}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"RepoDoctor 0.1.0  /work/app",
		"Go (go.mod) · go modules",
		"✓ Go project detected",
		"⚠ Base image golang has no tag  Dockerfile:1  docker.unpinned-base-image",
		"✗ .env is not ignored by git",
		"Health 87/100 (B) · 1 info · 1 warn · 1 error · 12 files in 0ms",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("no ANSI codes expected without Color")
	}
	if strings.Contains(out, "fix:") {
		t.Error("recommendations only appear with Verbose")
	}

	// The rule ID column must start at the same rune offset on every row.
	col := -1
	for _, l := range strings.Split(out, "\n") {
		for _, id := range []string{"project.language", "docker.unpinned-base-image", "env.file-not-ignored"} {
			if !strings.HasSuffix(l, "  "+id) {
				continue
			}
			pos := len([]rune(strings.TrimSuffix(l, id)))
			if col == -1 {
				col = pos
			} else if pos != col {
				t.Errorf("rule ID column misaligned: %d vs %d in %q", pos, col, l)
			}
		}
	}
	if col == -1 {
		t.Error("no finding rows recognized")
	}
}

func TestWriteTableVerboseAndColor(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTable(&buf, sample(), TableOptions{Verbose: true, Color: true}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "    Unpinned.") || !strings.Contains(out, "fix:") || !strings.Contains(out, "Pin it && rebuild.") {
		t.Errorf("verbose output missing description or recommendation:\n%s", out)
	}
	if !strings.Contains(out, ansiYellow+"⚠"+ansiReset) || !strings.Contains(out, ansiRed+"✗"+ansiReset) || !strings.Contains(out, ansiGreen+"✓"+ansiReset) {
		t.Errorf("colored symbols missing:\n%q", out)
	}
}

func TestWriteTableEmptyAndErrors(t *testing.T) {
	r := sample()
	r.Diagnostics = nil
	r.Summary = diag.Summarize(nil)
	r.CheckErrors = []diag.CheckError{{Check: "docker", Error: "boom"}}
	var buf bytes.Buffer
	if err := WriteTable(&buf, r, TableOptions{}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "No findings.") || !strings.Contains(out, "! check docker failed: boom") || !strings.Contains(out, "Health 100/100 (A)") {
		t.Errorf("output:\n%s", out)
	}
}

func TestWriteJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasSuffix(out, "}\n") {
		t.Error("JSON should end with a newline")
	}
	if !strings.Contains(out, `"severity": "WARN"`) {
		t.Error("severity should be a string")
	}
	if !strings.Contains(out, "Pin it && rebuild.") {
		t.Error("HTML escaping should be disabled")
	}
	var back diag.Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if back.Tool.Version != "0.1.0" || len(back.Diagnostics) != 3 || back.Diagnostics[1].Line != 1 || back.Summary.Score != 87 {
		t.Errorf("round trip = %+v", back)
	}
}

func TestSymbol(t *testing.T) {
	for _, tc := range []struct {
		sev  diag.Severity
		sym  string
		code string
	}{{diag.Info, "✓", ansiGreen}, {diag.Warn, "⚠", ansiYellow}, {diag.Error, "✗", ansiRed}} {
		if s, c := Symbol(tc.sev); s != tc.sym || c != tc.code {
			t.Errorf("Symbol(%v) = %q %q", tc.sev, s, c)
		}
	}
}

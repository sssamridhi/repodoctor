package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/checks"
	"github.com/sssamridhi/repodoctor/internal/cli"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = cli.Execute(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// goProject is a small but healthy project: every default check passes.
func goProject(t *testing.T) string {
	t.Helper()
	return testutil.WriteTree(t, map[string]string{
		"go.mod":                   "module example.com/app\n",
		"go.sum":                   "",
		"main.go":                  "package main\n",
		"main_test.go":             "package main\n",
		".gitignore":               "bin/\n",
		"LICENSE":                  "MIT\n",
		"README.md":                "# App\n\n" + strings.Repeat("This tool does one useful thing well. ", 5),
		".github/workflows/ci.yml": "on: push\npermissions:\n  contents: read\njobs: {}\n",
		".github/dependabot.yml":   "version: 2\n",
	})
}

func envProject(t *testing.T) string {
	t.Helper()
	return testutil.WriteTree(t, map[string]string{
		"go.mod": "module example.com/app\n",
		".env":   "SECRET=1\n",
	})
}

func TestScanTable(t *testing.T) {
	code, out, errOut := run(t, "scan", goProject(t))
	if code != cli.ExitOK || errOut != "" {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"RepoDoctor dev", "Go (go.mod) · go modules", "✓ Go project detected", "Health 100/100 (A)"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("no colors expected when stdout is not a terminal")
	}
}

func TestScanDefaultsToCurrentDirectory(t *testing.T) {
	root := goProject(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	code, out, _ := run(t, "scan")
	if code != cli.ExitOK || !strings.Contains(out, "Go project detected") {
		t.Errorf("code=%d out=%s", code, out)
	}
}

func TestScanJSON(t *testing.T) {
	code, out, _ := run(t, "scan", goProject(t), "--format", "json")
	if code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	var rep diag.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if rep.Tool.Name != "repodoctor" || len(rep.Diagnostics) == 0 || strings.Join(rep.Checks, ",") != allChecks() {
		t.Errorf("report = %+v", rep)
	}
}

func TestScanFailOn(t *testing.T) {
	root := envProject(t) // yields WARN findings only
	cases := []struct {
		args []string
		code int
	}{
		{nil, cli.ExitOK},
		{[]string{"--fail-on", "error"}, cli.ExitOK},
		{[]string{"--fail-on", "warn"}, cli.ExitFindings},
		{[]string{"--fail-on", "WARN"}, cli.ExitFindings},
		{[]string{"--fail-on", "info"}, cli.ExitFindings},
		{[]string{"--fail-on", "never"}, cli.ExitOK},
	}
	for _, tc := range cases {
		code, _, errOut := run(t, append([]string{"scan", root}, tc.args...)...)
		if code != tc.code {
			t.Errorf("args %v: code = %d, want %d (stderr %q)", tc.args, code, tc.code, errOut)
		}
		if errOut != "" {
			t.Errorf("args %v: unexpected stderr %q", tc.args, errOut)
		}
	}
	code, _, errOut := run(t, "scan", root, "--fail-on", "fatal")
	if code != cli.ExitFailure || !strings.Contains(errOut, "--fail-on") {
		t.Errorf("bad --fail-on: code=%d stderr=%q", code, errOut)
	}
}

func TestScanUsageErrors(t *testing.T) {
	root := goProject(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing path", []string{"scan", filepath.Join(root, "nope")}, "nope"},
		{"unknown check", []string{"scan", root, "--only", "nope"}, `unknown check "nope"`},
		{"everything skipped", []string{"scan", root, "--skip", allChecks()}, "no checks selected"},
		{"bad format", []string{"scan", root, "--format", "xml"}, `unknown format "xml"`},
		{"unknown flag", []string{"scan", root, "--bogus"}, "unknown flag"},
		{"too many args", []string{"scan", root, "extra"}, "accepts at most 1 arg"},
		{"unknown command", []string{"bogus"}, "unknown command"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errOut := run(t, tc.args...)
			if code != cli.ExitFailure {
				t.Errorf("code = %d, want %d", code, cli.ExitFailure)
			}
			if !strings.HasPrefix(errOut, "repodoctor: ") || !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr = %q, want containing %q", errOut, tc.want)
			}
		})
	}
}

func TestScanOnlyAndSkip(t *testing.T) {
	root := goProject(t)
	code, out, _ := run(t, "scan", root, "--only", "docker", "--format", "json")
	if code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	var rep diag.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if strings.Join(rep.Checks, ",") != "docker" {
		t.Errorf("--only docker ran %v", rep.Checks)
	}
	code, out, _ = run(t, "scan", root, "--skip", "docker", "--format", "json")
	if code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if strings.Join(rep.Checks, ",") != strings.Replace(allChecks(), ",docker", "", 1) {
		t.Errorf("--skip docker ran %v", rep.Checks)
	}
}

func TestScanOutputFile(t *testing.T) {
	root := goProject(t)
	target := filepath.Join(t.TempDir(), "report.json")
	code, out, errOut := run(t, "scan", root, "--format", "json", "--output", target)
	if code != cli.ExitOK || errOut != "" {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "Health 100/100 (A)") || !strings.Contains(out, "Report written to "+target) {
		t.Errorf("stdout = %q", out)
	}
	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var rep diag.Report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Errorf("report file is not valid JSON: %v", err)
	}
	code, _, errOut = run(t, "scan", root, "--output", filepath.Join(t.TempDir(), "missing-dir", "x.json"))
	if code != cli.ExitFailure || errOut == "" {
		t.Errorf("unwritable output: code=%d stderr=%q", code, errOut)
	}
}

func TestScanVerbose(t *testing.T) {
	code, out, _ := run(t, "scan", envProject(t), "--verbose")
	if code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(out, "fix:") || !strings.Contains(out, ".env.example") {
		t.Errorf("verbose output lacks recommendations:\n%s", out)
	}
}

func TestScanTimeoutFlagParses(t *testing.T) {
	code, _, errOut := run(t, "scan", goProject(t), "--timeout", "30s", "--jobs", "1")
	if code != cli.ExitOK {
		t.Errorf("code=%d stderr=%q", code, errOut)
	}
}

func TestChecksCommand(t *testing.T) {
	code, out, _ := run(t, "checks")
	if code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	for _, want := range []string{"project ", "docker ", "env ", "docker.root-user", "WARN", "env.file-ignored", "INFO"} {
		if !strings.Contains(out, want) {
			t.Errorf("checks output missing %q:\n%s", want, out)
		}
	}
}

func TestVersionCommand(t *testing.T) {
	code, out, _ := run(t, "version")
	if code != cli.ExitOK || !strings.HasPrefix(out, "repodoctor dev (") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestHelp(t *testing.T) {
	code, out, _ := run(t, "--help")
	if code != cli.ExitOK || !strings.Contains(out, "scan") || !strings.Contains(out, "checks") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

// allChecks returns the IDs of every default check, comma-separated.
func allChecks() string {
	var ids []string
	for _, c := range checks.Default() {
		ids = append(ids, c.ID())
	}
	return strings.Join(ids, ",")
}

func TestScanConfigFile(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{
		"go.mod": "module example.com/app\n",
		".env":   "SECRET=1\n",
		".repodoctor.yml": `fail_on: warn
checks:
  skip: [todo]
rules:
  disable: [env.example-missing]
ignore_paths: [vendor2/]
`,
		"vendor2/Dockerfile": "FROM ubuntu\n",
	})
	code, out, errOut := run(t, "scan", root, "--format", "json", "--no-git")
	if code != cli.ExitFindings {
		t.Errorf("fail_on from config should give exit 1, got %d (stderr %q)", code, errOut)
	}
	var rep diag.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(rep.Config) != ".repodoctor.yml" {
		t.Errorf("config path = %q", rep.Config)
	}
	for _, id := range rep.Checks {
		if id == "todo" {
			t.Error("todo should be skipped by config")
		}
	}
	for _, d := range rep.Diagnostics {
		if d.ID == "env.example-missing" || strings.HasPrefix(d.File, "vendor2/") {
			t.Errorf("config should have removed %s at %s", d.ID, d.File)
		}
	}
	if rep.Stats.ExcludedFiles != 0 || rep.Stats.SkippedDirs != 1 {
		t.Errorf("stats = %+v", rep.Stats)
	}

	// Flags override the file; --no-config ignores it entirely.
	if code, _, _ := run(t, "scan", root, "--fail-on", "error", "--no-git"); code != cli.ExitOK {
		t.Errorf("--fail-on flag should override config, got %d", code)
	}
	code, out, _ = run(t, "scan", root, "--no-config", "--format", "json", "--no-git")
	if code != cli.ExitOK || !strings.Contains(out, "env.example-missing") || strings.Contains(out, `"config"`) {
		t.Errorf("--no-config: code=%d", code)
	}
}

func TestScanConfigErrors(t *testing.T) {
	bad := testutil.WriteTree(t, map[string]string{".repodoctor.yml": "fail_onn: warn\n"})
	code, _, errOut := run(t, "scan", bad)
	if code != cli.ExitFailure || !strings.Contains(errOut, "fail_onn") {
		t.Errorf("bad config: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = run(t, "scan", goProject(t), "--config", filepath.Join(t.TempDir(), "nope.yml"))
	if code != cli.ExitFailure || errOut == "" {
		t.Errorf("missing --config: code=%d stderr=%q", code, errOut)
	}
}

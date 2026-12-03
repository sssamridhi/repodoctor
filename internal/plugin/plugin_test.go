package plugin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/engine"
	"github.com/sssamridhi/repodoctor/internal/plugin"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

// The test binary doubles as a fake plugin: when REPODOCTOR_TEST_PLUGIN is
// set it behaves as the plugin mode named there instead of running tests.
const modeEnv = "REPODOCTOR_TEST_PLUGIN"

var pluginDir string // holds a copy of the test binary named like a plugin

func TestMain(m *testing.M) {
	if mode := os.Getenv(modeEnv); mode != "" {
		os.Exit(fakePlugin(mode))
	}
	dir, err := os.MkdirTemp("", "repodoctor-plugin-test-*")
	if err != nil {
		panic(err)
	}
	pluginDir = dir
	if err := copyExecutable(filepath.Join(dir, exeName("fake"))); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func exeName(id string) string {
	name := plugin.Prefix + id
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func copyExecutable(dst string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func fakePlugin(mode string) int {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "describe" {
		desc := map[string]any{
			"protocol":    1,
			"id":          "fake",
			"description": "Flags .txt files",
			"rules": []map[string]string{
				{"id": "fake.txt-file", "severity": "warn", "summary": "Text file found"},
				{"id": "fake.summary", "severity": "info", "summary": "Files seen"},
			},
		}
		switch mode {
		case "badjson":
			fmt.Print("not json")
			return 0
		case "wrongid":
			desc["id"] = "other"
		case "protocol2":
			desc["protocol"] = 2
		case "badrule":
			desc["rules"] = []map[string]string{{"id": "elsewhere.rule", "severity": "warn", "summary": "x"}}
		case "badseverity":
			desc["rules"] = []map[string]string{{"id": "fake.x", "severity": "fatal", "summary": "x"}}
		case "describefail":
			fmt.Fprintln(os.Stderr, "cannot describe")
			return 1
		}
		json.NewEncoder(os.Stdout).Encode(desc)
		return 0
	}
	if cmd != "run" {
		return 2
	}
	switch mode {
	case "fail":
		fmt.Fprintln(os.Stderr, "boom: something broke")
		return 3
	case "sleep":
		time.Sleep(30 * time.Second)
		return 0
	case "garbage":
		fmt.Print("{")
		return 0
	}
	var in struct {
		Protocol int    `json:"protocol"`
		Root     string `json:"root"`
		Files    []struct {
			Path    string `json:"path"`
			Ignored bool   `json:"ignored"`
		} `json:"files"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil || in.Protocol != 1 || !filepath.IsAbs(in.Root) {
		fmt.Fprintln(os.Stderr, "bad input", err)
		return 4
	}
	wd, _ := os.Getwd()
	var ds []map[string]any
	for _, f := range in.Files {
		if strings.HasSuffix(f.Path, ".txt") && !f.Ignored {
			ds = append(ds, map[string]any{"id": "fake.txt-file", "severity": "error", "title": "Text file " + f.Path, "file": f.Path, "line": 1})
		}
	}
	ds = append(ds, map[string]any{"id": "fake.summary", "title": fmt.Sprintf("%d files", len(in.Files)), "description": "cwd=" + filepath.Base(wd)})
	if mode == "undeclared" {
		ds = append(ds, map[string]any{"id": "fake.bogus", "title": "not declared"})
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"diagnostics": ds})
	return 0
}

func load(t *testing.T, mode string) (*plugin.Plugin, error) {
	t.Helper()
	t.Setenv(modeEnv, mode)
	return plugin.Load(context.Background(), filepath.Join(pluginDir, exeName("fake")))
}

func TestLoadAndRun(t *testing.T) {
	p, err := load(t, "ok")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID() != "fake" || !strings.Contains(p.Description(), "Flags .txt files") || len(p.Rules()) != 2 {
		t.Fatalf("plugin = %s %q %v", p.ID(), p.Description(), p.Rules())
	}
	if _, err := check.NewRegistry(p); err != nil {
		t.Fatal(err)
	}

	root := testutil.WriteTree(t, map[string]string{
		"notes.txt":     "x",
		"main.go":       "package main",
		"build/out.txt": "ignored by .gitignore",
		".gitignore":    "build/\n",
	})
	rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{p}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.CheckErrors) != 0 {
		t.Fatalf("check errors: %v", rep.CheckErrors)
	}
	var got []string
	for _, d := range rep.Diagnostics {
		got = append(got, d.ID+"@"+d.Location()+"="+d.Severity.String())
		if d.ID == "fake.summary" && d.Description != "cwd="+filepath.Base(root) {
			t.Errorf("plugin should run in the scanned root, got %q", d.Description)
		}
	}
	want := "fake.summary@=INFO fake.txt-file@notes.txt:1=WARN"
	if strings.Join(got, " ") != want {
		t.Errorf("diagnostics = %v, want %s (severity from the declared rule, ignored files flagged)", got, want)
	}
}

func TestRunFailures(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{"a.txt": "x"})
	tests := []struct {
		mode, want string
	}{
		{"fail", "exit status 3: boom: something broke"},
		{"garbage", "invalid JSON output"},
		{"undeclared", `emitted undeclared rule "fake.bogus"`},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			p, err := load(t, "ok")
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv(modeEnv, tt.mode)
			rep, err := engine.Scan(context.Background(), root, engine.Options{Checks: []check.Check{p}})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.CheckErrors) != 1 || !strings.Contains(rep.CheckErrors[0].Error, tt.want) {
				t.Errorf("check errors = %+v, want %q", rep.CheckErrors, tt.want)
			}
		})
	}
}

func TestRunTimeout(t *testing.T) {
	p, err := load(t, "ok")
	if err != nil {
		t.Fatal(err)
	}
	p.Timeout = 300 * time.Millisecond
	t.Setenv(modeEnv, "sleep")
	start := time.Now()
	_, err = p.Run(context.Background(), &check.Context{Root: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v, want a timeout", err)
	}
	if time.Since(start) > 15*time.Second {
		t.Errorf("timeout took %s", time.Since(start))
	}
}

func TestLoadErrors(t *testing.T) {
	for mode, want := range map[string]string{
		"badjson":      "invalid JSON",
		"wrongid":      `describes itself as "other"`,
		"protocol2":    "speaks protocol 2",
		"badrule":      "must be named fake.<rule>",
		"badseverity":  "fake.x",
		"describefail": "cannot describe",
	} {
		t.Run(mode, func(t *testing.T) {
			_, err := load(t, mode)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
	if _, err := plugin.Load(context.Background(), filepath.Join(pluginDir, "not-a-plugin")); err == nil {
		t.Error("Load accepted a name without the prefix")
	}
}

func TestDiscover(t *testing.T) {
	t.Setenv(modeEnv, "ok")
	second := t.TempDir()
	// A duplicate in a later directory loses; a broken plugin is reported;
	// non-executables and unrelated files are ignored.
	if err := copyExecutable(filepath.Join(second, exeName("fake"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, "unrelated.exe"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	notExec := plugin.Prefix + "plain"
	if runtime.GOOS == "windows" {
		notExec += ".txt"
	}
	if err := os.WriteFile(filepath.Join(second, notExec), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(second, exeName("broken"))
	if err := copyExecutable(broken); err != nil {
		t.Fatal(err)
	}

	list := strings.Join([]string{"", filepath.Join(second, "missing"), pluginDir, second}, string(os.PathListSeparator))
	plugins, errs := plugin.Discover(context.Background(), list)
	if len(plugins) != 1 || plugins[0].Path() != filepath.Join(pluginDir, exeName("fake")) {
		var paths []string
		for _, p := range plugins {
			paths = append(paths, p.Path())
		}
		t.Errorf("plugins = %v, want only the first fake", paths)
	}
	// "broken" describes itself as "fake", which does not match its name.
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "broken") {
		t.Errorf("errs = %v", errs)
	}
}

func TestDiagnosticSeverityFromRule(t *testing.T) {
	p, err := load(t, "ok")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.Rules() {
		if r.ID == "fake.txt-file" && r.Severity != diag.Warn {
			t.Errorf("severity = %v", r.Severity)
		}
	}
}

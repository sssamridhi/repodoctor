package config_test

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func TestParseFull(t *testing.T) {
	c, err := config.Parse(strings.NewReader(`
fail_on: warn
checks:
  skip: [todo, largefiles]
rules:
  disable:
    - docker.apt-cache
ignore_paths:
  - testdata/
  - "**/*.gen.go"
thresholds:
  large_file_warn_mb: 1.5
  large_file_error_mb: 10
  readme_min_words: 10
  stale_after_days: 30
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.FailOn != "warn" || strings.Join(c.Checks.Skip, ",") != "todo,largefiles" {
		t.Errorf("config = %+v", c)
	}
	if !c.RuleDisabled("docker.apt-cache") || c.RuleDisabled("docker.root-user") {
		t.Error("RuleDisabled wrong")
	}
	if !c.Excluded("testdata/x.go", false) || !c.Excluded("a/b/c.gen.go", false) || c.Excluded("main.go", false) {
		t.Error("Excluded wrong")
	}
	if c.LargeFileWarnBytes() != 3<<19 || c.LargeFileErrorBytes() != 10<<20 || c.ReadmeMinWords() != 10 || c.StaleAfterDays() != 30 {
		t.Errorf("thresholds: %d %d %d %d", c.LargeFileWarnBytes(), c.LargeFileErrorBytes(), c.ReadmeMinWords(), c.StaleAfterDays())
	}
}

func TestDefaults(t *testing.T) {
	for _, c := range []*config.Config{config.Default(), nil} {
		if c.LargeFileWarnBytes() != 5<<20 || c.LargeFileErrorBytes() != 50<<20 || c.ReadmeMinWords() != 25 || c.StaleAfterDays() != 365 {
			t.Errorf("defaults wrong for %v", c)
		}
		if c.Excluded("x", false) || c.RuleDisabled("a.b") {
			t.Error("defaults exclude nothing")
		}
	}
	c, err := config.Parse(strings.NewReader("  \n"))
	if err != nil || c.FailOn != "" {
		t.Errorf("empty config: %+v %v", c, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"unknown key":      "fail_onn: warn\n",
		"bad severity":     "fail_on: fatal\n",
		"bad rule id":      "rules:\n  disable: [Docker]\n",
		"negative":         "thresholds:\n  readme_min_words: -1\n",
		"warn above error": "thresholds:\n  large_file_warn_mb: 60\n  large_file_error_mb: 50\n",
		"malformed":        "checks: [\n",
		"wrong type":       "ignore_paths: yes\n",
	}
	for name, src := range cases {
		if _, err := config.Parse(strings.NewReader(src)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if c, err := config.Parse(strings.NewReader("fail_on: never\n")); err != nil || c.FailOn != "never" {
		t.Errorf("never: %v", err)
	}
}

func TestFind(t *testing.T) {
	root := testutil.WriteTree(t, map[string]string{".repodoctor.yaml": "fail_on: info\n"})
	c, err := config.Find(root)
	if err != nil || c.FailOn != "info" || filepath.Base(c.Path) != ".repodoctor.yaml" {
		t.Errorf("Find = %+v, %v", c, err)
	}
	c, err = config.Find(t.TempDir())
	if err != nil || c.Path != "" {
		t.Errorf("Find(empty) = %+v, %v", c, err)
	}
	bad := testutil.WriteTree(t, map[string]string{".repodoctor.yml": "nope: 1\n"})
	if _, err := config.Find(bad); err == nil || !strings.Contains(err.Error(), ".repodoctor.yml") {
		t.Errorf("bad config err = %v", err)
	}
	if _, err := config.Load(filepath.Join(t.TempDir(), "missing.yml")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load(missing) err = %v", err)
	}
}

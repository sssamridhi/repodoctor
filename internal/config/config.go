// Package config loads .repodoctor.yml, the per-repository configuration.
//
//	fail_on: warn            # default --fail-on
//	checks:
//	  skip: [todo]           # same as --skip
//	rules:
//	  disable:               # drop findings from these rules
//	    - docker.apt-cache
//	ignore_paths:            # gitignore-style patterns excluded from the scan
//	  - testdata/
//	  - "**/*.generated.go"
//	thresholds:
//	  large_file_warn_mb: 5
//	  large_file_error_mb: 50
//	  readme_min_words: 25
//	  stale_after_days: 365
//
// Unknown keys are an error, so a typo never silently does nothing.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitignore"
)

// FileNames are looked up in the scanned root, in order.
var FileNames = []string{".repodoctor.yml", ".repodoctor.yaml"}

// Config is the parsed configuration. The zero value is valid and means
// "all defaults".
type Config struct {
	FailOn      string     `yaml:"fail_on"`
	Checks      Checks     `yaml:"checks"`
	Rules       Rules      `yaml:"rules"`
	IgnorePaths []string   `yaml:"ignore_paths"`
	Thresholds  Thresholds `yaml:"thresholds"`
	// Path is the file the configuration came from, "" for defaults.
	Path string `yaml:"-"`

	ignore *gitignore.Matcher
}

// Checks selects which checks run.
type Checks struct {
	Skip []string `yaml:"skip"`
	Only []string `yaml:"only"`
}

// Rules tunes individual rules.
type Rules struct {
	Disable []string `yaml:"disable"`
}

// Thresholds override numeric limits used by checks. Zero means default.
type Thresholds struct {
	LargeFileWarnMB  float64 `yaml:"large_file_warn_mb"`
	LargeFileErrorMB float64 `yaml:"large_file_error_mb"`
	ReadmeMinWords   int     `yaml:"readme_min_words"`
	StaleAfterDays   int     `yaml:"stale_after_days"`
}

// Defaults for thresholds.
const (
	DefaultLargeFileWarnMB  = 5
	DefaultLargeFileErrorMB = 50
	DefaultReadmeMinWords   = 25
	DefaultStaleAfterDays   = 365
)

var ruleID = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)

// Parse decodes and validates configuration from r.
func Parse(r io.Reader) (*Config, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if len(bytes.TrimSpace(data)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Load reads the configuration at path.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Path = path
	return c, nil
}

// Find loads the first of FileNames found in root, or returns defaults
// when there is none.
func Find(root string) (*Config, error) {
	for _, name := range FileNames {
		p := filepath.Join(root, name)
		c, err := Load(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return c, err
	}
	return Default(), nil
}

// Default returns the all-defaults configuration.
func Default() *Config {
	c := &Config{}
	_ = c.validate()
	return c
}

func (c *Config) validate() error {
	if c.FailOn != "" && !strings.EqualFold(c.FailOn, "never") {
		if _, err := diag.ParseSeverity(c.FailOn); err != nil {
			return fmt.Errorf("fail_on: %w", err)
		}
	}
	for _, id := range c.Rules.Disable {
		if !ruleID.MatchString(id) {
			return fmt.Errorf("rules.disable: %q is not a rule ID such as docker.root-user", id)
		}
	}
	t := c.Thresholds
	if t.LargeFileWarnMB < 0 || t.LargeFileErrorMB < 0 || t.ReadmeMinWords < 0 || t.StaleAfterDays < 0 {
		return errors.New("thresholds must not be negative")
	}
	if t.LargeFileWarnMB > 0 && t.LargeFileErrorMB > 0 && t.LargeFileWarnMB > t.LargeFileErrorMB {
		return errors.New("thresholds: large_file_warn_mb must not exceed large_file_error_mb")
	}
	c.ignore = gitignore.ParseString(strings.Join(c.IgnorePaths, "\n"))
	return nil
}

// Excluded reports whether rel (a slash path relative to the root) matches
// ignore_paths.
func (c *Config) Excluded(rel string, isDir bool) bool {
	return c != nil && c.ignore != nil && c.ignore.Match(rel, isDir) == gitignore.Ignored
}

// RuleDisabled reports whether findings from the rule should be dropped.
func (c *Config) RuleDisabled(id string) bool {
	if c == nil {
		return false
	}
	for _, d := range c.Rules.Disable {
		if d == id {
			return true
		}
	}
	return false
}

// LargeFileWarnBytes returns the WARN threshold for large files.
func (c *Config) LargeFileWarnBytes() int64 {
	return mb(c.thresholds().LargeFileWarnMB, DefaultLargeFileWarnMB)
}

// LargeFileErrorBytes returns the ERROR threshold for large files.
func (c *Config) LargeFileErrorBytes() int64 {
	return mb(c.thresholds().LargeFileErrorMB, DefaultLargeFileErrorMB)
}

// ReadmeMinWords returns the minimum README length in words.
func (c *Config) ReadmeMinWords() int {
	return orDefault(c.thresholds().ReadmeMinWords, DefaultReadmeMinWords)
}

// StaleAfterDays returns how old the last commit may be before the
// repository is reported as stale.
func (c *Config) StaleAfterDays() int {
	return orDefault(c.thresholds().StaleAfterDays, DefaultStaleAfterDays)
}

func (c *Config) thresholds() Thresholds {
	if c == nil {
		return Thresholds{}
	}
	return c.Thresholds
}

func mb(v, def float64) int64 {
	if v <= 0 {
		v = def
	}
	return int64(v * (1 << 20))
}

func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

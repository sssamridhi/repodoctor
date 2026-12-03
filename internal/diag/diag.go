// Package diag defines the diagnostic model shared by checks, the engine and
// the report renderers: severities, diagnostics, summaries and the scan
// report itself.
package diag

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/hosting"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Severity classifies how serious a diagnostic is.
type Severity int

const (
	// Info reports a fact about the repository or a passing check.
	Info Severity = iota
	// Warn reports a likely problem that should be reviewed.
	Warn
	// Error reports a definite problem that needs fixing.
	Error
)

var severityNames = [...]string{"INFO", "WARN", "ERROR"}

// String returns the upper-case name of the severity.
func (s Severity) String() string {
	if s < 0 || int(s) >= len(severityNames) {
		return fmt.Sprintf("Severity(%d)", int(s))
	}
	return severityNames[s]
}

// ParseSeverity parses a case-insensitive severity name such as "warn".
func ParseSeverity(name string) (Severity, error) {
	for i, n := range severityNames {
		if strings.EqualFold(strings.TrimSpace(name), n) {
			return Severity(i), nil
		}
	}
	return 0, fmt.Errorf("unknown severity %q (want info, warn or error)", name)
}

// MarshalText encodes the severity as its name, so JSON shows "WARN" rather
// than 1.
func (s Severity) MarshalText() ([]byte, error) {
	if s < 0 || int(s) >= len(severityNames) {
		return nil, fmt.Errorf("invalid severity %d", int(s))
	}
	return []byte(s.String()), nil
}

// UnmarshalText decodes a severity name.
func (s *Severity) UnmarshalText(b []byte) error {
	v, err := ParseSeverity(string(b))
	if err != nil {
		return err
	}
	*s = v
	return nil
}

// Diagnostic is a single finding produced by a check.
type Diagnostic struct {
	// ID is the rule that produced the finding, e.g. "docker.root-user".
	ID string `json:"id"`
	// Title is a one-line, finding-specific headline.
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	// Description explains what was found and why it matters.
	Description string `json:"description"`
	// File is the slash-separated path relative to the scanned root, or
	// empty when the finding concerns the repository as a whole.
	File string `json:"file,omitempty"`
	// Line is 1-based; zero means the whole file.
	Line int `json:"line,omitempty"`
	// Recommendation says what to do about the finding.
	Recommendation string `json:"recommendation,omitempty"`
}

// Location renders "file:line", "file" or "" depending on what is set.
func (d Diagnostic) Location() string {
	switch {
	case d.File == "":
		return ""
	case d.Line > 0:
		return fmt.Sprintf("%s:%d", d.File, d.Line)
	default:
		return d.File
	}
}

// Compare orders diagnostics by file, line, rule ID and title. Findings that
// concern the whole repository (no file) sort first.
func Compare(a, b Diagnostic) int {
	if c := strings.Compare(a.File, b.File); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Line, b.Line); c != 0 {
		return c
	}
	if c := strings.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	return strings.Compare(a.Title, b.Title)
}

// Sort sorts diagnostics in place using Compare. The sort is stable.
func Sort(ds []Diagnostic) {
	slices.SortStableFunc(ds, Compare)
}

// CheckError records a check that could not complete. The scan still
// succeeds; the report simply notes that this check's results are missing.
type CheckError struct {
	Check string `json:"check"`
	Error string `json:"error"`
}

// Summary counts diagnostics per severity and carries the health score.
type Summary struct {
	Info  int    `json:"info"`
	Warn  int    `json:"warn"`
	Error int    `json:"error"`
	Score int    `json:"score"`
	Grade string `json:"grade"`
}

// Score penalties. The score is linear on purpose: a user should be able to
// look at the findings and understand the number.
const (
	WarnPenalty  = 3
	ErrorPenalty = 10
)

// Score computes the health score for the given counts, clamped to [0, 100].
func Score(warns, errs int) int {
	s := 100 - warns*WarnPenalty - errs*ErrorPenalty
	return max(0, min(100, s))
}

// Grade maps a score to a letter grade.
func Grade(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 75:
		return "B"
	case score >= 60:
		return "C"
	case score >= 40:
		return "D"
	default:
		return "F"
	}
}

// Summarize counts the diagnostics and computes the score and grade.
func Summarize(ds []Diagnostic) Summary {
	var s Summary
	for _, d := range ds {
		switch d.Severity {
		case Info:
			s.Info++
		case Warn:
			s.Warn++
		case Error:
			s.Error++
		}
	}
	s.Score = Score(s.Warn, s.Error)
	s.Grade = Grade(s.Score)
	return s
}

// Tool identifies the program that produced a report.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Report is the complete result of one scan.
type Report struct {
	Tool       Tool         `json:"tool"`
	Path       string       `json:"path"`
	StartedAt  time.Time    `json:"started_at"`
	DurationMS int64        `json:"duration_ms"`
	Profile    repo.Profile `json:"profile"`
	Stats      repo.Stats   `json:"stats"`
	// Git is nil when the directory is not a git work tree.
	Git *gitinfo.Summary `json:"git,omitempty"`
	// Remote is the hosting service metadata for remote scans.
	Remote *hosting.Metadata `json:"remote,omitempty"`
	// Config is the configuration file that was applied, if any.
	Config      string       `json:"config,omitempty"`
	Checks      []string     `json:"checks"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	CheckErrors []CheckError `json:"check_errors,omitempty"`
	Summary     Summary      `json:"summary"`
}

// CountAtLeast returns how many diagnostics have severity >= min.
func (r *Report) CountAtLeast(min Severity) int {
	n := 0
	for _, d := range r.Diagnostics {
		if d.Severity >= min {
			n++
		}
	}
	return n
}

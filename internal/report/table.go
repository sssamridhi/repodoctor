// Package report renders a diag.Report for humans (table) and machines
// (JSON).
package report

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

// TableOptions tunes the human-readable renderer.
type TableOptions struct {
	// Verbose prints the description and recommendation under each finding.
	Verbose bool
	// Color emits ANSI escape sequences.
	Color bool
}

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
)

// Symbol returns the marker and color for a severity.
func Symbol(s diag.Severity) (symbol, color string) {
	switch s {
	case diag.Warn:
		return "⚠", ansiYellow
	case diag.Error:
		return "✗", ansiRed
	default:
		return "✓", ansiGreen
	}
}

// WriteTable renders the report as an aligned list of findings followed by
// a one-line summary.
func WriteTable(w io.Writer, r *diag.Report, o TableOptions) error {
	bw := bufio.NewWriter(w)
	paint := func(code, s string) string {
		if !o.Color || s == "" {
			return s
		}
		return code + s + ansiReset
	}

	fmt.Fprintf(bw, "%s %s  %s\n", paint(ansiBold, "RepoDoctor"), r.Tool.Version, paint(ansiDim, r.Path))
	fmt.Fprintf(bw, "%s\n", r.Profile.Summary())
	if r.Config != "" {
		fmt.Fprintf(bw, "%s\n", paint(ansiDim, "config: "+r.Config))
	}
	fmt.Fprintln(bw)

	if len(r.Diagnostics) == 0 {
		fmt.Fprintln(bw, "No findings.")
	}
	titleW, locW := 0, 0
	for _, d := range r.Diagnostics {
		titleW = max(titleW, width(d.Title))
		locW = max(locW, width(d.Location()))
	}
	for _, d := range r.Diagnostics {
		sym, color := Symbol(d.Severity)
		line := fmt.Sprintf("%s %s  %s  %s", paint(color, sym), pad(d.Title, titleW), pad(d.Location(), locW), paint(ansiDim, d.ID))
		fmt.Fprintln(bw, strings.TrimRight(line, " "))
		if !o.Verbose {
			continue
		}
		if d.Description != "" {
			fmt.Fprintf(bw, "    %s\n", d.Description)
		}
		if d.Recommendation != "" {
			fmt.Fprintf(bw, "    %s %s\n", paint(ansiBold, "fix:"), d.Recommendation)
		}
	}
	for _, ce := range r.CheckErrors {
		fmt.Fprintf(bw, "%s check %s failed: %s\n", paint(ansiRed, "!"), ce.Check, ce.Error)
	}
	fmt.Fprintln(bw)
	fmt.Fprintln(bw, SummaryLine(r))
	return bw.Flush()
}

// SummaryLine renders the footer, for example
// "Health 91/100 (A) · 3 info · 3 warn · 0 error · 12 files in 4ms".
func SummaryLine(r *diag.Report) string {
	s := r.Summary
	return fmt.Sprintf("Health %d/100 (%s) · %d info · %d warn · %d error · %d files in %dms",
		s.Score, s.Grade, s.Info, s.Warn, s.Error, r.Stats.Files, r.DurationMS)
}

func width(s string) int { return utf8.RuneCountInString(s) }

func pad(s string, w int) string {
	if n := w - width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

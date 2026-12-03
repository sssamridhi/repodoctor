package report

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

// MarkdownMarker is an invisible line at the top of Markdown reports. The
// GitHub Action uses it to find and update its earlier pull request comment
// instead of adding a new one on every push.
const MarkdownMarker = "<!-- repodoctor-report -->"

// WriteMarkdown renders the report as GitHub-flavored Markdown for pull
// request comments and job summaries: problems in a table, passing checks
// folded away.
func WriteMarkdown(w io.Writer, r *diag.Report) error {
	bw := bufio.NewWriter(w)
	s := r.Summary
	fmt.Fprintln(bw, MarkdownMarker)
	fmt.Fprintf(bw, "## %s RepoDoctor: %d/100 (%s)\n\n", gradeEmoji(s.Grade), s.Score, s.Grade)

	fmt.Fprintf(bw, "**%d** %s · **%d** %s · %d info · %d files scanned",
		s.Error, plural(s.Error, "error", "errors"), s.Warn, plural(s.Warn, "warning", "warnings"), s.Info, r.Stats.Files)
	if p := r.Profile.Summary(); p != "" {
		fmt.Fprintf(bw, " · %s", mdEscape(p))
	}
	fmt.Fprint(bw, "\n\n")

	var problems, passing []diag.Diagnostic
	for _, d := range r.Diagnostics {
		if d.Severity >= diag.Warn {
			problems = append(problems, d)
		} else {
			passing = append(passing, d)
		}
	}
	// Errors first, then warnings, keeping report order within each.
	ordered := make([]diag.Diagnostic, 0, len(problems))
	for _, sev := range []diag.Severity{diag.Error, diag.Warn} {
		for _, d := range problems {
			if d.Severity == sev {
				ordered = append(ordered, d)
			}
		}
	}

	if len(ordered) == 0 {
		fmt.Fprint(bw, "No problems found.\n\n")
	} else {
		fmt.Fprintln(bw, "| | Finding | Location | Rule |")
		fmt.Fprintln(bw, "|---|---|---|---|")
		for _, d := range ordered {
			loc := ""
			if d.File != "" {
				loc = "`" + mdCode(d.Location()) + "`"
			}
			title := mdEscape(d.Title)
			if d.Recommendation != "" {
				title += "<br><sub>" + mdEscape(d.Recommendation) + "</sub>"
			}
			fmt.Fprintf(bw, "| %s | %s | %s | `%s` |\n", severityEmoji(d.Severity), title, loc, d.ID)
		}
		fmt.Fprintln(bw)
	}

	if len(passing) > 0 {
		fmt.Fprintf(bw, "<details><summary>%d passing %s and facts</summary>\n\n", len(passing), plural(len(passing), "check", "checks"))
		for _, d := range passing {
			line := "- " + mdEscape(d.Title)
			if d.File != "" {
				line += " (`" + mdCode(d.Location()) + "`)"
			}
			fmt.Fprintln(bw, line)
		}
		fmt.Fprint(bw, "\n</details>\n\n")
	}
	for _, ce := range r.CheckErrors {
		fmt.Fprintf(bw, "> [!WARNING]\n> Check `%s` failed: %s\n\n", ce.Check, mdEscape(ce.Error))
	}
	fmt.Fprintf(bw, "<sub>[RepoDoctor](%s) %s</sub>\n", InformationURI, mdEscape(r.Tool.Version))
	return bw.Flush()
}

func severityEmoji(s diag.Severity) string {
	switch s {
	case diag.Error:
		return "❌"
	case diag.Warn:
		return "⚠️"
	default:
		return "✅"
	}
}

func gradeEmoji(grade string) string {
	switch grade {
	case "A":
		return "🟢"
	case "B", "C":
		return "🟡"
	default:
		return "🔴"
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// mdEscape neutralizes characters that would break a table cell or turn
// text into markup: pipes, angle brackets, backticks and newlines.
var mdReplacer = strings.NewReplacer(
	"|", `\|`, "<", "&lt;", ">", "&gt;", "`", "'", "\r", "", "\n", " ",
	"*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
)

func mdEscape(s string) string { return mdReplacer.Replace(s) }

// mdCode prepares text for an inline code span inside a table cell.
func mdCode(s string) string {
	return strings.NewReplacer("`", "'", "|", `\|`, "\n", " ").Replace(s)
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/github"
	"github.com/sssamridhi/repodoctor/internal/history"
	"github.com/sssamridhi/repodoctor/internal/report"
)

func addDBFlag(f *pflag.FlagSet, db *string) {
	f.StringVar(db, "db", "", "history database (default: $"+history.EnvDB+" or history.db in the user config directory)")
}

// localKey identifies a local directory in the history database: its
// absolute, slash-separated path with an upper-case drive letter.
func localKey(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	abs = filepath.ToSlash(filepath.Clean(abs))
	if len(abs) >= 2 && abs[1] == ':' {
		abs = strings.ToUpper(abs[:1]) + abs[1:]
	}
	return abs
}

// remoteKey identifies a GitHub repository in the history database.
func remoteKey(fullName string) string { return "github.com/" + strings.ToLower(fullName) }

// resolveKey maps a history/report argument to a key: an existing
// directory, else an owner/repo or GitHub URL, else a path that may no
// longer exist.
func resolveKey(arg string) string {
	if arg == "" {
		arg = "."
	}
	if fi, err := os.Stat(arg); err == nil && fi.IsDir() {
		return localKey(arg)
	}
	if owner, name, err := github.ParseRepo(arg); err == nil {
		return remoteKey(owner + "/" + name)
	}
	return localKey(arg)
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t'\"") {
		return `"` + s + `"`
	}
	return s
}

func openStore(ctx context.Context, path string) (*history.Store, error) {
	if path == "" {
		p, err := history.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	return history.Open(ctx, path)
}

func saveReport(ctx context.Context, db, key string, rep *diag.Report) (int64, error) {
	s, err := openStore(ctx, db)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	return s.Save(ctx, key, rep)
}

type historyOptions struct {
	db     string
	all    bool
	limit  int
	format string
	diff   bool
	from   int64
	to     int64
}

func newHistoryCommand() *cobra.Command {
	var o historyOptions
	cmd := &cobra.Command{
		Use:   "history [path | owner/repo]",
		Short: "List stored scans and compare them",
		Long: `history lists the scans saved with "scan --save" or "github --save",
newest first. With --diff it compares two scans of the same target and
shows which WARN and ERROR findings are new and which were fixed. Without
--from and --to, --diff compares the two most recent scans.`,
		Example: `  repodoctor scan . --save
  repodoctor history
  repodoctor history --diff
  repodoctor history spf13/cobra --diff --from 3 --to 7
  repodoctor history --all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var arg string
			if len(args) == 1 {
				arg = args[0]
			}
			return runHistory(cmd, arg, o)
		},
	}
	f := cmd.Flags()
	addDBFlag(f, &o.db)
	f.BoolVar(&o.all, "all", false, "list scans of every target")
	f.IntVarP(&o.limit, "limit", "n", 20, "show at most this many scans (0 = all)")
	f.StringVarP(&o.format, "format", "f", "table", "output format: table, json")
	f.BoolVar(&o.diff, "diff", false, "compare two scans instead of listing")
	f.Int64Var(&o.from, "from", 0, "older scan ID for --diff")
	f.Int64Var(&o.to, "to", 0, "newer scan ID for --diff")
	return cmd
}

func runHistory(cmd *cobra.Command, arg string, o historyOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if o.format != "table" && o.format != "json" {
		return fail(fmt.Errorf("unknown format %q (want table, json)", o.format))
	}
	if o.all && (o.diff || arg != "") {
		return fail(errors.New("--all lists every target; it cannot be combined with a target or --diff"))
	}
	s, err := openStore(ctx, o.db)
	if err != nil {
		return fail(err)
	}
	defer s.Close()

	key := ""
	if !o.all {
		key = resolveKey(arg)
	}
	out := cmd.OutOrStdout()
	if o.diff {
		return runDiff(ctx, out, s, key, o)
	}

	scans, err := s.List(ctx, key, o.limit)
	if err != nil {
		return fail(err)
	}
	if o.format == "json" {
		if scans == nil {
			scans = []history.Scan{}
		}
		return writeJSON(out, scans)
	}
	if len(scans) == 0 {
		if o.all {
			fmt.Fprintln(out, "No stored scans. Run a scan with --save first.")
		} else {
			fmt.Fprintf(out, "No stored scans of %s. Run a scan with --save first.\n", key)
		}
		return nil
	}
	if !o.all {
		fmt.Fprintf(out, "History of %s\n\n", key)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	header := "ID\tDATE\tCOMMIT\tBRANCH\tSCORE\tGRADE\tERROR\tWARN\tINFO\t"
	if o.all {
		header += "TARGET\t"
	}
	fmt.Fprintln(tw, header)
	for _, sc := range scans {
		line := fmt.Sprintf("%d\t%s\t%s\t%s\t%d\t%s\t%d\t%d\t%d\t",
			sc.ID, sc.StartedAt.Local().Format("2006-01-02 15:04"), dash(shortHash(sc.Commit)), dash(sc.Branch),
			sc.Summary.Score, sc.Summary.Grade, sc.Summary.Error, sc.Summary.Warn, sc.Summary.Info)
		if o.all {
			line += sc.Target + "\t"
		}
		fmt.Fprintln(tw, line)
	}
	return tw.Flush()
}

func runDiff(ctx context.Context, out io.Writer, s *history.Store, key string, o historyOptions) error {
	fromID, toID := o.from, o.to
	if fromID == 0 || toID == 0 {
		scans, err := s.List(ctx, key, 2)
		if err != nil {
			return fail(err)
		}
		switch {
		case fromID == 0 && toID == 0 && len(scans) == 2:
			fromID, toID = scans[1].ID, scans[0].ID
		case fromID == 0 && toID == 0:
			return fail(fmt.Errorf("--diff needs two stored scans of %s, found %d", key, len(scans)))
		default:
			return fail(errors.New("--from and --to must be given together"))
		}
	}
	from, older, err := s.Get(ctx, fromID)
	if err != nil {
		return fail(err)
	}
	to, newer, err := s.Get(ctx, toID)
	if err != nil {
		return fail(err)
	}
	d := history.Compare(older, newer)

	if o.format == "json" {
		if d.New == nil {
			d.New = []diag.Diagnostic{}
		}
		if d.Fixed == nil {
			d.Fixed = []diag.Diagnostic{}
		}
		return writeJSON(out, struct {
			From history.Scan `json:"from"`
			To   history.Scan `json:"to"`
			history.Diff
		}{from, to, d})
	}

	fmt.Fprintf(out, "%s\n", from.Target)
	if from.Target != to.Target {
		fmt.Fprintf(out, "compared with %s\n", to.Target)
	}
	fmt.Fprintf(out, "Scan #%d (%s) -> #%d (%s)\n", from.ID, scanLabel(from), to.ID, scanLabel(to))
	fmt.Fprintf(out, "Health %d -> %d (%+d)\n", from.Summary.Score, to.Summary.Score, d.ScoreDelta)
	writeDiffSection(out, "New", d.New)
	writeDiffSection(out, "Fixed", d.Fixed)
	if len(d.New) == 0 && len(d.Fixed) == 0 {
		fmt.Fprintln(out, "\nNo WARN or ERROR findings changed.")
	}
	return nil
}

func writeDiffSection(out io.Writer, title string, ds []diag.Diagnostic) {
	if len(ds) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s (%d):\n", title, len(ds))
	diag.Sort(ds)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, d := range ds {
		symbol, _ := report.Symbol(d.Severity)
		fmt.Fprintf(tw, "  %s %s\t%s\t%s\n", symbol, d.Title, d.Location(), d.ID)
	}
	tw.Flush()
}

func scanLabel(sc history.Scan) string {
	parts := []string{sc.StartedAt.Local().Format("2006-01-02 15:04")}
	if sc.Commit != "" {
		parts = append(parts, shortHash(sc.Commit))
	}
	return strings.Join(parts, ", ")
}

func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type reportOptions struct {
	db      string
	id      int64
	format  string
	output  string
	verbose bool
	noColor bool
}

func newReportCommand() *cobra.Command {
	var o reportOptions
	cmd := &cobra.Command{
		Use:   "report [path | owner/repo]",
		Short: "Render a stored scan in any output format",
		Long: `report re-renders a scan saved with --save without scanning again: the
most recent scan of the target, or the scan given by --id.`,
		Example: `  repodoctor report --format json
  repodoctor report spf13/cobra --format table --verbose
  repodoctor report --id 12 --output report.json --format json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var arg string
			if len(args) == 1 {
				arg = args[0]
			}
			return runReport(cmd, arg, o)
		},
	}
	f := cmd.Flags()
	addDBFlag(f, &o.db)
	f.Int64Var(&o.id, "id", 0, "scan ID from `repodoctor history` (default: the latest scan of the target)")
	f.StringVarP(&o.format, "format", "f", "table", "output format: "+strings.Join(Formats, ", "))
	f.StringVarP(&o.output, "output", "o", "", "write the report to this file instead of stdout")
	f.BoolVarP(&o.verbose, "verbose", "v", false, "show the description and recommendation under each finding")
	f.BoolVar(&o.noColor, "no-color", false, "disable colors")
	return cmd
}

func runReport(cmd *cobra.Command, arg string, o reportOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	format := strings.ToLower(strings.TrimSpace(o.format))
	if !slices.Contains(Formats, format) {
		return fail(fmt.Errorf("unknown format %q (want %s)", o.format, strings.Join(Formats, ", ")))
	}
	if o.id != 0 && arg != "" {
		return fail(errors.New("give either a target or --id, not both"))
	}
	s, err := openStore(ctx, o.db)
	if err != nil {
		return fail(err)
	}
	defer s.Close()

	var rep *diag.Report
	if o.id != 0 {
		_, rep, err = s.Get(ctx, o.id)
	} else {
		_, rep, err = s.Latest(ctx, resolveKey(arg))
	}
	if err != nil {
		return fail(err)
	}
	var rules []check.Rule
	if format == "sarif" {
		rules = rulesOf(availableChecks(ctx, false, io.Discard))
	}
	stdout := cmd.OutOrStdout()
	if o.output != "" {
		if err := writeFile(o.output, func(w io.Writer) error {
			return render(w, rep, format, report.TableOptions{Verbose: o.verbose}, rules)
		}); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "%s\nReport written to %s\n", report.SummaryLine(rep), o.output)
		return nil
	}
	if err := render(stdout, rep, format, report.TableOptions{Verbose: o.verbose, Color: useColor(stdout, o.noColor)}, rules); err != nil {
		return fail(err)
	}
	return nil
}

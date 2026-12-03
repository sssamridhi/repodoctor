package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/engine"
	"github.com/sssamridhi/repodoctor/internal/hosting"
	"github.com/sssamridhi/repodoctor/internal/report"
	"github.com/sssamridhi/repodoctor/internal/version"
)

// scanOptions holds the flags shared by every command that runs a scan.
type scanOptions struct {
	format    string
	output    string
	failOn    string
	jobs      int
	only      []string
	skip      []string
	verbose   bool
	noColor   bool
	timeout   time.Duration
	config    string
	noConfig  bool
	noGit     bool
	save      bool
	db        string
	noPlugins bool
	online    bool
}

// target is what a scan runs against.
type target struct {
	// root is the directory to scan.
	root string
	// display replaces the temporary directory in reports for remote scans.
	display string
	// remote is hosting metadata for remote scans.
	remote *hosting.Metadata
	// key identifies the target in the history database.
	key string
}

// Formats lists the supported --format values.
var Formats = []string{"table", "json", "sarif", "markdown"}

func addScanFlags(f *pflag.FlagSet, o *scanOptions) {
	f.StringVarP(&o.format, "format", "f", "table", "output format: "+strings.Join(Formats, ", "))
	f.StringVarP(&o.output, "output", "o", "", "write the report to this file instead of stdout")
	f.StringVar(&o.failOn, "fail-on", "error", `exit 1 when findings reach this severity: "error", "warn", "info" or "never"`)
	f.IntVarP(&o.jobs, "jobs", "j", 0, "checks to run concurrently (default: number of CPUs)")
	f.StringSliceVar(&o.only, "only", nil, "run only these checks (comma-separated IDs)")
	f.StringSliceVar(&o.skip, "skip", nil, "skip these checks (comma-separated IDs)")
	f.BoolVarP(&o.verbose, "verbose", "v", false, "show the description and recommendation under each finding")
	f.BoolVar(&o.noColor, "no-color", false, "disable colors (NO_COLOR in the environment does the same)")
	f.DurationVar(&o.timeout, "timeout", 0, "abort after this duration, e.g. 30s (0 = no limit)")
	f.StringVarP(&o.config, "config", "c", "", "configuration file (default: .repodoctor.yml in the scanned directory)")
	f.BoolVar(&o.noConfig, "no-config", false, "ignore any .repodoctor.yml")
	f.BoolVar(&o.save, "save", false, "store the report in the history database")
	f.BoolVar(&o.online, "online", false, "allow network lookups: dependency vulnerabilities on OSV.dev")
	f.BoolVar(&o.noPlugins, "no-plugins", false, "do not run "+pluginGlob+" plugins found on PATH")
	addDBFlag(f, &o.db)
}

func newScanCommand() *cobra.Command {
	var o scanOptions
	cmd := &cobra.Command{
		Use:   "scan [path]",
		Short: "Scan a local repository and report its health",
		Long: `Scan walks the repository once, detects what it is built with, runs every
enabled check concurrently and prints the findings with a health score.

Exit codes: 0 no findings at or above --fail-on, 1 findings at or above
--fail-on, 2 the scan could not run.`,
		Example: `  repodoctor scan .
  repodoctor scan ../api --format json --output report.json
  repodoctor scan . --only docker,env --fail-on warn
  repodoctor scan . --verbose`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := "."
			if len(args) == 1 {
				root = args[0]
			}
			ctx, cancel := scanContext(cmd, o)
			defer cancel()
			return runScan(ctx, cmd, o, target{root: root, key: localKey(root)})
		},
	}
	addScanFlags(cmd.Flags(), &o)
	cmd.Flags().BoolVar(&o.noGit, "no-git", false, "do not ask git for tracked files and history")
	return cmd
}

// scanContext applies --timeout to the command's context.
func scanContext(cmd *cobra.Command, o scanOptions) (context.Context, context.CancelFunc) {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if o.timeout > 0 {
		return context.WithTimeout(ctx, o.timeout)
	}
	return context.WithCancel(ctx)
}

// runScan scans t, renders the report and maps findings to the exit code.
func runScan(ctx context.Context, cmd *cobra.Command, o scanOptions, t target) error {
	format := strings.ToLower(strings.TrimSpace(o.format))
	if !slices.Contains(Formats, format) {
		return fail(fmt.Errorf("unknown format %q (want %s)", o.format, strings.Join(Formats, ", ")))
	}
	cfg, err := loadConfig(t.root, o)
	if err != nil {
		return fail(err)
	}
	// Command-line flags win over the configuration file.
	flags := cmd.Flags()
	failOnValue := o.failOn
	if !flags.Changed("fail-on") && cfg.FailOn != "" {
		failOnValue = cfg.FailOn
	}
	only, skip := o.only, o.skip
	if !flags.Changed("only") {
		only = cfg.Checks.Only
	}
	if !flags.Changed("skip") {
		skip = cfg.Checks.Skip
	}
	failOn, failEnabled, err := parseFailOn(failOnValue)
	if err != nil {
		return fail(err)
	}
	available := availableChecks(ctx, o.noPlugins, cmd.ErrOrStderr())
	rules := rulesOf(available)
	reg, err := check.NewRegistry(available...)
	if err != nil {
		return fail(err)
	}
	selected, err := reg.Select(only, skip)
	if err != nil {
		return fail(err)
	}
	if t.remote != nil && !containsFold(only, "git") {
		// A downloaded tarball has no git history, so the git check would
		// only say "not a repository". The remote check covers activity.
		selected = slices.DeleteFunc(selected, func(c check.Check) bool { return c.ID() == "git" })
	}

	rep, err := engine.Scan(ctx, t.root, engine.Options{
		Checks:  selected,
		Jobs:    o.jobs,
		Version: version.Version,
		Config:  cfg,
		Git:     !o.noGit && t.remote == nil,
		Remote:  t.remote,
		Online:  o.online,
	})
	if err != nil {
		return fail(contextError(err, o.timeout))
	}
	if t.display != "" {
		rep.Path = t.display
		if cfg.Path != "" {
			rep.Config = ".repodoctor.yml (from the repository)"
		}
	}

	if o.save {
		id, err := saveReport(ctx, o.db, t.key, rep)
		if err != nil {
			return fail(err)
		}
		defer fmt.Fprintf(cmd.ErrOrStderr(), "Saved as scan #%d (repodoctor history %s)\n", id, quoteArg(t.key))
	}

	stdout := cmd.OutOrStdout()
	if o.output != "" {
		err := writeFile(o.output, func(w io.Writer) error {
			return render(w, rep, format, report.TableOptions{Verbose: o.verbose}, rules)
		})
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "%s\nReport written to %s\n", report.SummaryLine(rep), o.output)
	} else {
		opts := report.TableOptions{Verbose: o.verbose, Color: useColor(stdout, o.noColor)}
		if err := render(stdout, rep, format, opts, rules); err != nil {
			return fail(err)
		}
	}

	if failEnabled && rep.CountAtLeast(failOn) > 0 {
		return &ExitError{Code: ExitFindings}
	}
	return nil
}

// contextError turns context errors into messages a user understands.
func contextError(err error, timeout time.Duration) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("timed out after %s", timeout)
	case errors.Is(err, context.Canceled):
		return errors.New("cancelled")
	}
	return err
}

func containsFold(list []string, want string) bool {
	for _, item := range list {
		for _, id := range strings.Split(item, ",") {
			if strings.EqualFold(strings.TrimSpace(id), want) {
				return true
			}
		}
	}
	return false
}

// render writes rep in format. rules feed SARIF rule metadata.
func render(w io.Writer, rep *diag.Report, format string, opts report.TableOptions, rules []check.Rule) error {
	switch format {
	case "json":
		return report.WriteJSON(w, rep)
	case "sarif":
		return report.WriteSARIF(w, rep, rules)
	case "markdown":
		return report.WriteMarkdown(w, rep)
	}
	return report.WriteTable(w, rep, opts)
}

// parseFailOn returns the threshold severity and whether a threshold is
// enabled at all ("never" disables it).
func parseFailOn(s string) (diag.Severity, bool, error) {
	if strings.EqualFold(strings.TrimSpace(s), "never") {
		return 0, false, nil
	}
	sev, err := diag.ParseSeverity(s)
	if err != nil {
		return 0, false, fmt.Errorf("--fail-on: %w (or \"never\")", err)
	}
	return sev, true, nil
}

// writeFile creates path, runs fn on it and reports close errors too.
func writeFile(path string, fn func(io.Writer) error) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	return fn(f)
}

// useColor decides whether to emit ANSI colors: never when disabled or
// NO_COLOR is set, always when FORCE_COLOR is set, otherwise only when
// writing to a terminal.
func useColor(w io.Writer, disabled bool) bool {
	if disabled {
		return false
	}
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if v := os.Getenv("FORCE_COLOR"); v != "" && v != "0" {
		return true
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// loadConfig returns the configuration for a scan: the file named by
// --config, else .repodoctor.yml in the scanned directory, else defaults.
func loadConfig(root string, o scanOptions) (*config.Config, error) {
	switch {
	case o.noConfig:
		return config.Default(), nil
	case o.config != "":
		return config.Load(o.config)
	default:
		return config.Find(root)
	}
}

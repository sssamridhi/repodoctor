// Package cli wires the Cobra command tree and maps errors to exit codes.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// Exit codes are part of the CLI contract used by CI pipelines.
const (
	// ExitOK means the scan ran and found nothing at or above --fail-on.
	ExitOK = 0
	// ExitFindings means the scan ran and found something at or above
	// --fail-on.
	ExitFindings = 1
	// ExitFailure means the scan could not run: bad path, unknown check,
	// usage error.
	ExitFailure = 2
)

// ExitError carries an exit code through Cobra's error return.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

// Unwrap exposes the wrapped error to errors.Is and errors.As.
func (e *ExitError) Unwrap() error { return e.Err }

func fail(err error) error { return &ExitError{Code: ExitFailure, Err: err} }

// NewRootCommand builds the command tree. stdout and stderr are injectable
// for tests.
func NewRootCommand(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "repodoctor",
		Short: "Diagnose the health of a repository",
		Long: `RepoDoctor analyzes a repository and reports what it is built with, which
conventional files are missing and which configuration mistakes it contains.`,
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.AddCommand(newScanCommand(), newGitHubCommand(), newHistoryCommand(), newReportCommand(), newChecksCommand(), newVersionCommand())
	return root
}

// Execute runs the CLI with the given arguments and returns the process
// exit code. Errors are printed to stderr.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := NewRootCommand(stdout, stderr)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		if ee.Err != nil {
			fmt.Fprintf(stderr, "repodoctor: %v\n", ee.Err)
		}
		return ee.Code
	}
	fmt.Fprintf(stderr, "repodoctor: %v\n", err)
	return ExitFailure
}

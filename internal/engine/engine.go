// Package engine orchestrates a scan: build the file index, detect the
// profile, run the checks concurrently and assemble the report.
package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/hosting"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// ToolName is reported in every scan.
const ToolName = "repodoctor"

// Options configures a scan.
type Options struct {
	// Checks to run, in report order.
	Checks []check.Check
	// Jobs bounds how many checks run at once. Zero means runtime.NumCPU().
	Jobs int
	// Index tunes the file walk.
	Index repo.Options
	// Version is recorded in the report.
	Version string
	// Config is the repository configuration; nil means defaults.
	Config *config.Config
	// Git enables asking git for tracked files and history statistics.
	Git bool
	// GitRunner overrides how git is invoked (tests). Nil runs git.
	GitRunner gitinfo.Runner
	// Remote is hosting metadata for remote scans; nil for local scans.
	Remote *hosting.Metadata
	// Online lets checks use network services.
	Online bool
}

// Scan analyzes the directory at root and returns the report. The only
// errors are ones that prevent the scan from running at all (missing path,
// cancelled context); a failing check is recorded in the report instead.
func Scan(ctx context.Context, root string, opts Options) (*diag.Report, error) {
	start := time.Now()
	idxOpts := opts.Index
	if opts.Config != nil && len(opts.Config.IgnorePaths) > 0 && idxOpts.Exclude == nil {
		idxOpts.Exclude = opts.Config.Excluded
	}
	ix, err := repo.Build(ctx, root, idxOpts)
	if err != nil {
		return nil, err
	}
	rc := check.NewContext(ix)
	rc.Config = opts.Config
	rc.Remote = opts.Remote
	rc.Online = opts.Online
	if opts.Git {
		// Any failure (no git, not a repository) just means no git data.
		if info, err := gitinfo.Load(ctx, ix.Root(), opts.GitRunner); err == nil {
			rc.Git = info
		}
	}
	profile := rc.Profile

	jobs := opts.Jobs
	if jobs <= 0 {
		jobs = runtime.NumCPU()
	}
	diags, cerrs := runChecks(ctx, opts.Checks, rc, jobs)
	diags = slices.DeleteFunc(diags, func(d diag.Diagnostic) bool { return opts.Config.RuleDisabled(d.ID) })
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(opts.Checks))
	for _, c := range opts.Checks {
		ids = append(ids, c.ID())
	}
	rep := &diag.Report{
		Tool:        diag.Tool{Name: ToolName, Version: opts.Version},
		Path:        ix.Root(),
		StartedAt:   start.UTC(),
		DurationMS:  time.Since(start).Milliseconds(),
		Profile:     profile,
		Stats:       ix.Stats(),
		Checks:      ids,
		Diagnostics: diags,
		CheckErrors: cerrs,
		Summary:     diag.Summarize(diags),
	}
	if rc.Git != nil {
		s := rc.Git.Summary
		rep.Git = &s
	}
	if opts.Config != nil {
		rep.Config = opts.Config.Path
	}
	rep.Remote = opts.Remote
	return rep, nil
}

type result struct {
	diags []diag.Diagnostic
	err   error
}

// runChecks executes checks in a bounded worker pool. Results are written
// to per-check slots, so no lock is needed and the output order never
// depends on scheduling.
func runChecks(ctx context.Context, checks []check.Check, rc *check.Context, jobs int) ([]diag.Diagnostic, []diag.CheckError) {
	results := make([]result, len(checks))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i, c := range checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[i] = result{err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			results[i] = runOne(ctx, c, rc)
		}()
	}
	wg.Wait()

	diags := make([]diag.Diagnostic, 0)
	var cerrs []diag.CheckError
	for i, c := range checks {
		res := results[i]
		if res.err != nil {
			cerrs = append(cerrs, diag.CheckError{Check: c.ID(), Error: res.err.Error()})
		}
		ds := normalize(c, res.diags, &cerrs)
		diag.Sort(ds)
		diags = append(diags, ds...)
	}
	return diags, cerrs
}

// runOne runs a single check, turning a panic into an error so one buggy
// check cannot take the whole scan down.
func runOne(ctx context.Context, c check.Check, rc *check.Context) (res result) {
	defer func() {
		if r := recover(); r != nil {
			res = result{err: fmt.Errorf("panic: %v", r)}
		}
	}()
	ds, err := c.Run(ctx, rc)
	return result{diags: ds, err: err}
}

// normalize cleans file paths and drops diagnostics whose rule the check
// never declared, recording each as a check error so the bug is visible.
func normalize(c check.Check, ds []diag.Diagnostic, cerrs *[]diag.CheckError) []diag.Diagnostic {
	declared := map[string]bool{}
	for _, r := range c.Rules() {
		declared[r.ID] = true
	}
	out := make([]diag.Diagnostic, 0, len(ds))
	for _, d := range ds {
		if !declared[d.ID] {
			*cerrs = append(*cerrs, diag.CheckError{
				Check: c.ID(),
				Error: fmt.Sprintf("emitted undeclared rule %q", d.ID),
			})
			continue
		}
		d.File = strings.TrimPrefix(filepath.ToSlash(d.File), "./")
		d.Line = max(0, d.Line)
		out = append(out, d)
	}
	return out
}

// Package vulns looks up pinned dependencies in the OSV.dev vulnerability
// database. It needs the network, so it runs only with --online.
package vulns

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/deps"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/osv"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// EnvURL overrides the OSV.dev API base URL, for mirrors and tests.
const EnvURL = "REPODOCTOR_OSV_URL"

// Rules emitted by this check.
var (
	RuleVulnerable = check.Rule{
		ID: "vulns.vulnerable", Severity: diag.Error,
		Summary: "Dependency version with known vulnerabilities",
	}
	RuleSummary = check.Rule{
		ID: "vulns.summary", Severity: diag.Info,
		Summary: "Dependencies checked against OSV.dev",
	}
	RuleUnparsable = check.Rule{
		ID: "vulns.unparsable", Severity: diag.Warn,
		Summary: "Lockfile could not be read",
	}
)

// maxListed caps how many vulnerabilities are spelled out per package.
const maxListed = 5

// Check implements check.Check.
type Check struct {
	// Client queries OSV.dev; nil uses the public API (or $REPODOCTOR_OSV_URL).
	Client *osv.Client
}

// New returns the vulns check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "vulns" }

// Description implements check.Check.
func (Check) Description() string {
	return "Looks up go.mod, package-lock.json, requirements.txt and Cargo.lock versions on OSV.dev; needs --online"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{RuleVulnerable, RuleSummary, RuleUnparsable}
}

// Run implements check.Check.
func (c Check) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	if !rc.Online {
		return nil, nil
	}
	lockfiles := rc.Index.Match(func(f repo.File) bool {
		return deps.Supported(f.Path) && rc.Committable(f.Path)
	})
	if len(lockfiles) == 0 {
		return nil, nil
	}

	var out []diag.Diagnostic
	var pkgs []deps.Package
	for _, f := range lockfiles {
		data, err := rc.Index.Read(f.Path)
		if err == nil {
			var parsed []deps.Package
			parsed, err = deps.Parse(f.Path, data)
			pkgs = append(pkgs, parsed...)
		}
		if err != nil {
			out = append(out, RuleUnparsable.Diag(diag.Diagnostic{
				Title:          "Cannot read " + f.Base(),
				Description:    err.Error(),
				File:           f.Path,
				Recommendation: "Regenerate the lockfile with the package manager.",
			}))
		}
	}
	if len(pkgs) == 0 {
		return out, nil
	}

	client := c.Client
	if client == nil {
		client = &osv.Client{BaseURL: os.Getenv(EnvURL)}
	}
	// Query each distinct package version once, even if several lockfiles
	// pin it.
	queryIndex := map[osv.Query]int{}
	var queries []osv.Query
	for _, p := range pkgs {
		q := osv.Query{Ecosystem: p.Ecosystem, Name: p.Name, Version: p.Version}
		if _, ok := queryIndex[q]; !ok {
			queryIndex[q] = len(queries)
			queries = append(queries, q)
		}
	}
	ids, err := client.QueryBatch(ctx, queries)
	if err != nil {
		return out, fmt.Errorf("query OSV.dev: %w", err)
	}
	var unique []string
	seen := map[string]bool{}
	for _, list := range ids {
		for _, id := range list {
			if !seen[id] {
				seen[id] = true
				unique = append(unique, id)
			}
		}
	}
	details, err := client.Vulns(ctx, unique)
	if err != nil {
		return out, fmt.Errorf("fetch vulnerability details: %w", err)
	}

	vulnerable := 0
	for _, p := range pkgs {
		list := ids[queryIndex[osv.Query{Ecosystem: p.Ecosystem, Name: p.Name, Version: p.Version}]]
		if len(list) == 0 {
			continue
		}
		vulnerable++
		out = append(out, finding(p, list, details))
	}
	files := make([]string, 0, len(lockfiles))
	for _, f := range lockfiles {
		files = append(files, f.Path)
	}
	title := fmt.Sprintf("%d %s checked, none with known vulnerabilities", len(pkgs), plural(len(pkgs), "dependency", "dependencies"))
	if vulnerable > 0 {
		title = fmt.Sprintf("%d %s checked, %d vulnerable", len(pkgs), plural(len(pkgs), "dependency", "dependencies"), vulnerable)
	}
	out = append(out, RuleSummary.Diag(diag.Diagnostic{
		Title:       title,
		Description: "Checked against OSV.dev: " + strings.Join(files, ", ") + ".",
	}))
	return out, nil
}

// distinct drops records that describe the same vulnerability as an
// earlier one: databases republish each other's advisories (a PYSEC entry
// aliasing a GHSA entry, both naming the same CVE).
func distinct(ids []string, details map[string]*osv.Vuln) []string {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		v := details[id]
		if v == nil || seen[id] || slices.ContainsFunc(v.Aliases, func(a string) bool { return seen[a] }) {
			continue
		}
		seen[id] = true
		for _, a := range v.Aliases {
			seen[a] = true
		}
		out = append(out, id)
	}
	return out
}

// finding builds the diagnostic for one vulnerable package.
func finding(p deps.Package, ids []string, details map[string]*osv.Vuln) diag.Diagnostic {
	ids = distinct(ids, details)
	var lines []string
	fix, unfixed := "", 0
	for i, id := range ids {
		v := details[id]
		if v == nil {
			continue
		}
		if i < maxListed {
			label := id
			if cve := v.Alias(); cve != "" && cve != id {
				label += " (" + cve + ")"
			}
			if sev := v.DatabaseSpecific.Severity; sev != "" {
				label += " [" + strings.ToLower(sev) + "]"
			}
			lines = append(lines, label+": "+v.Title())
		}
		f := v.FixedIn(p.Ecosystem, p.Name, p.Version)
		if f == "" {
			unfixed++
		} else if fix == "" || osv.CompareVersions(f, fix) > 0 {
			fix = f
		}
	}
	if extra := len(ids) - maxListed; extra > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", extra))
	}

	title := fmt.Sprintf("%s %s has %d known vulnerabilities", p.Name, p.Version, len(ids))
	if len(ids) == 1 {
		title = fmt.Sprintf("%s %s has a known vulnerability (%s)", p.Name, p.Version, ids[0])
	}
	var rec string
	switch {
	case fix != "" && unfixed == 0:
		rec = fmt.Sprintf("Upgrade %s to %s or later.", p.Name, fix)
	case fix != "":
		rec = fmt.Sprintf("Upgrade %s to %s or later; %d of the vulnerabilities have no fixed release yet, so check whether they affect you.", p.Name, fix, unfixed)
	default:
		rec = fmt.Sprintf("No fixed release is known; check whether the vulnerability affects your use of %s, or replace it.", p.Name)
	}
	return RuleVulnerable.Diag(diag.Diagnostic{
		Title:          title,
		Description:    strings.Join(lines, "; ") + ". Details: https://osv.dev/vulnerability/" + ids[0],
		File:           p.File,
		Line:           p.Line,
		Recommendation: rec,
	})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Package check defines the interface every scanner implements and the
// registry that resolves which checks run.
package check

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitignore"
	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/hosting"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Context is what a check gets to look at. It is shared between checks
// running concurrently and must not be mutated.
type Context struct {
	// Root is the absolute path of the scanned directory.
	Root string
	// Index is the immutable file index.
	Index *repo.Index
	// Profile holds the detected languages, package managers and manifests.
	Profile repo.Profile
	// Ignores holds every .gitignore in the tree. Nil means no ignore
	// rules are known; use Ignored rather than reading it directly.
	Ignores *gitignore.Stack
	// Git holds tracked files and history statistics, or nil when the
	// directory is not a git work tree or git is unavailable.
	Git *gitinfo.Info
	// Config is the repository configuration. Nil means defaults; its
	// methods are safe to call on nil.
	Config *config.Config
	// Remote is the hosting service's view of the repository for remote
	// scans (repodoctor github), nil for local scans.
	Remote *hosting.Metadata
	// Online allows checks to call network services (--online). Checks
	// that need the network produce nothing when it is false.
	Online bool
}

// Rule describes one kind of finding a check can emit. Rules have a fixed
// severity; a check that wants to report the same situation at two
// severities declares two rules.
type Rule struct {
	// ID is "<check>.<rule>", e.g. "docker.root-user".
	ID       string
	Severity diag.Severity
	// Summary is a generic one-line description used by `repodoctor checks`
	// and, later, SARIF rule metadata.
	Summary string
}

// Diag stamps the rule's ID and severity onto d and returns it.
func (r Rule) Diag(d diag.Diagnostic) diag.Diagnostic {
	d.ID = r.ID
	d.Severity = r.Severity
	return d
}

// Check is implemented by every scanner.
type Check interface {
	// ID is a stable lowercase slug ("docker", "env"). It is used by
	// --only / --skip and prefixes every rule ID the check emits.
	ID() string
	// Description is one sentence shown by `repodoctor checks`.
	Description() string
	// Rules declares every rule this check may emit. The engine drops
	// diagnostics whose ID is not declared and reports the bug.
	Rules() []Rule
	// Run inspects the repository and returns zero or more diagnostics. It
	// must be safe to call concurrently with other checks, should honor
	// ctx for long work, and must not mutate rc. Returning an error marks
	// the check as failed; any diagnostics returned alongside are kept.
	Run(ctx context.Context, rc *Context) ([]diag.Diagnostic, error)
}

var (
	idPattern     = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	ruleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z][a-z0-9-]*$`)
)

// Registry holds the checks available to a scan, validated at construction.
type Registry struct {
	checks []Check
	byID   map[string]Check
}

// NewRegistry validates the checks and their rules and returns a registry.
// Registration order is preserved and determines report order.
func NewRegistry(checks ...Check) (*Registry, error) {
	r := &Registry{byID: make(map[string]Check, len(checks))}
	owners := map[string]string{}
	for _, c := range checks {
		id := c.ID()
		if !idPattern.MatchString(id) {
			return nil, fmt.Errorf("check %q: id must match %s", id, idPattern)
		}
		if _, dup := r.byID[id]; dup {
			return nil, fmt.Errorf("check %q registered twice", id)
		}
		if strings.TrimSpace(c.Description()) == "" {
			return nil, fmt.Errorf("check %q: empty description", id)
		}
		rules := c.Rules()
		if len(rules) == 0 {
			return nil, fmt.Errorf("check %q: declares no rules", id)
		}
		for _, rule := range rules {
			if !ruleIDPattern.MatchString(rule.ID) || !strings.HasPrefix(rule.ID, id+".") {
				return nil, fmt.Errorf("check %q: rule %q must be named %s.<rule>", id, rule.ID, id)
			}
			if prev, dup := owners[rule.ID]; dup {
				return nil, fmt.Errorf("rule %q declared by both %q and %q", rule.ID, prev, id)
			}
			if strings.TrimSpace(rule.Summary) == "" {
				return nil, fmt.Errorf("rule %q: empty summary", rule.ID)
			}
			if _, err := rule.Severity.MarshalText(); err != nil {
				return nil, fmt.Errorf("rule %q: %w", rule.ID, err)
			}
			owners[rule.ID] = id
		}
		r.checks = append(r.checks, c)
		r.byID[id] = c
	}
	return r, nil
}

// All returns the checks in registration order.
func (r *Registry) All() []Check { return slices.Clone(r.checks) }

// Get looks a check up by ID.
func (r *Registry) Get(id string) (Check, bool) {
	c, ok := r.byID[id]
	return c, ok
}

// Select applies --only and --skip. IDs are case-insensitive; unknown IDs
// are an error so that a typo never silently disables a check.
func (r *Registry) Select(only, skip []string) ([]Check, error) {
	onlySet, err := r.toSet(only)
	if err != nil {
		return nil, err
	}
	skipSet, err := r.toSet(skip)
	if err != nil {
		return nil, err
	}
	var out []Check
	for _, c := range r.checks {
		if len(onlySet) > 0 && !onlySet[c.ID()] {
			continue
		}
		if skipSet[c.ID()] {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("no checks selected")
	}
	return out, nil
}

func (r *Registry) toSet(ids []string) (map[string]bool, error) {
	set := map[string]bool{}
	for _, raw := range ids {
		for _, id := range strings.Split(raw, ",") {
			id = strings.ToLower(strings.TrimSpace(id))
			if id == "" {
				continue
			}
			if _, ok := r.byID[id]; !ok {
				return nil, fmt.Errorf("unknown check %q (available: %s)", id, strings.Join(r.ids(), ", "))
			}
			set[id] = true
		}
	}
	return set, nil
}

func (r *Registry) ids() []string {
	ids := make([]string, 0, len(r.checks))
	for _, c := range r.checks {
		ids = append(ids, c.ID())
	}
	return ids
}

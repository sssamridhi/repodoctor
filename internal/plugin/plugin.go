// Package plugin runs external checks: executables named
// "repodoctor-check-<id>" found on PATH, speaking JSON over stdin and
// stdout. A plugin is adapted to check.Check, so the engine runs it
// concurrently with the built-in checks and validates its output the same
// way.
//
// Protocol version 1:
//
//	repodoctor-check-<id> describe
//	  stdout: {"protocol":1,"id":"<id>","description":"...",
//	           "rules":[{"id":"<id>.<rule>","severity":"warn","summary":"..."}]}
//
//	repodoctor-check-<id> run
//	  stdin:  {"protocol":1,"root":"/abs/path","files":[{"path":"a/b.go","size":12,"ignored":false}],
//	           "profile":{...},"git":{...},"remote":{...}}
//	  stdout: {"diagnostics":[{"id":"<id>.<rule>","title":"...","description":"...",
//	           "file":"a/b.go","line":3,"recommendation":"..."}]}
//
// A non-zero exit status marks the check as failed, with stderr as the
// reason. Severities come from the declared rules; a severity in a
// diagnostic is ignored.
package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/gitinfo"
	"github.com/sssamridhi/repodoctor/internal/hosting"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Prefix is the executable name prefix that marks a plugin.
const Prefix = "repodoctor-check-"

// Protocol is the protocol version this RepoDoctor speaks.
const Protocol = 1

// Limits on plugin processes.
const (
	DescribeTimeout = 10 * time.Second
	RunTimeout      = 2 * time.Minute
	maxOutput       = 32 << 20
	maxStderr       = 2 << 10
)

// Plugin is an external check. It implements check.Check.
type Plugin struct {
	id          string
	description string
	rules       []check.Rule
	path        string
	// Timeout bounds one run; zero means RunTimeout.
	Timeout time.Duration
}

var _ check.Check = (*Plugin)(nil)

// ID implements check.Check.
func (p *Plugin) ID() string { return p.id }

// Description implements check.Check.
func (p *Plugin) Description() string { return p.description + " (plugin)" }

// Rules implements check.Check.
func (p *Plugin) Rules() []check.Rule { return p.rules }

// Path is the plugin executable.
func (p *Plugin) Path() string { return p.path }

type describeOutput struct {
	Protocol    int    `json:"protocol"`
	ID          string `json:"id"`
	Description string `json:"description"`
	Rules       []struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
	} `json:"rules"`
}

// Load asks the executable at path to describe itself.
func Load(ctx context.Context, path string) (*Plugin, error) {
	id := idFromName(filepath.Base(path))
	if id == "" {
		return nil, fmt.Errorf("plugin %s: name must start with %s", path, Prefix)
	}
	ctx, cancel := context.WithTimeout(ctx, DescribeTimeout)
	defer cancel()
	out, err := execute(ctx, path, "", nil, "describe")
	if err != nil {
		return nil, fmt.Errorf("plugin %s: describe: %w", id, err)
	}
	var d describeOutput
	if err := json.Unmarshal(out, &d); err != nil {
		return nil, fmt.Errorf("plugin %s: describe returned invalid JSON: %w", id, err)
	}
	if d.Protocol != Protocol {
		return nil, fmt.Errorf("plugin %s: speaks protocol %d, this repodoctor speaks %d", id, d.Protocol, Protocol)
	}
	if d.ID != id {
		return nil, fmt.Errorf("plugin %s: describes itself as %q; the id must match the executable name", id, d.ID)
	}
	p := &Plugin{id: id, description: strings.TrimSpace(d.Description), path: path}
	for _, r := range d.Rules {
		sev, err := diag.ParseSeverity(r.Severity)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: rule %s: %w", id, r.ID, err)
		}
		p.rules = append(p.rules, check.Rule{ID: r.ID, Severity: sev, Summary: r.Summary})
	}
	// Reuse the registry's validation so a bad plugin fails here, alone,
	// rather than taking every other check down with it.
	if _, err := check.NewRegistry(p); err != nil {
		return nil, fmt.Errorf("plugin %s: %w", id, err)
	}
	return p, nil
}

// Discover loads every plugin found in the directories of pathList (a
// PATH-style list). The first executable for an ID wins, like command
// lookup. Plugins that fail to load are returned as errors and skipped.
func Discover(ctx context.Context, pathList string) ([]*Plugin, []error) {
	var plugins []*Plugin
	var errs []error
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			id := idFromName(e.Name())
			if id == "" || seen[id] || e.IsDir() {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if !isExecutable(path, e) {
				continue
			}
			seen[id] = true
			p, err := Load(ctx, path)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			plugins = append(plugins, p)
		}
	}
	return plugins, errs
}

// idFromName returns the plugin ID encoded in an executable name, or "".
func idFromName(name string) string {
	lower := strings.ToLower(name)
	if !strings.HasPrefix(lower, Prefix) {
		return ""
	}
	id := name[len(Prefix):]
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(id))
		if !windowsExts[ext] {
			return ""
		}
		id = strings.ToLower(strings.TrimSuffix(id, filepath.Ext(id)))
	}
	return id
}

var windowsExts = map[string]bool{".exe": true, ".bat": true, ".cmd": true, ".com": true}

func isExecutable(path string, e os.DirEntry) bool {
	info, err := os.Stat(path) // follow symlinks
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true // the extension was checked by idFromName
	}
	return info.Mode().Perm()&0o111 != 0
}

type runInput struct {
	Protocol int               `json:"protocol"`
	Root     string            `json:"root"`
	Files    []runFile         `json:"files"`
	Profile  repo.Profile      `json:"profile"`
	Git      *gitinfo.Summary  `json:"git,omitempty"`
	Remote   *hosting.Metadata `json:"remote,omitempty"`
}

type runFile struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Ignored bool   `json:"ignored,omitempty"`
}

type runOutput struct {
	Diagnostics []diag.Diagnostic `json:"diagnostics"`
}

// Run implements check.Check by running the plugin with the scan context
// on stdin.
func (p *Plugin) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	root, err := filepath.Abs(rc.Root)
	if err != nil {
		root = rc.Root
	}
	in := runInput{Protocol: Protocol, Root: root, Profile: rc.Profile, Remote: rc.Remote, Files: []runFile{}}
	if rc.Git != nil {
		in.Git = &rc.Git.Summary
	}
	if rc.Index != nil {
		for _, f := range rc.Index.Files() {
			in.Files = append(in.Files, runFile{Path: f.Path, Size: f.Size, Ignored: !rc.Committable(f.Path)})
		}
	}
	stdin, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}

	timeout := p.Timeout
	if timeout == 0 {
		timeout = RunTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := execute(ctx, p.path, root, stdin, "run")
	if err != nil {
		return nil, err
	}
	var res runOutput
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("invalid JSON output: %w", err)
	}
	severity := map[string]check.Rule{}
	for _, r := range p.rules {
		severity[r.ID] = r
	}
	ds := make([]diag.Diagnostic, 0, len(res.Diagnostics))
	for _, d := range res.Diagnostics {
		if r, ok := severity[d.ID]; ok {
			d = r.Diag(d)
		}
		ds = append(ds, d) // undeclared IDs are reported by the engine
	}
	return ds, nil
}

// execute runs the plugin and returns its stdout. Errors include the tail
// of stderr.
func execute(ctx context.Context, path, dir string, stdin []byte, arg string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, arg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), fmt.Sprintf("REPODOCTOR_PROTOCOL=%d", Protocol))
	cmd.WaitDelay = 5 * time.Second
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout limitedBuffer
	stdout.max = maxOutput
	var stderr tailBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("timed out or cancelled: %w", ctx.Err())
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		var ee *exec.ExitError
		if errors.As(err, &ee) && msg != "" {
			return nil, fmt.Errorf("exit status %d: %s", ee.ExitCode(), msg)
		}
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	if stdout.overflow {
		return nil, fmt.Errorf("output exceeds %d MiB", maxOutput>>20)
	}
	return stdout.Bytes(), nil
}

// limitedBuffer keeps at most max bytes and records overflow.
type limitedBuffer struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.overflow = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// tailBuffer keeps the last maxStderr bytes written.
type tailBuffer struct {
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > maxStderr {
		b.buf = b.buf[len(b.buf)-maxStderr:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.buf) }

# RepoDoctor design

RepoDoctor is a command-line tool that analyzes a repository and produces a
diagnostic report about its health: what technologies it uses, which
conventional files are missing, and which configuration mistakes it contains.

This document describes the architecture, the interfaces checks implement,
the package layout, the diagnostic model, and the milestone plan.

## 1. Architecture

A scan is a pipeline with four stages. Each stage is a separate package with
no knowledge of the stages after it.

```
   path
     |
     v
 +---------+   walks the tree once, skips .git/node_modules/...,
 |  repo   |   produces an immutable file index + statistics
 +---------+
     |  *repo.Index
     v
 +---------+   pure function over the index: languages, package
 | profile |   managers, dependency manifests (repo.Detect)
 +---------+
     |  repo.Profile
     v
 +---------+   runs every registered check concurrently in a bounded
 | engine  |   worker pool, recovers panics, validates rule IDs,
 +---------+   sorts results deterministically, computes the score
     |  *diag.Report
     v
 +---------+   renders the report: terminal table, JSON
 | report  |   (later: SARIF, PR comment markdown)
 +---------+
```

Design rules that fall out of this:

- **The filesystem is walked exactly once.** Checks never call `os.ReadDir`
  or `filepath.Walk`. They query the `repo.Index`, which is immutable after
  construction and therefore safe to share between goroutines without locks.
  Reading file contents goes through `Index.Read`, which enforces a size cap.
- **Detection happens before checks run.** Language and package-manager
  detection is a pure function over the index and its result is handed to
  every check through `check.Context`. Checks that only make sense for a
  given ecosystem (for example "pytest configured") consult the profile
  instead of re-deriving it.
- **Checks are independent and concurrent.** A check receives a context and
  the shared `check.Context`, and returns a slice of diagnostics. It has no
  access to other checks' output. The engine runs them in a worker pool sized
  by `--jobs` (default: number of CPUs). A check that panics or returns an
  error is reported as a `CheckError` in the report; it never aborts the scan.
- **Output is deterministic.** Diagnostics are ordered by check registration
  order, then by file, line, rule ID and title, regardless of which goroutine
  finished first. This keeps JSON diffs stable between runs and makes the
  history/diff feature (milestone 5) possible.
- **Exit codes are for CI.** `0` no findings at or above `--fail-on`
  (default `error`), `1` findings at or above the threshold, `2` the scan
  could not run (bad path, unknown check, usage error).
- **Standard library first.** The only runtime dependency in milestone 1 is
  Cobra. Later milestones add a YAML parser (GitHub Actions workflows) and a
  pure-Go SQLite driver (scan history); both are justified in the plan below.

## 2. Interfaces

### Check

Every scanner implements `check.Check`:

```go
type Check interface {
    // ID is a stable lowercase slug ("docker", "env"). It is used by
    // --only / --skip and is the prefix of every rule ID the check emits.
    ID() string

    // Description is one sentence shown by `repodoctor checks`.
    Description() string

    // Rules declares every rule this check may emit, with its fixed
    // severity. The engine rejects diagnostics whose ID is not declared,
    // and later milestones use this metadata for SARIF rule descriptors.
    Rules() []Rule

    // Run inspects the repository and returns zero or more diagnostics.
    // It must be safe to call concurrently with other checks, must honor
    // ctx cancellation for long work, and must not mutate rc.
    Run(ctx context.Context, rc *Context) ([]diag.Diagnostic, error)
}
```

`check.Context` is what a check gets to look at:

```go
type Context struct {
    Root    string        // absolute path of the scanned directory
    Index   *repo.Index   // immutable file index (paths, sizes, capped reads)
    Profile repo.Profile  // detected languages, package managers, manifests
}
```

`check.Rule` is a rule descriptor. Rules have a fixed severity: a check that
wants to report the same situation at two severities declares two rules
(for example `env.file-ignored` INFO and `env.file-not-ignored` WARN). This
keeps the severity single-sourced and maps directly onto SARIF's
`defaultConfiguration.level`.

```go
type Rule struct {
    ID       string        // "docker.root-user"
    Severity diag.Severity
    Summary  string        // generic one-line summary for docs and SARIF
}

// Diag stamps the rule's ID and severity onto a diagnostic.
func (r Rule) Diag(d diag.Diagnostic) diag.Diagnostic
```

`check.Registry` holds the enabled checks, validates them at construction
(unique IDs, rule IDs prefixed by the check ID, no duplicate rules) and
resolves `--only` / `--skip`.

### Engine

```go
type Options struct {
    Checks  []check.Check
    Jobs    int          // 0 = runtime.NumCPU()
    Index   repo.Options // skip lists, read cap
    Version string
}

func Scan(ctx context.Context, root string, opts Options) (*diag.Report, error)
```

### Renderers

```go
func WriteTable(w io.Writer, r *diag.Report, o TableOptions) error
func WriteJSON(w io.Writer, r *diag.Report) error
```

### Adding a check

1. Create `internal/checks/<name>/<name>.go` with a type implementing
   `check.Check`, declaring its rules as package-level `check.Rule` values.
2. Write table-driven tests that build a temporary tree with
   `testutil.WriteTree` and assert on emitted rule IDs and locations.
3. Append `<name>.New()` to `checks.Default()`.

No other file changes. `repodoctor checks` lists it automatically.

## 3. Package layout

```
cmd/repodoctor/          main: signal handling, exit code
internal/cli/            Cobra commands: scan, github, history, report, checks, version
internal/engine/         orchestration: index -> profile -> checks -> report
internal/check/          Check interface, Context, Rule, Registry
internal/checks/         Default() list of enabled checks
internal/checks/project/ language / package manager / manifest detection
internal/checks/docker/  Dockerfile presence and lint
internal/checks/env/     .env hygiene
internal/checks/docs/    README and LICENSE
internal/checks/tests/   test frameworks and test files
internal/checks/ci/      CI config and GitHub Actions lint
internal/checks/secrets/ credential detection
internal/checks/vulns/   OSV.dev dependency vulnerabilities (--online)
internal/deps/           lockfile parsers (go.mod, npm, pip, cargo)
internal/osv/            OSV.dev API client
internal/plugin/         external repodoctor-check-<id> plugins
examples/plugins/        example plugin
internal/checks/largefiles/ oversized files
internal/checks/todo/    TODO/FIXME/HACK counts
internal/checks/gitcheck/ git history and .gitignore hygiene
internal/checks/remote/  hosting metadata (archived, protection, activity)
internal/gitinfo/        tracked files and history via the git CLI
internal/history/        SQLite scan history and report diffs
internal/github/         GitHub REST client and safe tarball extraction
internal/hosting/        neutral hosting-service metadata type
internal/config/         .repodoctor.yml loading and validation
internal/content/        concurrent file-content scanner
internal/diag/           Severity, Diagnostic, Summary, Report, score
internal/repo/           file index, statistics, technology profile
internal/report/         table, JSON, SARIF and Markdown renderers
internal/dockerfile/     small Dockerfile parser (continuations, heredocs)
internal/gitignore/      gitignore pattern matcher (subset)
internal/version/        version string, ldflags target
internal/testutil/       WriteTree helper for tests
docs/                    this document
action.yml               composite GitHub Action
.github/workflows/       CI: gofmt, vet, test, self-scan
```

Import graph (no cycles; each package depends only on those listed):

```
cli      -> engine, checks, check, config, github, history, hosting, plugin, report, diag, version
history  -> diag (+ modernc.org/sqlite)
github   -> hosting
checks/* -> check, content, diag, repo, dockerfile, deps, osv
plugin   -> check, diag, gitinfo, hosting, repo
content  -> diag, repo
check    -> config, diag, repo, gitignore, gitinfo, hosting
config   -> diag, gitignore
engine   -> check, config, diag, gitinfo, hosting, repo
report   -> check, diag, repo
diag     -> repo, gitinfo, hosting
repo, dockerfile, gitignore, gitinfo, hosting, version -> standard library only
```

Everything is under `internal/` because RepoDoctor is a binary, not a
library. If a stable Go API is wanted later, `diag` and `check` are the
packages to promote to `pkg/`.

## 4. Diagnostic model

```go
type Severity int  // Info, Warn, Error; JSON "INFO" | "WARN" | "ERROR"

type Diagnostic struct {
    ID             string   `json:"id"`                       // rule ID, e.g. "docker.root-user"
    Title          string   `json:"title"`                    // one line, specific to this finding
    Severity       Severity `json:"severity"`
    Description    string   `json:"description"`              // what was found and why it matters
    File           string   `json:"file,omitempty"`           // slash-separated, relative to root
    Line           int      `json:"line,omitempty"`           // 1-based; 0 = whole file / repository
    Recommendation string   `json:"recommendation,omitempty"` // what to do about it
}
```

Severity semantics:

| Severity | Meaning                                                 | Score |
|----------|---------------------------------------------------------|-------|
| INFO     | A fact about the repository, or a passing check         | 0     |
| WARN     | A likely problem worth reviewing; may be intentional    | -3    |
| ERROR    | A definite problem that should be fixed before shipping | -10   |

The health score starts at 100, subtracts the penalties above and clamps to
`[0, 100]`. Grades: A >= 90, B >= 75, C >= 60, D >= 40, F below. The formula
is deliberately simple so that a user can look at the list of findings and
understand the number.

The report wraps everything the renderers need:

```go
type Report struct {
    Tool        Tool         // name, version
    Path        string       // absolute scanned path
    StartedAt   time.Time
    DurationMS  int64
    Profile     repo.Profile // languages, package managers, manifests
    Stats       repo.Stats   // files, directories, bytes, skipped dirs
    Checks      []string     // IDs of the checks that ran
    Diagnostics []Diagnostic
    CheckErrors []CheckError // checks that failed or panicked
    Summary     Summary      // counts per severity, score, grade
}
```

Rule ID convention: `<check>.<kebab-case-rule>`. IDs are part of the
public contract (people will `--skip` them and grep JSON for them), so a rule
is renamed only with a deprecation note in the changelog.

## 5. Milestone plan

Each milestone ends with `gofmt`, `go vet`, `go test ./...`, one atomic
commit, and updated README examples.

### M1: skeleton and first three checks (this milestone)

- Cobra CLI: `scan [path]` with `--format table|json`, `--output`,
  `--fail-on`, `--jobs`, `--only`, `--skip`, `--verbose`, `--no-color`,
  `--timeout`; `checks`; `version`.
- `repo.Index` (single walk, skip list, capped reads), `repo.Detect`.
- Engine with bounded concurrency, panic recovery, rule validation.
- Checks: `project` (languages, package managers, manifests, lockfiles),
  `docker` (present, unpinned base image, root user, missing
  .dockerignore, ADD vs COPY, apt cache cleanup), `env` (.env not
  gitignored, .env.example missing).
- Table and JSON renderers, exit codes, unit tests, benchmarks for the
  index walk and the full scan, GitHub Actions CI.

### M2: content checks and the remaining local checks (done)

- `docs`: README and LICENSE presence, near-empty README.
- `tests`: test framework and test files per ecosystem (go test, pytest,
  Jest/Vitest/Mocha/AVA/Playwright/Cypress/node:test, cargo, JUnit, RSpec,
  PHPUnit, .NET), and npm's placeholder test script.
- `ci`: CI configuration for eight providers; GitHub Actions lint for
  branch-pinned or unversioned `uses:`, missing `permissions:`, and
  `pull_request_target` workflows that check out pull request code.
- `secrets`: known token formats (AWS, GitHub, Slack, Stripe, Google, npm,
  OpenAI, Anthropic), PEM private keys, and high-entropy values assigned to
  secret-looking names. Values are masked in output; `repodoctor:ignore`
  silences a line; gitignored files are skipped.
- `todo`: `TODO:`/`FIXME:`/`HACK:` counts with the heaviest files.
- `largefiles`: non-ignored files over 5 MiB (WARN) and 50 MiB (ERROR).
- `internal/content`: a concurrent scanner that reads files in a bounded
  worker pool, skips binary (NUL in the first 8000 bytes) and oversized
  files, and returns results in file order. Benchmarked.
- `check.Context` now carries every `.gitignore` in the tree, loaded once
  per scan, so checks can ask whether a path would be committed.

### M3: git awareness and configuration (done)

- `internal/gitinfo` runs `git ls-files -z` and a few `git log` queries.
  Any failure (git missing, not a work tree, empty history) degrades to
  "no git data" instead of failing the scan. The runner is injectable, so
  tests use canned output, plus one test against a real repository.
- `check.Context` gains `Git` and helpers: `Tracked` and `Committable`
  (tracked, or not excluded by `.gitignore`). Content checks scan
  committable files; a tracked `.env` is now `env.file-tracked` (ERROR).
- New `git` check: history statistics, staleness, missing `.gitignore`,
  files committed despite matching `.gitignore`.
- `internal/config` loads `.repodoctor.yml` with strict decoding (unknown
  keys are errors): `fail_on`, `checks.only/skip`, `rules.disable`,
  `ignore_paths` (gitignore syntax, pruned during the walk) and thresholds.
  Introduces `go.yaml.in/yaml/v3`, the maintained successor of
  `gopkg.in/yaml.v3`; a hand-rolled parser for user-written config would
  be a source of confusing bugs.
- The walk still indexes ignored files rather than honoring `.gitignore`
  during the walk, because the env and git checks need to see them.

### M4: `repodoctor github owner/repo` (done)

- `internal/github`: REST client on `net/http` only. Token from
  `GITHUB_TOKEN`/`GH_TOKEN` (never a flag). Retries 5xx, 429 and network
  errors with exponential backoff and `Retry-After`; maps 404, 401 and an
  exhausted rate limit to `ErrNotFound`, `ErrUnauthorized` and
  `RateLimitError` (with the reset time). Branch protection is fetched best
  effort: a failure leaves it unknown rather than failing the scan.
- `github.Extract` unpacks the tarball into a temp dir. It strips GitHub's
  wrapper directory, cleans every name, rejects anything that would land
  outside the destination, skips links and special files, and caps size
  (1 GiB) and file count (200,000).
- `internal/hosting.Metadata` is a plain data type on `check.Context.Remote`
  and in the JSON report, so checks never depend on the API client and a
  GitLab backend could fill the same struct.
- New `remote` check: archived, description, branch protection, license
  GitHub cannot identify, inactivity. It is silent on local scans.
- `ci.dependency-updates-missing` (the Dependabot/Renovate rule) lives in
  the `ci` check rather than `remote`, because it is a file in the
  repository and applies to local scans too.
- `scan` and `github` share one `runScan`; `github` only produces the
  directory, metadata and display path. The `git` check is dropped for
  tarballs unless `--only git` asks for it.

### M5: history (done)

- `internal/history` stores scans in SQLite via `modernc.org/sqlite` (pure
  Go, no cgo, so `go install` and cross-compilation keep working). One
  `scans` table holds summary columns for listing plus the full JSON
  report, so stored reports re-render in any present or future format.
  The schema is versioned with `PRAGMA user_version` and append-only
  migrations; a database from a newer RepoDoctor is refused rather than
  misread. `busy_timeout` makes concurrent `--save` runs wait instead of
  failing.
- Targets are keyed by absolute slash path (upper-case drive letter on
  Windows) or `github.com/owner/repo` (lower-case). `gitinfo` now also
  records the HEAD commit, stored per scan.
- `history.Compare` diffs only WARN and ERROR findings, matched by rule,
  file and title (not line) and by count for duplicates. INFO findings are
  facts whose titles change every scan and would only add noise.
- CLI: `--save`/`--db` on `scan` and `github`; `history` (list, `--all`,
  `--diff`, `--from/--to`, JSON); `report` re-renders the latest or a
  given scan. SARIF joins `report` in M6 through the shared renderer.

### M6: SARIF and GitHub Action (done)

- `report.WriteSARIF` builds a SARIF 2.1.0 log. Rule descriptors come from
  every registered check's declared rules (stable `ruleIndex`), with the
  rule's fixed severity as `defaultConfiguration.level`. Only WARN and
  ERROR findings become results; INFO would surface as alerts to dismiss.
  Repository-level findings get the placeholder location OpenSSF Scorecard
  uses, because code scanning rejects results without one.
  `partialFingerprints` hash rule, file and title (not line), the same
  identity `history.Compare` uses.
- `report.WriteMarkdown` renders a PR comment or job summary. It starts with
  an HTML-comment marker so the action can find and update its own comment.
  All user-controlled text is escaped for tables and HTML.
- `action.yml` is a composite action. It builds the binary from
  `github.action_path` (the action's own checkout, so the binary always
  matches the action version, with no download step). It scans once with
  `--save` into a throwaway database, then uses `report` to render the
  table, SARIF and Markdown from that one stored scan. Inputs reach the
  shell through `env:` rather than `${{ }}` interpolation, to avoid script
  injection. The `action` CI job runs the action against this repository on
  Linux and Windows.

### M7: plugins and vulnerabilities (done)

- `internal/plugin` discovers `repodoctor-check-<id>` executables on
  `PATH` (first match per ID wins, as in command lookup; Windows by
  extension, Unix by exec bit) and adapts each to `check.Check`, so the
  engine schedules, validates and reports plugins exactly like built-in
  checks. Protocol v1 is `describe` and `run`, JSON over stdout and stdin.
  The plugin's rules pass the same registry validation, in isolation, so
  one broken plugin is skipped with a warning instead of failing the scan.
  Severities always come from the declared rules. Output is capped at
  32 MiB and stderr at its last 2 KiB, with a 10 s describe and 2 min run
  timeout. Tests use the test binary itself as the plugin process.
- `internal/deps` parses `go.mod` (not `go.sum`, which also lists
  modules that were only considered), npm lockfiles v1 to v3,
  `requirements.txt` pins (PEP 503 names) and `Cargo.lock` registry
  packages into OSV package names.
- `internal/osv` calls `/v1/querybatch` (1,000 queries per request,
  following `next_page_token`) and fetches details concurrently.
  `FixedIn` picks the lowest fixed version above the current one, using a
  tolerant version comparison that handles numeric parts and
  pre-releases.
- The `vulns` check is opt-in through `--online` (`check.Context.Online`),
  so a scan never touches the network unless asked. Distinct package
  versions are queried once even when several lockfiles pin them, and
  advisories that alias each other (GHSA/PYSEC/CVE) count once.

## Decisions worth recording

- **Why rules have fixed severities.** Fixed severities make the
  `--fail-on` threshold predictable and give SARIF a default level per rule.
- **Why the score is linear.** Weighted or non-linear scores hide what
  moved the number. A linear score with two constants is easy to reason
  about and easy to tune with `.repodoctor.yml` later.
- **Why no `init()` registration.** Checks are listed explicitly in
  `checks.Default()`. Explicit lists are greppable and make `--only` order
  obvious; `init()` magic makes the enabled set depend on imports.
- **Why the `.env` rule is WARN, not ERROR, in M1.** Without git we cannot
  tell a committed `.env` from a local one that is merely not yet ignored.
  M3 upgrades a tracked `.env` to ERROR.
- **Why unicode symbols.** The table uses the check, warning and cross
  marks to match the product sketch. They render in Windows Terminal, macOS
  Terminal and every Linux terminal in current use; `--format json` is the
  machine interface.
- **Why no YAML parser in M2.** The workflow rules only need `uses:`,
  `permissions:` and the `pull_request_target` trigger, which are written
  one per line in practice. A line scanner handles them, keeps the binary
  dependency-free beyond Cobra, and leaves room to add a real parser when a
  rule needs YAML structure (job graphs, matrix expansion).
- **Why each content check reads files itself.** `secrets` and `todo` each
  run the shared concurrent scanner over their own file lists rather than
  sharing a read-once cache. A cache would hold every text file in memory
  for the whole scan, which is unbounded on large monorepos; the OS page
  cache already makes the second read cheap. Revisit if profiling on real
  repositories shows reads dominating.
- **Why gitignored files are skipped by content checks.** Until M3 adds
  `git ls-files`, "ignored" is the best available proxy for "not
  committed". A secret in an ignored `.env` is a local file, not a leak.

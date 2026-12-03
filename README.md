# RepoDoctor

[![CI](https://github.com/sssamridhi/repodoctor/actions/workflows/ci.yml/badge.svg)](https://github.com/sssamridhi/repodoctor/actions/workflows/ci.yml)

RepoDoctor is a command-line tool that examines a repository and tells you
what it is built with, which conventional files are missing and which
configuration mistakes it contains. It walks the tree once, runs every check
concurrently, and prints an aligned list of findings with a health score.

It also scans GitHub repositories without cloning them, keeps a local history
of scans so you can see what got better or worse, checks pinned dependencies
against OSV.dev, runs your own checks as plugins, and writes JSON, SARIF and
Markdown. A GitHub Action wires it into code scanning and pull request
comments.

```
$ repodoctor scan ~/code/shop
RepoDoctor dev  /home/me/code/shop
Go (go.mod), JavaScript (package.json) · go modules, npm

✓ Go project detected                                    go.mod                      project.language
✓ go modules detected                                    go.mod                      project.package-manager
✓ JavaScript project detected                            package.json                project.language
⚠ package.json has no package-lock.json                  package.json                project.lockfile-missing
✓ npm detected                                           package.json                project.package-manager
⚠ .gitignore missing                                                                 git.gitignore-missing
✓ 1 commit by 1 contributor on main                                                  git.repository
⚠ License missing                                                                    docs.license-missing
⚠ README.md has only 1 word                              README.md                   docs.readme-short
⚠ No Go tests found                                                                  tests.missing
⚠ No JavaScript/TypeScript tests found                                               tests.missing
✓ go test configured                                     go.mod                      tests.framework
⚠ Placeholder test script in package.json                package.json                tests.no-test-script
⚠ Dependencies are not updated automatically                                         ci.dependency-updates-missing
⚠ No permissions block in ci.yml                         .github/workflows/ci.yml    ci.permissions-missing
✓ GitHub Actions configured                              .github/workflows/ci.yml    ci.present
⚠ actions/checkout is pinned to branch main              .github/workflows/ci.yml:6  ci.unpinned-action
⚠ No .dockerignore next to Dockerfile                    Dockerfile                  docker.dockerignore-missing
✓ Dockerfile found                                       Dockerfile                  docker.present
⚠ Base image golang has no tag                           Dockerfile:1                docker.unpinned-base-image
⚠ ADD used to copy .                                     Dockerfile:3                docker.add-instead-of-copy
⚠ apt-get install leaves the package lists in the layer  Dockerfile:4                docker.apt-cache
⚠ Final stage does not set a non-root USER               Dockerfile:7                docker.root-user
⚠ Base image ubuntu uses :latest                         Dockerfile:7                docker.unpinned-base-image
⚠ No .env.example next to .env                           .env                        env.example-missing
✗ .env is committed to git                               .env                        env.file-tracked
✗ Stripe live secret key (sk_l****)                      billing.go:3                secrets.token
✓ 1 TODO/FIXME/HACK marker in 1 file                                                 todo.summary

Health 29/100 (F) · 9 info · 17 warn · 2 error · 8 files in 999ms
```

Secrets are always masked in output, so reports can be shared safely.

## Status

All seven milestones are complete: twelve checks covering project type, git
history, hosting metadata, docs, tests, CI, Docker, env files, secrets,
dependency vulnerabilities, large files and TODO markers; external plugin
checks; git awareness; a `.repodoctor.yml` configuration file;
`repodoctor github owner/repo` for scanning GitHub repositories without
cloning them; a local SQLite history with scan-to-scan diffs; SARIF and
Markdown output; and a GitHub Action for code scanning and pull request
comments. See the
[roadmap](#roadmap) for what comes next and [docs/DESIGN.md](docs/DESIGN.md)
for the architecture.

## Install

Requires Go 1.26 or newer.

```bash
go install github.com/sssamridhi/repodoctor/cmd/repodoctor@latest
```

Or from a checkout:

```bash
make build        # writes bin/repodoctor (bin/repodoctor.exe on Windows)
```

## Usage

```
repodoctor scan [path] [flags]
```

`path` defaults to the current directory.

| Flag                  | Default | Meaning                                                        |
|-----------------------|---------|----------------------------------------------------------------|
| `-f, --format`        | `table` | `table` for humans, `json` for machines, `sarif` for code scanning, `markdown` for PR comments |
| `-o, --output FILE`   |         | write the report to a file; a one-line summary goes to stdout  |
| `--fail-on LEVEL`     | `error` | exit 1 when findings reach `error`, `warn` or `info`; `never` disables it |
| `--only a,b`          |         | run only these checks                                          |
| `--skip a,b`          |         | skip these checks                                              |
| `-v, --verbose`       |         | print the description and a fix under each finding             |
| `-j, --jobs N`        | CPUs    | how many checks run at once                                    |
| `--timeout DURATION`  | none    | abort the scan after e.g. `30s`                                |
| `--no-color`          |         | plain output (the `NO_COLOR` environment variable does the same) |
| `-c, --config FILE`   |         | configuration file (default: `.repodoctor.yml` in the scanned directory) |
| `--no-config`         |         | ignore any configuration file                                  |
| `--no-git`            |         | do not ask git for tracked files and history                   |
| `--online`            |         | allow network lookups: dependency vulnerabilities on OSV.dev   |
| `--no-plugins`        |         | do not run `repodoctor-check-<id>` plugins found on `PATH`     |
| `--save`              |         | store the report in the history database                       |
| `--db FILE`           | see [History](#history) | history database location                     |

Exit codes:

| Code | Meaning                                                   |
|------|-----------------------------------------------------------|
| 0    | scan ran; nothing at or above `--fail-on`                 |
| 1    | scan ran; at least one finding at or above `--fail-on`    |
| 2    | scan could not run: bad path, unknown check, usage error  |

Other commands:

```bash
repodoctor github owner/repo   # scan a GitHub repository (see below)
repodoctor history    # list stored scans; --diff compares the last two
repodoctor report     # re-render the last stored scan, e.g. --format json
repodoctor checks     # list every check and the rules it can emit
repodoctor version    # version, commit, Go toolchain
```

### Verbose output

`--verbose` explains each finding and says what to do about it:

```
$ repodoctor scan ~/code/shop --only secrets,ci --verbose
...
⚠ actions/checkout is pinned to branch main  .github/workflows/ci.yml:6  ci.unpinned-action
    A branch reference runs whatever code the action's owner pushes next, without review. A compromised or careless update executes in your workflow with its secrets.
    fix: Pin actions/checkout to a release tag, or better, to a full commit SHA with the tag in a comment.
✗ Stripe live secret key (sk_l****)          billing.go:3                secrets.token
    A value matching the Stripe live secret key format appears in billing.go. Anyone with read access to the repository, or to any clone or fork of it, can use it.
    fix: Revoke and rotate the credential now, then load it from the environment or a secret manager. Removing it from the file does not remove it from git history.
```

### JSON output

```bash
repodoctor scan . --format json --output report.json
```

```json
{
  "tool": { "name": "repodoctor", "version": "0.2.0" },
  "path": "/home/me/code/shop",
  "started_at": "2026-12-03T10:00:00Z",
  "duration_ms": 3,
  "profile": {
    "languages": [
      { "name": "Go", "evidence": "go.mod", "files": 2 },
      { "name": "JavaScript", "evidence": "package.json", "files": 0 }
    ],
    "package_managers": [
      { "name": "go modules", "manifest": "go.mod" },
      { "name": "npm", "manifest": "package.json" }
    ],
    "manifests": ["go.mod", "package.json"]
  },
  "stats": { "files": 9, "directories": 2, "total_bytes": 812, "skipped_dirs": 0 },
  "git": { "branch": "main", "commits": 48, "contributors": 3, "tracked_files": 9, "first_commit": "2025-03-01T09:12:00Z", "last_commit": "2026-12-02T17:40:00Z" },
  "checks": ["project", "docs", "tests", "ci", "docker", "env", "secrets", "largefiles", "todo"],
  "diagnostics": [
    {
      "id": "secrets.token",
      "title": "Stripe live secret key (sk_l****)",
      "severity": "ERROR",
      "description": "A value matching the Stripe live secret key format appears in billing.go. ...",
      "file": "billing.go",
      "line": 3,
      "recommendation": "Revoke and rotate the credential now, ..."
    }
  ],
  "summary": { "info": 8, "warn": 16, "error": 1, "score": 42, "grade": "D" }
}
```

Every diagnostic carries the same seven fields: `id`, `title`, `severity`,
`description`, `file` (slash-separated, relative to the scanned root), `line`
(1-based, omitted when the finding concerns the whole file or repository) and
`recommendation`.

### SARIF and Markdown

`--format sarif` writes a SARIF 2.1.0 log for GitHub code scanning and other
SARIF viewers. Every rule RepoDoctor knows is declared with its default
level (ERROR is `error`, WARN is `warning`). Only WARN and ERROR findings
become results, because INFO findings are facts and passing checks. File
locations are relative to the scanned directory. Findings that concern the
whole repository use the placeholder location `no file associated with this
alert`, the convention OpenSSF Scorecard uses, since code scanning needs a
location for every result. Each result carries a line-independent
fingerprint, so an alert survives code moving around.

`--format markdown` writes a compact summary for pull request comments and
job summaries: problems in a table with their fixes, and passing checks
folded away.

Both formats also work with `report`, so a stored scan can be rendered
again without rescanning.

### In CI: the GitHub Action

This repository is also a GitHub Action. It builds RepoDoctor from the
action's own source, scans the workspace, and then:

- prints the report to the log;
- adds the Markdown summary to the job summary;
- uploads SARIF to code scanning;
- posts one pull request comment and updates it on every push;
- fails the step when findings reach `fail-on`.

```yaml
name: RepoDoctor
on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read
  security-events: write   # upload SARIF
  pull-requests: write     # comment on pull requests

jobs:
  repodoctor:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: sssamridhi/repodoctor@main
        with:
          fail-on: error           # error, warn, info or never
          args: --online           # extra flags for `repodoctor scan`
          # upload-sarif: "false"  # private repos need GitHub Advanced Security
          # comment: "false"
```

The inputs are `path`, `fail-on`, `args`, `upload-sarif`, `comment` and
`token`. The outputs are `score`, `grade`, `exit-code`, `sarif-file` and
`markdown-file`. Pull requests from forks only get a read-only token, so the
comment step logs a warning there instead of failing.

Without the action, any CI system can run the CLI directly:

```yaml
- run: go run github.com/sssamridhi/repodoctor/cmd/repodoctor@latest scan . --fail-on warn
```

### Scanning a GitHub repository

`repodoctor github` downloads a repository's source tarball through the
GitHub REST API, scans it with every local check, and adds the `remote`
check for facts only GitHub knows. Nothing is cloned and the temporary copy
is deleted afterwards.

```bash
repodoctor github spf13/cobra
repodoctor github https://github.com/owner/repo --ref v1.2.0 --format json
```

```
Downloading spf13/cobra@main...
RepoDoctor dev  https://github.com/spf13/cobra@main
Go (go.mod) · go modules

✓ Go project detected                      go.mod       project.language
✓ go modules detected                      go.mod       project.package-manager
✓ spf13/cobra at main                                   remote.repository
✓ License found                            LICENSE.txt  docs.license
✓ README found                             README.md    docs.readme
✓ 17 Go test files                                      tests.files
✓ go test configured                       go.mod       tests.framework
✓ GitHub Actions configured (2 workflows)               ci.present
✓ 2 TODO/FIXME/HACK markers in 2 files                  todo.summary

Health 100/100 (A) · 9 info · 0 warn · 0 error · 66 files in 862ms
```

Without a token, GitHub allows 60 API requests per hour and only public
repositories; each scan uses three. Set `GITHUB_TOKEN` (or `GH_TOKEN`) to
scan private repositories and raise the limit to 5,000. The token is read
from the environment only, never from a flag, so it does not end up in shell
history. For GitHub Enterprise Server pass `--api-url
https://ghe.example.com/api/v3` or set `GITHUB_API_URL`.

`github` accepts the same output, check and config flags as `scan`. The
`.repodoctor.yml` inside the downloaded repository is honored. The `git`
check is skipped because a tarball has no history.

### History

`--save` stores the full report in a local SQLite database. `history`
lists stored scans of a target, and `history --diff` compares two of them,
showing which WARN and ERROR findings are new and which were fixed.
Findings are matched by rule, file and title rather than line number, so
moving code around does not count as a change.

```bash
repodoctor scan . --save
# ...remove the README, add a Dockerfile, then:
repodoctor scan . --save
repodoctor history
```

```
History of /home/me/src/app

ID  DATE              COMMIT   BRANCH  SCORE  GRADE  ERROR  WARN  INFO
2   2026-12-03 16:40  4f1c2d9  main    94     A      0      2     8
1   2026-12-03 16:36  9577bd6  main    100    A      0      0     9
```

```
$ repodoctor history --diff
/home/me/src/app
Scan #1 (2026-12-03 16:36, 9577bd6) -> #2 (2026-12-03 16:40, 4f1c2d9)
Health 100 -> 94 (-6)

New (2):
  ⚠ No README             docs.readme-missing
  ⚠ Container runs as root  Dockerfile  docker.root-user
```

`report` re-renders a stored scan in any output format without scanning
again: the latest scan of a target, or `--id N`. `history --all` lists every
target; `--diff --from A --to B` compares any two scans, and both commands
accept `--format json`.

Local targets are keyed by absolute path, GitHub targets by
`github.com/owner/repo`, so `repodoctor history spf13/cobra` finds scans made
with `repodoctor github spf13/cobra --save`. The database lives at
`$REPODOCTOR_DB` if set, else `history.db` under the user configuration
directory (`~/.config/repodoctor` on Linux, `~/Library/Application
Support/repodoctor` on macOS, `%AppData%\repodoctor` on Windows); `--db`
overrides both. It uses a pure-Go SQLite driver, so no C compiler is needed.

### Dependency vulnerabilities

With `--online`, the `vulns` check reads pinned versions from `go.mod`,
`package-lock.json` (v1 to v3), `requirements.txt` (`==` pins) and
`Cargo.lock`, and looks them up in the [OSV.dev](https://osv.dev) database
in one batch request. Each vulnerable package version is an ERROR naming
the advisories, CVE aliases and severities. It recommends the lowest
version that fixes all of them. Advisories that several databases
republish under different IDs are counted once.

```
$ repodoctor scan . --online --only vulns --verbose
✓ 2 dependencies checked, 2 vulnerable                                     vulns.summary
✗ lodash 4.17.15 has 5 known vulnerabilities           package-lock.json:5 vulns.vulnerable
    GHSA-35jh-r3h4-6jhm (CVE-2021-23337) [high]: Command Injection in lodash; ...
    fix: Upgrade lodash to 4.18.0 or later.
✗ minimist 1.2.5 has a known vulnerability (GHSA-xvch-5gv4-984h)  package-lock.json:6  vulns.vulnerable
    GHSA-xvch-5gv4-984h (CVE-2021-44906) [critical]: Prototype Pollution in minimist. ...
    fix: Upgrade minimist to 1.2.6 or later.
```

Only package names, versions and ecosystems are sent to OSV.dev; no source
code or file contents leave the machine. Without `--online` the check does
nothing, so scans never touch the network unless asked. Set
`REPODOCTOR_OSV_URL` to use a mirror.

### Plugins

Any executable on `PATH` named `repodoctor-check-<id>` (on Windows
`repodoctor-check-<id>.exe`, `.bat` or `.cmd`) is a plugin. It runs alongside
the built-in checks, appears in `repodoctor checks`, and works with
`--only`, `--skip`, rule disabling, SARIF and history like any other check.
`--no-plugins` turns plugins off.

A plugin answers two subcommands, with JSON on stdout:

```bash
$ repodoctor-check-license-header describe
{"protocol":1,"id":"license-header","description":"Checks that Go files start with a license header",
 "rules":[{"id":"license-header.missing","severity":"warn","summary":"Go file without a license header"}]}

$ repodoctor-check-license-header run < context.json
{"diagnostics":[{"id":"license-header.missing","title":"No license header","file":"main.go","line":1,
 "recommendation":"Start the file with a comment naming the copyright holder and license."}]}
```

`run` receives the scan context on stdin: the absolute root, every file
with its size and whether git would ignore it, the detected profile, and
the git and remote summaries. It runs in the scanned directory with a
two-minute timeout. Rule IDs must start with the plugin's ID, and
severities come from the declared rules. A plugin that fails or prints
anything invalid is reported as a failed check without affecting the
others. A complete example lives in
[examples/plugins](examples/plugins/repodoctor-check-license-header/main.go):

```bash
go install ./examples/plugins/repodoctor-check-license-header
repodoctor checks
```

### Configuration

Put a `.repodoctor.yml` in the repository root to tune a scan. Every key is
optional, and unknown keys are an error so typos never pass silently.
Command-line flags override the file.

```yaml
fail_on: warn              # default for --fail-on
checks:
  skip: [todo]             # same as --skip; `only` works like --only
rules:
  disable:                 # drop findings from these rules
    - docker.apt-cache
ignore_paths:              # gitignore-style patterns left out of the scan
  - testdata/
  - "**/*.generated.go"
thresholds:
  large_file_warn_mb: 5
  large_file_error_mb: 50
  readme_min_words: 25
  stale_after_days: 365
```

### Git awareness

When the scanned directory is inside a git work tree, RepoDoctor asks git
which files are tracked. A committed `.env` becomes an ERROR rather than a
warning, and content checks look at tracked files even when a later
`.gitignore` rule matches them. Without git, they fall back to `.gitignore`
rules. `--no-git` turns this off.

## Checks

Rule IDs are stable and part of the CLI contract. Severities are fixed per
rule: INFO reports a fact or a passing check, WARN a likely problem worth
reviewing, ERROR a definite problem. Run `repodoctor checks` for the full
list.

### project

| Rule                       | Severity | Fires when                                                           |
|----------------------------|----------|----------------------------------------------------------------------|
| `project.language`         | INFO     | a language is detected from a manifest or from source-file counts    |
| `project.package-manager`  | INFO     | a package manager is detected (npm/pnpm/yarn/bun, poetry/pdm/uv/pipenv/pip, cargo, maven, gradle, bundler, composer, nuget, mix, pub, swiftpm, go modules, deno) |
| `project.lockfile-missing` | WARN     | a manifest whose ecosystem expects a lockfile has none next to it    |
| `project.unknown`          | WARN     | no manifest and no recognizable source files                          |

### git

| Rule                    | Severity | Fires when                                                         |
|-------------------------|----------|--------------------------------------------------------------------|
| `git.repository`        | INFO     | always in a git work tree; commits, contributors, branch, last commit age |
| `git.not-repository`    | INFO     | the directory is not in a work tree, or git is not installed        |
| `git.stale`             | WARN     | the last commit is older than `stale_after_days` (default 365)       |
| `git.gitignore-missing` | WARN     | there is no `.gitignore` at the root                                 |
| `git.tracked-ignored`   | WARN     | files are committed although `.gitignore` now excludes them          |

Contributor counts come from distinct author emails; the emails themselves
are never stored or reported.

### remote

Runs only for `repodoctor github`.

| Rule                          | Severity | Fires when                                                    |
|-------------------------------|----------|---------------------------------------------------------------|
| `remote.repository`           | INFO     | always; stars, open issues, fork/private flags and topics      |
| `remote.archived`             | WARN     | the repository is archived                                     |
| `remote.description-missing`  | WARN     | the repository has no description                              |
| `remote.branch-unprotected`   | WARN     | the default branch has no protection rules (when GitHub says)  |
| `remote.license-unrecognized` | WARN     | a license file exists but GitHub cannot identify it            |
| `remote.inactive`             | WARN     | no pushes for longer than `stale_after_days` (default 365)     |

### docs

| Rule                   | Severity | Fires when                                                    |
|------------------------|----------|---------------------------------------------------------------|
| `docs.readme`          | INFO     | a root README with at least 25 words exists                   |
| `docs.readme-short`    | WARN     | the root README has fewer than 25 words                        |
| `docs.readme-missing`  | WARN     | there is no README at the root                                 |
| `docs.license`         | INFO     | a root LICENSE, LICENCE, COPYING or UNLICENSE file exists      |
| `docs.license-missing` | WARN     | there is no license at the root                                |

### tests

| Rule                   | Severity | Fires when                                                           |
|------------------------|----------|----------------------------------------------------------------------|
| `tests.framework`      | INFO     | a framework is configured: go test, pytest, Jest, Vitest, Mocha, AVA, Jasmine, Playwright, Cypress, node:test, cargo test, JUnit, RSpec, PHPUnit |
| `tests.files`          | INFO     | test files following the ecosystem's naming conventions exist         |
| `tests.missing`        | WARN     | a detected language has no test files                                 |
| `tests.no-test-script` | WARN     | a package.json has no `test` script, or only npm's failing placeholder |

### ci

| Rule                     | Severity | Fires when                                                              |
|--------------------------|----------|-------------------------------------------------------------------------|
| `ci.present`             | INFO     | GitHub Actions, GitLab CI, CircleCI, Jenkins, Azure Pipelines, Travis, Bitbucket or Buildkite config exists |
| `ci.missing`             | WARN     | no CI configuration is found                                             |
| `ci.unpinned-action`     | WARN     | a workflow `uses:` an action with no version or a branch such as `@main` |
| `ci.permissions-missing` | WARN     | a workflow never sets `permissions:`, so GITHUB_TOKEN keeps its default scope |
| `ci.pull-request-target` | ERROR    | a `pull_request_target` workflow checks out the pull request's head       |
| `ci.dependency-updates-missing` | WARN | GitHub Actions and dependency manifests exist but no Dependabot or Renovate config does |

### docker

| Rule                          | Severity | Fires when                                                                 |
|-------------------------------|----------|----------------------------------------------------------------------------|
| `docker.present`              | INFO     | a `Dockerfile`, `Dockerfile.*` or `*.Dockerfile` with a `FROM` is found     |
| `docker.compose`              | INFO     | a `compose.yaml` / `docker-compose.yml` is found                           |
| `docker.unpinned-base-image`  | WARN     | `FROM` has no tag or uses `:latest` (digests, `scratch` and stage aliases are fine) |
| `docker.root-user`            | WARN     | the final stage sets no `USER`, or its last `USER` is root; `USER` inherited from a parent stage counts |
| `docker.dockerignore-missing` | WARN     | no `.dockerignore` in the Dockerfile's directory                            |
| `docker.add-instead-of-copy`  | WARN     | `ADD` is used for a local path that is neither a URL nor an archive         |
| `docker.apt-cache`            | WARN     | a `RUN` installs with apt without `rm -rf /var/lib/apt/lists/*` in the same layer |

The Dockerfile parser understands comments, the `escape=` directive, line
continuations, the JSON exec form and heredocs, so script bodies inside
`RUN <<EOF` are never mistaken for instructions.

### env

| Rule                   | Severity | Fires when                                                                   |
|------------------------|----------|------------------------------------------------------------------------------|
| `env.file-ignored`     | INFO     | a `.env`, `.env.local`, `.env.production`… exists and a `.gitignore` rule matches it |
| `env.file-not-ignored` | WARN     | such a file exists and no `.gitignore` rule matches it                         |
| `env.file-tracked`     | ERROR    | such a file is committed to git                                                |
| `env.example-missing`  | WARN     | a directory has env files but no `.env.example`, `.env.sample`, `.env.template` or `.env.dist` |

### secrets

| Rule                  | Severity | Fires when                                                              |
|-----------------------|----------|-------------------------------------------------------------------------|
| `secrets.token`       | ERROR    | a value matches a known format: AWS access key, GitHub token, Slack token or webhook, Stripe live key, Google API key, npm token, OpenAI or Anthropic API key |
| `secrets.private-key` | ERROR    | a PEM private key block                                                  |
| `secrets.generic`     | WARN     | a random-looking value (Shannon entropy ≥ 3.5) is assigned to a name like `password`, `api_key` or `token` |

Gitignored files, lockfiles, minified bundles and binaries are skipped.
Placeholders such as `changeme`, `${VAR}` or `os.environ[...]` are not
flagged. Add `repodoctor:ignore` to a line to silence it, for example in
test fixtures.

### largefiles

| Rule               | Severity | Fires when                                    |
|--------------------|----------|-----------------------------------------------|
| `largefiles.large` | WARN     | a tracked or non-ignored file exceeds 5 MiB (configurable)   |
| `largefiles.huge`  | ERROR    | a tracked or non-ignored file exceeds 50 MiB (configurable)  |

### todo

| Rule           | Severity | Fires when                                                       |
|----------------|----------|------------------------------------------------------------------|
| `todo.summary` | INFO     | always; counts `TODO:`, `FIXME:` and `HACK:` markers (also `TODO(name):`) in source files and lists the files with the most |

### vulns

Runs only with `--online`.

| Rule               | Severity | Fires when                                                         |
|--------------------|----------|--------------------------------------------------------------------|
| `vulns.vulnerable` | ERROR    | a pinned dependency version has known vulnerabilities on OSV.dev     |
| `vulns.summary`    | INFO     | lockfiles were checked; how many dependencies and how many vulnerable |
| `vulns.unparsable` | WARN     | a supported lockfile could not be parsed                              |

`.gitignore` evaluation, used by the env, secrets, largefiles and todo
checks, supports negation, anchoring, directory-only patterns, globs and
`**`, and nested `.gitignore` files override parent ones.

## How it works

```
path -> repo.Index (one walk) -> check.Context (profile + .gitignore rules) -> engine (checks in a worker pool) -> report
```

- The filesystem is walked exactly once into an immutable index that all
  checks share; `.git`, `node_modules`, `vendor`, virtualenvs and build
  output are pruned.
- Checks implement a small interface (`ID`, `Description`, `Rules`, `Run`)
  and declare their rules up front. The engine drops any diagnostic whose
  rule was not declared and reports it as a check error, so typos cannot
  ship silently.
- Checks run concurrently, bounded by `--jobs`. Checks that read file
  contents use a shared scanner that reads files in a bounded worker pool,
  skips binary and oversized files, and returns results in file order.
- A panicking or failing check is reported in the output and never aborts
  the scan.
- Output order never depends on scheduling: registration order, then file,
  line, rule ID and title.
- Score: 100 minus 3 per WARN and 10 per ERROR, clamped to 0..100.
  Grades: A ≥ 90, B ≥ 75, C ≥ 60, D ≥ 40, else F.

The full design, interfaces and milestone plan are in
[docs/DESIGN.md](docs/DESIGN.md).

### Adding a check

1. Create `internal/checks/<name>/<name>.go` implementing `check.Check`,
   with rules declared as package-level `check.Rule` values.
2. Add table-driven tests using `testutil.WriteTree`.
3. Append `<name>.New()` to `checks.Default()` in `internal/checks/all.go`.

## Development

```bash
make test        # go test -race -cover ./...
make lint        # gofmt -s -l + go vet
make bench       # index walk, gitignore matcher, content scanner, secrets and full-scan benchmarks
make scan        # build and scan this repository
```

Runtime dependencies are [Cobra](https://github.com/spf13/cobra) for the CLI and
[go.yaml.in/yaml](https://github.com/yaml/go-yaml) for the configuration file.
Everything else is the Go standard library.

## Roadmap

- ~~**M1** CLI skeleton; project, docker and env checks.~~ Done.
- ~~**M2** docs, tests, ci, secrets, largefiles and todo checks; concurrent
  content scanner.~~ Done.
- ~~**M3** git awareness, repository statistics, `.repodoctor.yml`
  configuration.~~ Done.
- ~~**M4** `repodoctor github owner/repo` via the GitHub REST API.~~ Done.
- ~~**M5** `repodoctor history` backed by SQLite, with scan-to-scan diffs.~~ Done.
- ~~**M6** `repodoctor report --format sarif` and a GitHub Action that
  uploads results to code scanning and comments on pull requests.~~ Done.
- ~~**M7** external plugin checks and dependency vulnerability lookups
  through OSV.dev.~~ Done.

## License

MIT. See [LICENSE](LICENSE).

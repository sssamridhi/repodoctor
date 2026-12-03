# RepoDoctor

RepoDoctor is a command-line tool that examines a repository and tells you
what it is built with, which conventional files are missing and which
configuration mistakes it contains. It walks the tree once, runs every check
concurrently, and prints an aligned list of findings with a health score. The
same report is available as JSON for CI.

```
$ repodoctor scan ~/code/shop
RepoDoctor 0.1.0  /home/me/code/shop
Go (go.mod), JavaScript (package.json) · go modules, npm

✓ Go project detected                                    go.mod        project.language
✓ go modules detected                                    go.mod        project.package-manager
✓ JavaScript project detected                            package.json  project.language
⚠ package.json has no package-lock.json                  package.json  project.lockfile-missing
✓ npm detected                                           package.json  project.package-manager
⚠ No .dockerignore next to Dockerfile                    Dockerfile    docker.dockerignore-missing
✓ Dockerfile found                                       Dockerfile    docker.present
⚠ Base image golang has no tag                           Dockerfile:1  docker.unpinned-base-image
⚠ ADD used to copy .                                     Dockerfile:3  docker.add-instead-of-copy
⚠ apt-get install leaves the package lists in the layer  Dockerfile:4  docker.apt-cache
⚠ Final stage does not set a non-root USER               Dockerfile:7  docker.root-user
⚠ Base image ubuntu uses :latest                         Dockerfile:7  docker.unpinned-base-image
✓ Compose file found                                     compose.yaml  docker.compose
⚠ No .env.example next to .env                           .env          env.example-missing
⚠ .env is not ignored by git                             .env          env.file-not-ignored

Health 73/100 (C) · 6 info · 9 warn · 0 error · 7 files in 4ms
```

## Status

Milestone 1: CLI skeleton and the first three checks (`project`, `docker`,
`env`). See the [roadmap](#roadmap) for what comes next and
[docs/DESIGN.md](docs/DESIGN.md) for the architecture.

## Install

Requires Go 1.24 or newer.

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
| `-f, --format`        | `table` | `table` for humans, `json` for machines                        |
| `-o, --output FILE`   |         | write the report to a file; a one-line summary goes to stdout  |
| `--fail-on LEVEL`     | `error` | exit 1 when findings reach `error`, `warn` or `info`; `never` disables it |
| `--only a,b`          |         | run only these checks                                          |
| `--skip a,b`          |         | skip these checks                                              |
| `-v, --verbose`       |         | print the description and a fix under each finding             |
| `-j, --jobs N`        | CPUs    | how many checks run at once                                    |
| `--timeout DURATION`  | none    | abort the scan after e.g. `30s`                                |
| `--no-color`          |         | plain output (the `NO_COLOR` environment variable does the same) |

Exit codes:

| Code | Meaning                                                   |
|------|-----------------------------------------------------------|
| 0    | scan ran; nothing at or above `--fail-on`                 |
| 1    | scan ran; at least one finding at or above `--fail-on`    |
| 2    | scan could not run: bad path, unknown check, usage error  |

Other commands:

```bash
repodoctor checks     # list every check and the rules it can emit
repodoctor version    # version, commit, Go toolchain
```

### Verbose output

`--verbose` explains each finding and says what to do about it:

```
$ repodoctor scan ~/code/shop --only docker --verbose
...
⚠ Final stage does not set a non-root USER               Dockerfile:7  docker.root-user
    No USER instruction was found in the final stage, so the container runs as root unless the base image changes the user. A process running as root inside a container has more power than it needs if it is compromised.
    fix: Create an unprivileged user (for example `RUN adduser --system --no-create-home app`) and add `USER app` before the entrypoint.
...
```

### JSON output

```bash
repodoctor scan . --format json --output report.json
```

```json
{
  "tool": { "name": "repodoctor", "version": "0.1.0" },
  "path": "/home/me/code/shop",
  "started_at": "2026-09-27T10:00:00Z",
  "duration_ms": 4,
  "profile": {
    "languages": [
      { "name": "Go", "evidence": "go.mod", "files": 1 },
      { "name": "JavaScript", "evidence": "package.json", "files": 0 }
    ],
    "package_managers": [
      { "name": "go modules", "manifest": "go.mod" },
      { "name": "npm", "manifest": "package.json" }
    ],
    "manifests": ["go.mod", "package.json"]
  },
  "stats": { "files": 7, "directories": 1, "total_bytes": 412, "skipped_dirs": 0 },
  "checks": ["project", "docker", "env"],
  "diagnostics": [
    {
      "id": "docker.root-user",
      "title": "Final stage does not set a non-root USER",
      "severity": "WARN",
      "description": "No USER instruction was found in the final stage, ...",
      "file": "Dockerfile",
      "line": 7,
      "recommendation": "Create an unprivileged user ..."
    }
  ],
  "summary": { "info": 6, "warn": 9, "error": 0, "score": 73, "grade": "C" }
}
```

Every diagnostic carries the same seven fields: `id`, `title`, `severity`,
`description`, `file` (slash-separated, relative to the scanned root), `line`
(1-based, omitted when the finding concerns the whole file or repository) and
`recommendation`.

### In CI

```yaml
- run: go run github.com/sssamridhi/repodoctor/cmd/repodoctor@latest scan . --fail-on warn
```

## Checks

Rule IDs are stable and part of the CLI contract. Severities are fixed per
rule: INFO reports a fact or a passing check, WARN a likely problem worth
reviewing, ERROR a definite problem.

### project

| Rule                       | Severity | Fires when                                                           |
|----------------------------|----------|----------------------------------------------------------------------|
| `project.language`         | INFO     | a language is detected from a manifest or from source-file counts    |
| `project.package-manager`  | INFO     | a package manager is detected (npm/pnpm/yarn/bun via `packageManager` or lockfile, poetry/pdm/uv/pipenv/pip, cargo, maven, gradle, bundler, composer, nuget, mix, pub, swiftpm, go modules, deno) |
| `project.lockfile-missing` | WARN     | a manifest whose ecosystem expects a lockfile has none next to it    |
| `project.unknown`          | WARN     | no manifest and no recognizable source files                          |

### docker

| Rule                          | Severity | Fires when                                                                 |
|-------------------------------|----------|----------------------------------------------------------------------------|
| `docker.present`              | INFO     | a `Dockerfile`, `Dockerfile.*` or `*.Dockerfile` is found                  |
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
| `env.file-not-ignored` | WARN     | such a file exists and no `.gitignore` rule (in any parent directory) matches it |
| `env.example-missing`  | WARN     | a directory has env files but no `.env.example`, `.env.sample`, `.env.template` or `.env.dist` |

`.gitignore` evaluation supports negation, anchoring, directory-only
patterns, globs and `**`, and nested `.gitignore` files override parent ones.

## How it works

```
path -> repo.Index (one walk) -> repo.Detect (profile) -> engine (checks in a worker pool) -> report
```

- The filesystem is walked exactly once into an immutable index that all
  checks share; `.git`, `node_modules`, `vendor`, virtualenvs and build
  output are pruned.
- Checks implement a small interface (`ID`, `Description`, `Rules`, `Run`)
  and declare their rules up front. The engine drops any diagnostic whose
  rule was not declared and reports it as a check error, so typos cannot
  ship silently.
- Checks run concurrently, bounded by `--jobs`. A panicking or failing check
  is reported in the output and never aborts the scan.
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
make bench       # index walk, gitignore matcher and full-scan benchmarks
make scan        # build and scan this repository
```

The only runtime dependency is [Cobra](https://github.com/spf13/cobra).
Everything else is the Go standard library.

## Roadmap

- **M2** `docs` (README, LICENSE), `tests` (test configuration per
  ecosystem), `ci` (GitHub Actions workflows), `secrets`, `todo`,
  `largefiles`; a shared concurrent content pass so each file is read once.
- **M3** git awareness (tracked files, `.gitignore`-aware walk),
  repository statistics, `.repodoctor.yml` configuration.
- **M4** `repodoctor github owner/repo` via the GitHub REST API.
- **M5** `repodoctor history` backed by SQLite, with scan-to-scan diffs.
- **M6** `repodoctor report --format sarif` and a GitHub Action that
  uploads results to code scanning and comments on pull requests.
- **M7** external plugin checks and dependency vulnerability lookups
  through OSV.dev.

## License

MIT. See [LICENSE](LICENSE).

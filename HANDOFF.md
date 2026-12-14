# RepoDoctor: handoff notes

Start here when you pick this project up again, whether on a new computer, after
a long break, or in a fresh Claude Code session. Everything about how the code
works is in [README.md](README.md) (what it does and how to use it) and
[docs/DESIGN.md](docs/DESIGN.md) (architecture and the reasons behind it). This
file covers what is not in those two: where the project stands, how to set it
up on a new machine, how work has been done so far, and what to do next.

## What this project is

RepoDoctor is a command-line tool written in Go that examines a code repository
and reports its health. It detects languages and package managers, finds
missing files (README, LICENSE, tests, CI, `.gitignore`) and configuration
mistakes (Dockerfile, GitHub Actions, `.env`), leaked secrets, large files,
TODO markers and vulnerable dependencies. It ends with a score out of 100 and a
letter grade.

```bash
repodoctor scan .                          # scan a local folder
repodoctor github spf13/cobra              # scan a GitHub repo without cloning
repodoctor scan . --online                 # also check dependencies on OSV.dev
repodoctor scan . --save && repodoctor history --diff   # track changes over time
repodoctor scan . --format sarif           # for GitHub code scanning
```

It is also a GitHub Action (`action.yml`) that uploads findings to code
scanning and comments on pull requests.

## Where it stands (2026-12-14)

- **All seven planned milestones are done**, plus a README refresh. The
  milestones were: CLI and first checks, content checks, git and config, GitHub
  scans, SQLite history, SARIF/Markdown/Action, and plugins/OSV.
- 12 built-in checks, 6 commands (`scan`, `github`, `history`, `report`,
  `checks`, `version`).
- CI is green on Ubuntu and Windows, including a job that runs the Action
  itself. RepoDoctor scans itself at 100/100.
- Every change is committed and pushed. The working tree was clean when these
  notes were written.
- **GitHub:** `https://github.com/sssamridhi/repodoctor`. It is a **private**
  repository: creating it as public was refused once because of an email
  address in the commit metadata, so it was created private and commits now use
  the GitHub no-reply address. Make it public yourself in Settings → General
  when you are ready.
- Dependabot is configured (`.github/dependabot.yml`) and will open pull
  requests for Go modules and GitHub Actions updates.

## What this folder contains, and what it does not

This folder is the whole project, including its full git history in `.git/`.
The git settings travel with it: the remote, the `main` branch, and the
repo-local commit name and email, which is your GitHub no-reply address.
`bin/` only holds a compiled binary; it is ignored by git and safe to delete.

These live **outside** the folder and must be set up again on a new machine:

| Needed for | What | How |
|---|---|---|
| Building and testing | Go **1.26 or newer** (developed with Go 1.27.1) | Install from https://go.dev/dl/ and make sure `go version` works in a new terminal. |
| Building | Go module dependencies (Cobra, pflag, yaml, modernc SQLite) | `go mod download` inside the folder, with internet. `go build` also downloads them automatically. |
| Committing | Git | https://git-scm.com/downloads (Git Bash is included on Windows). |
| Pushing, PRs, CI status | GitHub login | Install the GitHub CLI (https://cli.github.com) and run `gh auth login`. Git can also use the browser login when you first push. |
| Optional | `make` | The Makefile is a convenience only; every target is a single `go` command you can run directly (see below). |

Nothing else is needed: no database server, no C compiler (SQLite is pure Go)
and no API keys. `GITHUB_TOKEN` is optional, only to scan private repositories
or raise the GitHub API rate limit.

## Setting up on the new machine

1. Copy this folder anywhere on the computer's own disk, for example
   `D:\projects\repodoc`. The folder name does not matter to Go or git. Do not
   work directly from a FAT32 pen drive: those drives do not record file
   owners, so git refuses with "detected dubious ownership" and `go build`
   then fails with "error obtaining VCS status". If you must work from such a
   drive, run `git config --global --add safe.directory F:/repodoc` (with the
   drive's letter).
2. Install Go and Git (table above), then open a terminal in the folder:

   ```bash
   go version              # must print go1.26 or newer
   git status              # should say "On branch main", nothing to commit
   go mod download
   go build ./...
   go test ./...           # all packages should print "ok"
   go run ./cmd/repodoctor scan .    # should end with "Health 100/100 (A)"
   ```

3. Connect to GitHub: `gh auth login`, then `git fetch` to check it works.
   If you clone fresh from GitHub instead of copying this folder, set the
   commit identity again, because it is stored per repository:

   ```bash
   git config user.name "sssamridhi"
   git config user.email "<your id>+sssamridhi@users.noreply.github.com"   # GitHub → Settings → Emails
   ```

4. Optional: install the binary on your PATH with
   `go install ./cmd/repodoctor`.

Windows note: `make test` and CI on Linux use `-race`, which needs a C
compiler. On Windows run plain `go test ./...` instead.

## How work has been done (keep doing it this way)

After every change, before committing:

```bash
gofmt -s -l .        # must print nothing (gofmt -s -w . fixes it)
go vet ./...
go test ./...
```

Commit only after all three pass. In the past, chaining commands with `&&` did
not stop on a failing test, and broken commits got pushed. Then:

- Keep commits atomic, with messages like `feat: ...`, `fix: ...`, `docs: ...`,
  `test: ...` and `perf: ...`.
- Update README examples and `docs/DESIGN.md` when behavior changes.
- Push to `main`, then check CI: `gh run list --limit 3`.

Conventions that matter:

- **Never put a realistic secret in a test file.** Build fake tokens from
  fragments, for example `"sk_li" + "ve_..."`. Otherwise RepoDoctor's own
  self-scan in CI flags them, and GitHub push protection may reject the push.
- **Rules have fixed severities and stable IDs** (`<check>.<rule>`). IDs are
  part of the CLI contract, used by `.repodoctor.yml`, SARIF and history, so do
  not rename them casually.
- **Adding a check:** create `internal/checks/<name>/`, implement `check.Check`
  (`ID`, `Description`, `Rules`, `Run`), add it to `internal/checks/all.go`,
  write tests next to it, and add its rule table to the README.
- **Scans stay offline by default.** Anything that calls the network goes
  behind `--online` (see `check.Context.Online`).
- The JSON report, SARIF and history all derive from one `diag.Report`, so new
  data belongs there and every output picks it up.

## Map of the code

| Path | What it is |
|---|---|
| `cmd/repodoctor/` | Entry point: Ctrl-C handling, exit code |
| `internal/cli/` | Cobra commands and flags; `scan.go` holds the shared scan path |
| `internal/engine/` | Runs checks concurrently, builds the report and score |
| `internal/check/` | The `Check` interface, the shared `Context`, rule registry |
| `internal/checks/*/` | One package per check |
| `internal/repo/` | Single file walk, stats, language/package-manager detection |
| `internal/content/` | Parallel file-content scanner used by content checks |
| `internal/gitinfo/`, `internal/gitignore/` | Git data via the git CLI; `.gitignore` matching |
| `internal/config/` | `.repodoctor.yml` |
| `internal/github/`, `internal/hosting/` | GitHub API client, safe tarball extraction, remote metadata |
| `internal/history/` | SQLite history and scan diffs |
| `internal/report/` | Table, JSON, SARIF and Markdown renderers |
| `internal/plugin/` | External `repodoctor-check-<id>` plugins |
| `internal/deps/`, `internal/osv/` | Lockfile parsers and the OSV.dev client |
| `action.yml` | The composite GitHub Action |
| `examples/plugins/` | A complete example plugin |

## Not yet verified

- **Uploading SARIF to code scanning and posting the PR comment** have never
  run for real. Code scanning on a private repository needs GitHub Advanced
  Security, so CI runs the Action with both turned off. Once the repository is
  public, add the workflow from the README to a test repository, open a pull
  request, and check that alerts and the comment appear.
- `go install github.com/sssamridhi/repodoctor/cmd/repodoctor@latest` and
  `uses: sssamridhi/repodoctor@main` only work for other people once the
  repository is public.

## What to do next

Roughly in order of value. Each is a self-contained piece of work.

### Release it

1. **Make the repository public** (Settings → General → Danger Zone).
2. **Tag `v0.1.0`** and change the README to `sssamridhi/repodoctor@v0.1.0`,
   so users are not on a moving `main`. The Makefile already stamps the
   version from `git describe`.
3. **Publish binaries** for Windows, macOS and Linux with GoReleaser in a
   release workflow, so people do not need Go installed. Later: a Homebrew tap
   and a Scoop bucket.
4. **Test the Action on a real pull request** (see "Not yet verified").

### Improve what exists

- **`history prune`:** `Store.Prune` exists in `internal/history` but no
  command exposes it, so the database grows forever.
- **SARIF for subfolder scans:** locations are relative to the scanned folder,
  so scanning `./services/api` gives wrong paths in code scanning. Add a path
  prefix option.
- **More lockfiles for `vulns`:** `yarn.lock`, `pnpm-lock.yaml`,
  `poetry.lock`, `Pipfile.lock`, `uv.lock`, `Gemfile.lock`, `composer.lock`,
  `packages.lock.json`.
- **Cache OSV results** for a few hours in the history database, so repeated
  `--online` scans are fast and work briefly offline.
- **Config options** for `online` and for allowing or blocking specific
  plugins in `.repodoctor.yml`.
- **Better version comparison** in `internal/osv` (real SemVer and PEP 440)
  for unusual version strings.

### New checks (ideas)

- **Community files:** CODEOWNERS, SECURITY.md, CONTRIBUTING.md, issue and PR
  templates.
- **More GitHub Actions lint:** `${{ github.event.* }}` used inside `run:`
  (script injection), secrets passed to untrusted actions, missing
  `timeout-minutes`.
- **Infrastructure files:** Kubernetes manifests (privileged pods, no resource
  limits), Terraform (public buckets), docker-compose.
- **License compatibility:** dependency licenses against the project license.
- **Editor and formatting config:** `.editorconfig`, formatter config present
  for the detected languages.

### Bigger directions

- **GitLab and Bitbucket support:** `internal/hosting.Metadata` is already
  neutral, so only an API client and a command are needed.
- **An HTML report** with charts of the score over time from history.
- **A public Go API:** move `diag` and `check` to `pkg/` so other programs can
  embed RepoDoctor or write in-process checks.
- **Organization scans:** `repodoctor github my-org` scanning every
  repository, with a summary table.

## Continuing with Claude Code

Open this folder in Claude Code and say something like: "Read HANDOFF.md and
docs/DESIGN.md, then do X from the What to do next list." Claude's notes from
earlier sessions were stored on the old computer, outside this folder; the
facts that mattered are already in this file:

- Go was not on PATH on the old machine. That is no longer relevant once Go is
  installed normally.
- Commits use the no-reply email, and the repository is private.
- On Windows Git Bash, very large heredocs and backslash escapes inside
  heredoc'd scripts were unreliable. Writing and editing files directly works
  better.

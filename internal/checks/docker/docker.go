// Package docker finds Dockerfiles and Compose files and lints Dockerfiles
// for the mistakes that most often reach production: unpinned base images,
// running as root, a missing .dockerignore, ADD where COPY was meant, and
// apt caches baked into image layers.
package docker

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/dockerfile"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// Rules emitted by this check.
var (
	RulePresent = check.Rule{
		ID: "docker.present", Severity: diag.Info,
		Summary: "Dockerfile found",
	}
	RuleCompose = check.Rule{
		ID: "docker.compose", Severity: diag.Info,
		Summary: "Compose file found",
	}
	RuleUnpinnedBaseImage = check.Rule{
		ID: "docker.unpinned-base-image", Severity: diag.Warn,
		Summary: "Base image has no tag or uses :latest",
	}
	RuleRootUser = check.Rule{
		ID: "docker.root-user", Severity: diag.Warn,
		Summary: "Final stage runs as root",
	}
	RuleDockerignoreMissing = check.Rule{
		ID: "docker.dockerignore-missing", Severity: diag.Warn,
		Summary: "No .dockerignore next to the Dockerfile",
	}
	RuleAddInsteadOfCopy = check.Rule{
		ID: "docker.add-instead-of-copy", Severity: diag.Warn,
		Summary: "ADD used for a plain local file",
	}
	RuleAptCache = check.Rule{
		ID: "docker.apt-cache", Severity: diag.Warn,
		Summary: "apt-get install without removing the apt lists",
	}
)

// Check implements check.Check.
type Check struct{}

// New returns the docker check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "docker" }

// Description implements check.Check.
func (Check) Description() string {
	return "Finds Dockerfiles and Compose files and lints Dockerfiles for common mistakes"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule {
	return []check.Rule{
		RulePresent, RuleCompose, RuleUnpinnedBaseImage, RuleRootUser,
		RuleDockerignoreMissing, RuleAddInsteadOfCopy, RuleAptCache,
	}
}

// IsDockerfile reports whether f is named like a Dockerfile: Dockerfile,
// Dockerfile.dev, api.Dockerfile (case-insensitive). Documentation files
// such as Dockerfile.md are excluded.
func IsDockerfile(f repo.File) bool {
	b := strings.ToLower(f.Base())
	switch f.Ext() {
	case ".md", ".txt", ".rst", ".adoc", ".html", ".htm":
		return false
	}
	return b == "dockerfile" || strings.HasPrefix(b, "dockerfile.") || strings.HasSuffix(b, ".dockerfile")
}

// IsCompose reports whether f is a Docker Compose file.
func IsCompose(f repo.File) bool {
	switch strings.ToLower(f.Base()) {
	case "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml":
		return true
	}
	return false
}

// Run implements check.Check.
func (Check) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	var out []diag.Diagnostic
	var errs []error

	for _, f := range rc.Index.Match(IsCompose) {
		out = append(out, RuleCompose.Diag(diag.Diagnostic{
			Title:       "Compose file found",
			Description: fmt.Sprintf("%s defines a Docker Compose project.", f.Path),
			File:        f.Path,
		}))
	}

	for _, f := range rc.Index.Match(IsDockerfile) {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		content, err := rc.Index.Read(f.Path)
		if err != nil {
			errs = append(errs, fmt.Errorf("read %s: %w", f.Path, err))
			continue
		}
		ins := dockerfile.ParseString(string(content))
		// A file named exactly Dockerfile is always one. Variant names such
		// as Dockerfile.dev or api.Dockerfile are only trusted when the
		// content has a FROM, so dockerfile.go or dockerfile.py are skipped.
		if !strings.EqualFold(f.Base(), "Dockerfile") && !hasFrom(ins) {
			continue
		}
		out = append(out, RulePresent.Diag(diag.Diagnostic{
			Title:       "Dockerfile found",
			Description: fmt.Sprintf("%s builds a container image.", f.Path),
			File:        f.Path,
		}))
		if !rc.Index.Has(repo.Sibling(f, ".dockerignore")) {
			out = append(out, RuleDockerignoreMissing.Diag(diag.Diagnostic{
				Title:          "No .dockerignore next to " + f.Base(),
				Description:    "Without a .dockerignore the whole directory, including .git, local .env files and build output, is sent to the daemon as build context. Builds are slower and secrets can end up in the image.",
				File:           f.Path,
				Recommendation: "Add a .dockerignore that excludes .git, node_modules, .env* and build artifacts.",
			}))
		}
		out = append(out, lint(f.Path, ins)...)
	}
	return out, errors.Join(errs...)
}

func hasFrom(ins []dockerfile.Instruction) bool {
	for _, in := range ins {
		if in.Cmd == "FROM" {
			return true
		}
	}
	return false
}

type stage struct {
	from  dockerfile.From
	start int // index of the FROM instruction
	line  int
}

// lint applies the instruction-level rules to one parsed Dockerfile.
func lint(file string, ins []dockerfile.Instruction) []diag.Diagnostic {
	var out []diag.Diagnostic

	var stages []stage
	for i, in := range ins {
		if fr, ok := in.From(); ok {
			stages = append(stages, stage{from: fr, start: i, line: in.Line})
		}
	}
	aliases := map[string]int{}
	for i, s := range stages {
		if s.from.Alias != "" {
			aliases[s.from.Alias] = i
		}
	}

	for i, s := range stages {
		img := strings.ToLower(s.from.Image)
		if img == "scratch" || s.from.Digest != "" {
			continue
		}
		if parent, ok := aliases[img]; ok && parent < i {
			continue // FROM builder
		}
		if s.from.Tag != "" && s.from.Tag != "latest" {
			continue
		}
		title := fmt.Sprintf("Base image %s has no tag", s.from.Image)
		if s.from.Tag == "latest" {
			title = fmt.Sprintf("Base image %s uses :latest", s.from.Image)
		}
		out = append(out, RuleUnpinnedBaseImage.Diag(diag.Diagnostic{
			Title:          title,
			Description:    "An untagged or :latest base image changes underneath you, so the same Dockerfile produces different images over time and builds are not reproducible.",
			File:           file,
			Line:           s.line,
			Recommendation: fmt.Sprintf("Pin a version tag (for example %s:<version>) or a digest (%s@sha256:...).", s.from.Image, s.from.Image),
		}))
	}

	if len(stages) > 0 {
		user, line := effectiveUser(ins, stages, aliases, len(stages)-1, map[int]bool{})
		switch {
		case user == "":
			out = append(out, RuleRootUser.Diag(diag.Diagnostic{
				Title:          "Final stage does not set a non-root USER",
				Description:    "No USER instruction was found in the final stage, so the container runs as root unless the base image changes the user. A process running as root inside a container has more power than it needs if it is compromised.",
				File:           file,
				Line:           stages[len(stages)-1].line,
				Recommendation: "Create an unprivileged user (for example `RUN adduser --system --no-create-home app`) and add `USER app` before the entrypoint.",
			}))
		case isRoot(user):
			out = append(out, RuleRootUser.Diag(diag.Diagnostic{
				Title:          "Final stage runs as root (USER " + user + ")",
				Description:    "The last USER instruction in the final stage switches back to root, so the container's main process runs with full privileges.",
				File:           file,
				Line:           line,
				Recommendation: "Switch to an unprivileged user after any steps that need root.",
			}))
		}
	}

	for _, in := range ins {
		switch in.Cmd {
		case "ADD":
			fields := in.Fields()
			if len(fields) < 2 {
				continue
			}
			for _, src := range fields[:len(fields)-1] {
				if isURL(src) || isArchive(src) {
					continue
				}
				out = append(out, RuleAddInsteadOfCopy.Diag(diag.Diagnostic{
					Title:          "ADD used to copy " + src,
					Description:    "ADD auto-extracts archives and fetches URLs, which is surprising when all you want is to copy a local file. COPY does exactly what it says.",
					File:           file,
					Line:           in.Line,
					Recommendation: "Use COPY for local files and directories; reserve ADD for URLs and archives you intend to extract.",
				}))
				break
			}
		case "RUN":
			text := strings.ToLower(in.Args + "\n" + strings.Join(in.Heredocs, "\n"))
			if aptInstall.MatchString(text) && !strings.Contains(text, "rm -rf /var/lib/apt/lists") {
				out = append(out, RuleAptCache.Diag(diag.Diagnostic{
					Title:          "apt-get install leaves the package lists in the layer",
					Description:    "The apt package index downloaded by apt-get update stays in this layer, adding tens of megabytes to the image for no benefit.",
					File:           file,
					Line:           in.Line,
					Recommendation: "Finish the same RUN with `&& rm -rf /var/lib/apt/lists/*` and pass --no-install-recommends.",
				}))
			}
		}
	}
	return out
}

// effectiveUser returns the user the given stage ends with, following
// FROM <alias> to parent stages, and the line of the USER instruction.
func effectiveUser(ins []dockerfile.Instruction, stages []stage, aliases map[string]int, idx int, seen map[int]bool) (string, int) {
	if seen[idx] {
		return "", 0
	}
	seen[idx] = true
	end := len(ins)
	if idx+1 < len(stages) {
		end = stages[idx+1].start
	}
	for j := end - 1; j > stages[idx].start; j-- {
		if ins[j].Cmd == "USER" {
			return strings.TrimSpace(ins[j].Args), ins[j].Line
		}
	}
	if parent, ok := aliases[strings.ToLower(stages[idx].from.Image)]; ok && parent < idx {
		return effectiveUser(ins, stages, aliases, parent, seen)
	}
	return "", 0
}

func isRoot(user string) bool {
	name, _, _ := strings.Cut(user, ":")
	return name == "root" || name == "0"
}

var aptInstall = regexp.MustCompile(`(?:^|[\s;&|(])apt(?:-get)?\s+(?:-\S+\s+)*install\b`)

func isURL(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "git@")
}

// isArchive reports whether ADD would auto-extract the source. Docker
// recognizes identity, gzip, bzip2 and xz compressed tar archives.
func isArchive(s string) bool {
	l := strings.ToLower(s)
	for _, suffix := range []string{".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".gz", ".bz2", ".xz"} {
		if strings.HasSuffix(l, suffix) {
			return true
		}
	}
	return false
}

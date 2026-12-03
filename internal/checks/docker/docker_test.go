package docker_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/docker"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

func run(t *testing.T, files map[string]string) []diag.Diagnostic {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rc := &check.Context{Root: root, Index: ix, Profile: repo.Detect(ix)}
	ds, err := docker.New().Run(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	diag.Sort(ds)
	return ds
}

func ids(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+"@"+d.Location())
	}
	return strings.Join(out, " ")
}

func find(ds []diag.Diagnostic, id string) (diag.Diagnostic, bool) {
	for _, d := range ds {
		if d.ID == id {
			return d, true
		}
	}
	return diag.Diagnostic{}, false
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(docker.New()); err != nil {
		t.Fatal(err)
	}
}

func TestNoDockerfile(t *testing.T) {
	if ds := run(t, map[string]string{"go.mod": "module x"}); len(ds) != 0 {
		t.Errorf("expected no diagnostics, got %q", ids(ds))
	}
}

func TestCleanDockerfile(t *testing.T) {
	ds := run(t, map[string]string{
		"Dockerfile": `FROM golang:1.22-alpine AS build
WORKDIR /src
COPY . .
RUN go build -o /app ./cmd/app

FROM gcr.io/distroless/static:nonroot
COPY --from=build /app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]
`,
		".dockerignore": ".git\n",
	})
	if got := ids(ds); got != "docker.present@Dockerfile" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestBadDockerfile(t *testing.T) {
	ds := run(t, map[string]string{
		"Dockerfile": `FROM golang AS build
WORKDIR /src
ADD . /src
RUN apt-get update && apt-get install -y curl
FROM ubuntu:latest
COPY --from=build /src/app /app
ADD https://example.com/x.tgz /tmp/
ADD vendor.tar.gz /opt/
`,
	})
	want := strings.Join([]string{
		"docker.dockerignore-missing@Dockerfile",
		"docker.present@Dockerfile",
		"docker.unpinned-base-image@Dockerfile:1",
		"docker.add-instead-of-copy@Dockerfile:3",
		"docker.apt-cache@Dockerfile:4",
		"docker.root-user@Dockerfile:5",
		"docker.unpinned-base-image@Dockerfile:5",
	}, " ")
	if got := ids(ds); got != want {
		t.Errorf("diagnostics:\n got %s\nwant %s", got, want)
	}
	if d, _ := find(ds, "docker.unpinned-base-image"); d.Title != "Base image golang has no tag" {
		t.Errorf("first unpinned title = %q", d.Title)
	}
	for _, d := range ds {
		if d.ID == "docker.unpinned-base-image" && d.Line == 5 && d.Title != "Base image ubuntu uses :latest" {
			t.Errorf("latest title = %q", d.Title)
		}
	}
	if d, _ := find(ds, "docker.root-user"); !strings.Contains(d.Title, "does not set a non-root USER") || d.Severity != diag.Warn {
		t.Errorf("root-user = %+v", d)
	}
	if d, _ := find(ds, "docker.add-instead-of-copy"); d.Title != "ADD used to copy ." {
		t.Errorf("add title = %q", d.Title)
	}
}

func TestRootUserInheritedFromStage(t *testing.T) {
	ds := run(t, map[string]string{
		"Dockerfile": `FROM node:20-alpine AS base
RUN adduser -D app
USER app
FROM base AS final
COPY . .
CMD ["node", "server.js"]
`,
		".dockerignore": "",
	})
	if _, found := find(ds, "docker.root-user"); found {
		t.Errorf("USER inherited from parent stage should count: %q", ids(ds))
	}
	if _, found := find(ds, "docker.unpinned-base-image"); found {
		t.Errorf("FROM <stage> is not an unpinned image: %q", ids(ds))
	}
}

func TestExplicitRootUser(t *testing.T) {
	for _, user := range []string{"root", "0", "root:root", "0:0"} {
		ds := run(t, map[string]string{
			"Dockerfile":    "FROM alpine:3.20\nUSER app\nRUN echo hi\nUSER " + user + "\nCMD [\"sh\"]\n",
			".dockerignore": "",
		})
		d, found := find(ds, "docker.root-user")
		if !found || d.Line != 4 || !strings.Contains(d.Title, "runs as root") {
			t.Errorf("USER %s: diagnostics = %q (%+v)", user, ids(ds), d)
		}
	}
}

func TestDigestAndScratchArePinned(t *testing.T) {
	ds := run(t, map[string]string{
		"Dockerfile":    "FROM alpine@sha256:0123456789abcdef AS build\nFROM scratch\nCOPY --from=build /bin/sh /sh\nUSER 1000\n",
		".dockerignore": "",
	})
	if _, found := find(ds, "docker.unpinned-base-image"); found {
		t.Errorf("digest and scratch should not be flagged: %q", ids(ds))
	}
}

func TestAptCacheInHeredoc(t *testing.T) {
	bad := run(t, map[string]string{
		"Dockerfile":    "FROM debian:12\nRUN <<EOF\napt-get update\napt-get install -y curl\nEOF\nUSER 1000\n",
		".dockerignore": "",
	})
	if d, found := find(bad, "docker.apt-cache"); !found || d.Line != 2 {
		t.Errorf("heredoc apt install should be flagged: %q", ids(bad))
	}
	good := run(t, map[string]string{
		"Dockerfile":    "FROM debian:12\nRUN apt-get update && apt-get install -y --no-install-recommends curl \\\n && rm -rf /var/lib/apt/lists/*\nUSER 1000\n",
		".dockerignore": "",
	})
	if _, found := find(good, "docker.apt-cache"); found {
		t.Errorf("cleaned apt install should pass: %q", ids(good))
	}
	plain := run(t, map[string]string{
		"Dockerfile":    "FROM debian:12\nRUN apt install -y curl\nRUN echo apt-get installed\nUSER 1000\n",
		".dockerignore": "",
	})
	if n := strings.Count(ids(plain), "docker.apt-cache"); n != 1 {
		t.Errorf("want exactly one apt-cache finding, got %d in %q", n, ids(plain))
	}
}

func TestVariantNamesAndNestedDockerignore(t *testing.T) {
	ds := run(t, map[string]string{
		"api.Dockerfile":             "FROM alpine:3.20\nUSER 1000\n",
		"Dockerfile.dev":             "FROM alpine:3.20\nUSER 1000\n",
		"services/web/Dockerfile":    "FROM alpine:3.20\nUSER 1000\n",
		"services/web/.dockerignore": "",
		"notes/dockerfile.txt":       "not a dockerfile",
	})
	want := strings.Join([]string{
		"docker.dockerignore-missing@Dockerfile.dev",
		"docker.present@Dockerfile.dev",
		"docker.dockerignore-missing@api.Dockerfile",
		"docker.present@api.Dockerfile",
		"docker.present@services/web/Dockerfile",
	}, " ")
	if got := ids(ds); got != want {
		t.Errorf("diagnostics:\n got %s\nwant %s", got, want)
	}
}

func TestVariantNamesNeedAFromInstruction(t *testing.T) {
	ds := run(t, map[string]string{
		"internal/dockerfile/dockerfile.go": "package dockerfile\n\n// Parse reads a Dockerfile.\n",
		"scripts/dockerfile.py":             "import os\n",
		"Dockerfile":                        "",
		"Dockerfile.ci":                     "FROM alpine:3.20\nUSER 1000\n",
	})
	want := strings.Join([]string{
		"docker.dockerignore-missing@Dockerfile",
		"docker.present@Dockerfile",
		"docker.dockerignore-missing@Dockerfile.ci",
		"docker.present@Dockerfile.ci",
	}, " ")
	if got := ids(ds); got != want {
		t.Errorf("diagnostics:\n got %s\nwant %s", got, want)
	}
}

func TestCompose(t *testing.T) {
	ds := run(t, map[string]string{"compose.yaml": "services: {}\n"})
	if got := ids(ds); got != "docker.compose@compose.yaml" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestAddForms(t *testing.T) {
	ds := run(t, map[string]string{
		"Dockerfile": `FROM alpine:3.20
ADD --chown=app:app ["config.json", "/etc/app/"]
ADD --checksum=sha256:abc https://example.com/f /tmp/
ADD src.tar.xz /opt/
ADD git@github.com:org/repo.git /src
ADD onlyone
USER 1000
`,
		".dockerignore": "",
	})
	var lines []int
	for _, d := range ds {
		if d.ID == "docker.add-instead-of-copy" {
			lines = append(lines, d.Line)
		}
	}
	if len(lines) != 1 || lines[0] != 2 {
		t.Errorf("ADD findings at lines %v, want [2]", lines)
	}
}

func TestIsDockerfile(t *testing.T) {
	cases := map[string]bool{
		"Dockerfile":         true,
		"dockerfile":         true,
		"Dockerfile.prod":    true,
		"api.Dockerfile":     true,
		"build/Dockerfile":   true,
		"Dockerfile.txt":     false, // documentation, not a build file
		"dockerfile.md":      false,
		"docker-compose.yml": false,
		"Dockerfiles.md":     false,
		"MyDockerfile":       false,
	}
	for name, want := range cases {
		if got := docker.IsDockerfile(repo.File{Path: name}); got != want {
			t.Errorf("IsDockerfile(%q) = %v, want %v", name, got, want)
		}
	}
}

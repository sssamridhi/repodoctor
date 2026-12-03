package dockerfile

import (
	"strings"
	"testing"
)

func cmds(ins []Instruction) string {
	var out []string
	for _, in := range ins {
		out = append(out, in.Cmd)
	}
	return strings.Join(out, " ")
}

func TestParseBasic(t *testing.T) {
	src := `# syntax=docker/dockerfile:1
FROM golang:1.22 AS build
WORKDIR /src
RUN go build \
    -o /app \
    # a comment inside the continuation
    ./cmd

FROM --platform=linux/amd64 alpine
COPY --from=build /app /app
user nobody
ENTRYPOINT ["/app"]
`
	ins := ParseString(src)
	if got := cmds(ins); got != "FROM WORKDIR RUN FROM COPY USER ENTRYPOINT" {
		t.Fatalf("instructions = %q", got)
	}
	if ins[2].Args != "go build -o /app ./cmd" || ins[2].Line != 4 {
		t.Errorf("RUN = %+v", ins[2])
	}
	if len(ins[3].Flags) != 1 || ins[3].Flags[0] != "--platform=linux/amd64" || ins[3].Args != "alpine" || ins[3].Line != 9 {
		t.Errorf("second FROM = %+v", ins[3])
	}
	if len(ins[4].Flags) != 1 || ins[4].Flags[0] != "--from=build" || ins[4].Args != "/app /app" {
		t.Errorf("COPY = %+v", ins[4])
	}
	if ins[5].Cmd != "USER" || ins[5].Args != "nobody" {
		t.Errorf("USER = %+v", ins[5])
	}
	if f := ins[6].Fields(); len(f) != 1 || f[0] != "/app" {
		t.Errorf("ENTRYPOINT fields = %v", f)
	}
}

func TestParseHeredoc(t *testing.T) {
	src := "FROM ubuntu:22.04\n" +
		"RUN <<EOF\n" +
		"apt-get update\n" +
		"FROM not-an-instruction\n" +
		"EOF\n" +
		"COPY <<-\"CFG\" /etc/app.cfg\n" +
		"\tkey=value\n" +
		"\tCFG\n" +
		"USER app\n"
	ins := ParseString(src)
	if got := cmds(ins); got != "FROM RUN COPY USER" {
		t.Fatalf("instructions = %q", got)
	}
	if len(ins[1].Heredocs) != 1 || ins[1].Heredocs[0] != "apt-get update\nFROM not-an-instruction" {
		t.Errorf("RUN heredoc = %q", ins[1].Heredocs)
	}
	if len(ins[2].Heredocs) != 1 || ins[2].Heredocs[0] != "key=value" {
		t.Errorf("COPY heredoc = %q", ins[2].Heredocs)
	}
	if ins[3].Line != 9 {
		t.Errorf("USER line = %d, want 9", ins[3].Line)
	}
}

func TestParseUnterminatedHeredoc(t *testing.T) {
	ins := ParseString("FROM a:1\nRUN <<EOF\necho hi\n")
	if got := cmds(ins); got != "FROM RUN" {
		t.Fatalf("instructions = %q", got)
	}
	if ins[1].Heredocs[0] != "echo hi" {
		t.Errorf("heredoc = %q", ins[1].Heredocs)
	}
}

func TestParseEscapeDirective(t *testing.T) {
	src := "# escape=`\nFROM mcr.microsoft.com/windows/servercore:ltsc2022\nRUN dir C:\\ `\n  && echo hi\n"
	ins := ParseString(src)
	if got := cmds(ins); got != "FROM RUN" {
		t.Fatalf("instructions = %q", got)
	}
	if ins[1].Args != "dir C:\\ && echo hi" {
		t.Errorf("RUN args = %q", ins[1].Args)
	}
	// The directive is ignored once an instruction has been seen.
	ins = ParseString("FROM a:1\n# escape=`\nRUN x `\nRUN y\n")
	if got := cmds(ins); got != "FROM RUN RUN" {
		t.Errorf("late directive should be ignored: %q", got)
	}
}

func TestParseCRLF(t *testing.T) {
	ins := ParseString("FROM a:1\r\nRUN x \\\r\n  y\r\n")
	if len(ins) != 2 || ins[1].Args != "x y" {
		t.Errorf("CRLF parse = %+v", ins)
	}
}

func TestParseReader(t *testing.T) {
	ins, err := Parse(strings.NewReader("FROM a:1\n"))
	if err != nil || len(ins) != 1 {
		t.Errorf("Parse = %+v, %v", ins, err)
	}
}

func TestFrom(t *testing.T) {
	cases := []struct {
		args string
		want From
	}{
		{"golang:1.22-alpine AS builder", From{Image: "golang", Tag: "1.22-alpine", Alias: "builder"}},
		{"ubuntu", From{Image: "ubuntu"}},
		{"localhost:5000/app:v1", From{Image: "localhost:5000/app", Tag: "v1"}},
		{"ghcr.io/org/app@sha256:abc", From{Image: "ghcr.io/org/app", Digest: "sha256:abc"}},
		{"ghcr.io/org/app:1.0@sha256:abc", From{Image: "ghcr.io/org/app", Tag: "1.0", Digest: "sha256:abc"}},
		{"builder as Final", From{Image: "builder", Alias: "final"}},
		{"scratch", From{Image: "scratch"}},
	}
	for _, tc := range cases {
		got, ok := (Instruction{Cmd: "FROM", Args: tc.args}).From()
		if !ok || got != tc.want {
			t.Errorf("From(%q) = %+v, %v; want %+v", tc.args, got, ok, tc.want)
		}
	}
	if _, ok := (Instruction{Cmd: "RUN", Args: "x"}).From(); ok {
		t.Error("RUN should not parse as FROM")
	}
	if _, ok := (Instruction{Cmd: "FROM"}).From(); ok {
		t.Error("FROM without arguments should not parse")
	}
}

func TestFields(t *testing.T) {
	if f := (Instruction{Args: `["a", "b c"]`}).Fields(); len(f) != 2 || f[1] != "b c" {
		t.Errorf("JSON fields = %v", f)
	}
	if f := (Instruction{Args: `[not json`}).Fields(); len(f) != 2 || f[0] != "[not" {
		t.Errorf("malformed JSON should fall back to whitespace split: %v", f)
	}
	if f := (Instruction{Args: "a  b\tc"}).Fields(); len(f) != 3 {
		t.Errorf("fields = %v", f)
	}
}

func TestDirective(t *testing.T) {
	if k, v, ok := directive("# escape=`"); !ok || k != "escape" || v != "`" {
		t.Errorf("directive = %q %q %v", k, v, ok)
	}
	if k, v, ok := directive("#  Syntax = docker/dockerfile:1 "); !ok || k != "syntax" || v != "docker/dockerfile:1" {
		t.Errorf("directive = %q %q %v", k, v, ok)
	}
	if _, _, ok := directive("# just a comment"); ok {
		t.Error("plain comment is not a directive")
	}
	if _, _, ok := directive("# two words=x"); ok {
		t.Error("keys with spaces are not directives")
	}
}

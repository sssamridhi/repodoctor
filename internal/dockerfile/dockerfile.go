// Package dockerfile parses Dockerfiles into instructions. It handles
// comments, the escape parser directive, line continuations and heredocs,
// which is enough to lint instructions without mistaking script bodies for
// instructions.
package dockerfile

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
)

// Instruction is one Dockerfile instruction.
type Instruction struct {
	// Cmd is the upper-cased instruction name: FROM, RUN, COPY, ...
	Cmd string
	// Flags are the leading --key=value options, e.g. --platform=linux/amd64.
	Flags []string
	// Args is the rest of the instruction with continuation lines joined by
	// a single space. Heredoc bodies are not included.
	Args string
	// Heredocs holds the bodies of any <<EOF blocks attached to the
	// instruction, in order.
	Heredocs []string
	// Line is the 1-based line on which the instruction starts.
	Line int
}

// Fields splits Args on whitespace. For the JSON (exec) form it returns the
// decoded array elements instead.
func (in Instruction) Fields() []string {
	trimmed := strings.TrimSpace(in.Args)
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if json.Unmarshal([]byte(trimmed), &arr) == nil {
			return arr
		}
	}
	return strings.Fields(in.Args)
}

// From describes the base image of a FROM instruction.
type From struct {
	// Image is the repository without tag or digest: "golang",
	// "ghcr.io/org/app", or a stage alias such as "builder".
	Image string
	// Tag is the part after the colon, "" when absent.
	Tag string
	// Digest is the part after "@", "" when the image is not digest-pinned.
	Digest string
	// Alias is the stage name given with AS, lower-cased, or "".
	Alias string
}

// From parses a FROM instruction. ok is false for other instructions.
func (in Instruction) From() (f From, ok bool) {
	if in.Cmd != "FROM" {
		return From{}, false
	}
	fields := strings.Fields(in.Args)
	if len(fields) == 0 {
		return From{}, false
	}
	for j := 1; j+1 < len(fields); j++ {
		if strings.EqualFold(fields[j], "AS") {
			f.Alias = strings.ToLower(fields[j+1])
			break
		}
	}
	ref := fields[0]
	if i := strings.Index(ref, "@"); i >= 0 {
		f.Digest = ref[i+1:]
		ref = ref[:i]
	}
	// The tag is after the last ':' that follows the last '/', because a
	// registry host may carry a port ("localhost:5000/app").
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		f.Tag = ref[colon+1:]
		ref = ref[:colon]
	}
	f.Image = ref
	return f, true
}

// Parse reads a Dockerfile.
func Parse(r io.Reader) ([]Instruction, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return parseLines(lines), nil
}

// ParseString parses Dockerfile content held in memory.
func ParseString(s string) []Instruction {
	lines := strings.Split(s, "\n")
	// A trailing newline is a line terminator, not an extra empty line.
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return parseLines(lines)
}

func parseLines(lines []string) []Instruction {
	escape := byte('\\')
	var out []Instruction
	i := 0
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			i++
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			// Parser directives are only honored before the first instruction.
			if len(out) == 0 {
				if k, v, ok := directive(trimmed); ok && k == "escape" && (v == "`" || v == `\`) {
					escape = v[0]
				}
			}
			i++
			continue
		}

		start := i + 1
		// Gather continuation lines. Blank and comment lines inside a
		// continued instruction are dropped, as Docker does.
		var parts []string
		for i < len(lines) {
			line := strings.TrimRight(lines[i], " \t\r")
			i++
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.HasSuffix(line, string(escape)) {
				parts = append(parts, strings.TrimSpace(line[:len(line)-1]))
				continue
			}
			parts = append(parts, t)
			break
		}

		ins := Instruction{Line: start}
		cmd, rest, _ := strings.Cut(strings.Join(parts, " "), " ")
		ins.Cmd = strings.ToUpper(cmd)
		rest = strings.TrimSpace(rest)
		for rest != "" && strings.HasPrefix(rest, "--") {
			flag, tail, _ := strings.Cut(rest, " ")
			ins.Flags = append(ins.Flags, flag)
			rest = strings.TrimSpace(tail)
		}
		ins.Args = rest

		for _, h := range heredocMarkers(rest) {
			var body []string
			for i < len(lines) {
				line := strings.TrimRight(lines[i], "\r")
				i++
				if h.stripTabs {
					line = strings.TrimLeft(line, "\t")
				}
				if line == h.name {
					break
				}
				body = append(body, line)
			}
			ins.Heredocs = append(ins.Heredocs, strings.Join(body, "\n"))
		}
		out = append(out, ins)
	}
	return out
}

type heredoc struct {
	name      string
	stripTabs bool
}

// heredocMarkers finds every <<MARKER, <<-MARKER, <<"MARKER" token in the
// arguments of an instruction.
func heredocMarkers(args string) []heredoc {
	var out []heredoc
	for _, tok := range strings.Fields(args) {
		if !strings.HasPrefix(tok, "<<") {
			continue
		}
		name := tok[2:]
		strip := false
		if strings.HasPrefix(name, "-") {
			strip = true
			name = name[1:]
		}
		name = strings.Trim(name, `"'`)
		if name == "" {
			continue
		}
		out = append(out, heredoc{name: name, stripTabs: strip})
	}
	return out
}

// directive parses "# key=value" parser directives.
func directive(comment string) (key, value string, ok bool) {
	body := strings.TrimSpace(strings.TrimPrefix(comment, "#"))
	k, v, found := strings.Cut(body, "=")
	if !found {
		return "", "", false
	}
	k = strings.ToLower(strings.TrimSpace(k))
	v = strings.TrimSpace(v)
	if k == "" || strings.ContainsAny(k, " \t") {
		return "", "", false
	}
	return k, v, true
}

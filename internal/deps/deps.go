// Package deps extracts pinned dependency versions from lockfiles and
// manifests, in the package naming each ecosystem uses on OSV.dev.
//
// Supported: go.mod (Go), package-lock.json v1 to v3 (npm),
// requirements.txt with == pins (PyPI) and Cargo.lock (crates.io). Only
// exact versions are reported; ranges cannot be checked for
// vulnerabilities without resolving them.
package deps

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// OSV ecosystem names.
const (
	Go     = "Go"
	NPM    = "npm"
	PyPI   = "PyPI"
	Crates = "crates.io"
)

// Package is one pinned dependency.
type Package struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	// File is the lockfile, slash-separated; Line is 1-based or 0.
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
}

// parsers maps lockfile base names to parsers.
var parsers = map[string]func(data []byte) ([]Package, error){
	"go.mod":            parseGoMod,
	"package-lock.json": parsePackageLock,
	"requirements.txt":  parseRequirements,
	"Cargo.lock":        parseCargoLock,
}

// Supported reports whether the file at rel is a lockfile this package
// understands.
func Supported(rel string) bool {
	_, ok := parsers[path.Base(rel)]
	return ok
}

// Parse extracts the pinned dependencies from the lockfile at rel. The
// result is sorted by name and free of duplicates.
func Parse(rel string, data []byte) ([]Package, error) {
	parse, ok := parsers[path.Base(rel)]
	if !ok {
		return nil, fmt.Errorf("%s: unsupported lockfile", rel)
	}
	pkgs, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	seen := map[string]bool{}
	out := pkgs[:0]
	for _, p := range pkgs {
		key := p.Name + "@" + p.Version
		if p.Name == "" || p.Version == "" || seen[key] {
			continue
		}
		seen[key] = true
		p.File = rel
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Version < out[j].Version
	})
	return out, nil
}

func lines(data []byte, fn func(n int, line string)) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	n := 0
	for sc.Scan() {
		n++
		fn(n, sc.Text())
	}
}

// parseGoMod reads require directives. go.mod lists every module in the
// build (direct and, since Go 1.17, indirect), unlike go.sum, which also
// holds modules that were only considered. OSV records Go versions without
// the leading "v".
func parseGoMod(data []byte) ([]Package, error) {
	var out []Package
	inBlock := false
	lines(data, func(n int, line string) {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
			return
		case inBlock && fields[0] == ")":
			inBlock = false
			return
		case fields[0] == "require" && len(fields) == 2 && fields[1] == "(":
			inBlock = true
			return
		case fields[0] == "require" && len(fields) == 3:
			fields = fields[1:]
		case !inBlock || len(fields) != 2:
			return
		}
		out = append(out, Package{Ecosystem: Go, Name: fields[0], Version: strings.TrimPrefix(fields[1], "v"), Line: n})
	})
	return out, nil
}

// parsePackageLock reads npm lockfiles: the "packages" map of v2 and v3,
// or the nested "dependencies" tree of v1.
func parsePackageLock(data []byte) ([]Package, error) {
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
			Name    string `json:"name"`
			Link    bool   `json:"link"`
		} `json:"packages"`
		Dependencies map[string]npmV1Dep `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	lineOf := lineIndex(data)
	var out []Package
	if len(lock.Packages) > 0 {
		for key, p := range lock.Packages {
			i := strings.LastIndex(key, "node_modules/")
			if key == "" || p.Link || i < 0 {
				continue // the root project, workspace links
			}
			name := key[i+len("node_modules/"):]
			if p.Name != "" {
				name = p.Name // aliases: "node_modules/x": {"name": "real"}
			}
			out = append(out, Package{Ecosystem: NPM, Name: name, Version: p.Version, Line: lineOf(`"` + key + `"`)})
		}
		return out, nil
	}
	var walk func(deps map[string]npmV1Dep)
	walk = func(deps map[string]npmV1Dep) {
		for name, d := range deps {
			if !strings.HasPrefix(d.Version, "file:") && !strings.HasPrefix(d.Version, "link:") {
				out = append(out, Package{Ecosystem: NPM, Name: name, Version: d.Version, Line: lineOf(`"` + name + `"`)})
			}
			walk(d.Dependencies)
		}
	}
	walk(lock.Dependencies)
	return out, nil
}

type npmV1Dep struct {
	Version      string              `json:"version"`
	Dependencies map[string]npmV1Dep `json:"dependencies"`
}

// lineIndex returns a function giving the 1-based line of the first
// occurrence of a JSON key, or 0.
func lineIndex(data []byte) func(key string) int {
	return func(key string) int {
		i := bytes.Index(data, []byte(key+":"))
		if i < 0 {
			return 0
		}
		return bytes.Count(data[:i], []byte("\n")) + 1
	}
}

var requirementPin = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)(?:\[[^\]]*\])?\s*===?\s*([A-Za-z0-9.!+_-]+)\s*$`)

// parseRequirements reads "name==version" pins. Names are normalized as
// PEP 503 prescribes, which is how OSV stores PyPI packages.
func parseRequirements(data []byte) ([]Package, error) {
	var out []Package
	lines(data, func(n int, line string) {
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		if i := strings.Index(line, ";"); i >= 0 {
			line = line[:i] // environment markers
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			return
		}
		m := requirementPin.FindStringSubmatch(line)
		if m == nil {
			return
		}
		out = append(out, Package{Ecosystem: PyPI, Name: normalizePyPI(m[1]), Version: m[2], Line: n})
	})
	return out, nil
}

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

func normalizePyPI(name string) string {
	return strings.ToLower(pypiSeparators.ReplaceAllString(name, "-"))
}

// parseCargoLock reads [[package]] tables. Packages without a registry
// source are workspace members or path/git dependencies, which OSV does
// not track.
func parseCargoLock(data []byte) ([]Package, error) {
	var out []Package
	var cur Package
	var source string
	inPackage := false
	flush := func() {
		if inPackage && strings.HasPrefix(source, "registry+") {
			out = append(out, cur)
		}
	}
	lines(data, func(n int, line string) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			flush()
			inPackage = line == "[[package]]"
			cur, source = Package{Ecosystem: Crates}, ""
			return
		}
		if !inPackage {
			return
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return
		}
		value = strings.Trim(strings.TrimSpace(value), `"`)
		switch strings.TrimSpace(key) {
		case "name":
			cur.Name, cur.Line = value, n
		case "version":
			cur.Version = value
		case "source":
			source = value
		}
	})
	flush()
	return out, nil
}

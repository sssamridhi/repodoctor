// Package gitignore implements the subset of gitignore pattern matching that
// RepoDoctor needs: comments, negation, anchoring, directory-only patterns,
// single-segment globs and "**". It answers "would git ignore this path?"
// for hygiene checks, where the common patterns are what matter; it does
// not aim to be bug-for-bug compatible with git.
package gitignore

import (
	"bufio"
	"io"
	"path"
	"slices"
	"strings"
)

// Result is the outcome of matching a path against a pattern list.
type Result int

const (
	// NoMatch means no pattern applied; consult the parent .gitignore.
	NoMatch Result = iota
	// Ignored means the last matching pattern excludes the path.
	Ignored
	// Included means the last matching pattern re-includes the path ("!").
	Included
)

type pattern struct {
	segs    []string // glob segments; "**" matches zero or more directories
	negate  bool
	dirOnly bool
}

// Matcher holds the patterns of one .gitignore file.
type Matcher struct {
	patterns []pattern
}

// Parse reads a .gitignore file.
func Parse(r io.Reader) (*Matcher, error) {
	m := &Matcher{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if p, ok := parseLine(sc.Text()); ok {
			m.patterns = append(m.patterns, p)
		}
	}
	return m, sc.Err()
}

// ParseString parses .gitignore content held in memory.
func ParseString(s string) *Matcher {
	m, _ := Parse(strings.NewReader(s))
	return m
}

// Len returns the number of patterns.
func (m *Matcher) Len() int {
	if m == nil {
		return 0
	}
	return len(m.patterns)
}

func parseLine(line string) (pattern, bool) {
	// Trailing spaces are ignored (escaped trailing spaces are not supported).
	line = strings.TrimRight(line, " \t\r")
	if line == "" || strings.HasPrefix(line, "#") {
		return pattern{}, false
	}
	var p pattern
	if strings.HasPrefix(line, "!") {
		p.negate = true
		line = line[1:]
	}
	if len(line) > 1 && line[0] == '\\' && (line[1] == '#' || line[1] == '!') {
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")
	if line == "" {
		return pattern{}, false
	}
	segs := strings.Split(line, "/")
	if !anchored {
		// A pattern without a slash matches at any depth.
		segs = append([]string{"**"}, segs...)
	}
	p.segs = segs
	return p, true
}

// Match reports how the patterns treat rel, a slash-separated path relative
// to the directory holding the .gitignore. isDir says whether rel names a
// directory. Later patterns override earlier ones, as in git.
func (m *Matcher) Match(rel string, isDir bool) Result {
	if m == nil {
		return NoMatch
	}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return NoMatch
	}
	segs := strings.Split(rel, "/")
	res := NoMatch
	for _, p := range m.patterns {
		if !p.matches(segs, isDir) {
			continue
		}
		if p.negate {
			res = Included
		} else {
			res = Ignored
		}
	}
	return res
}

// matches reports whether the pattern matches the path or one of its parent
// directories. Matching a parent excludes everything beneath it, which is
// how git treats "build/" or "node_modules".
func (p pattern) matches(segs []string, isDir bool) bool {
	for k := 1; k <= len(segs); k++ {
		if !matchSegs(p.segs, segs[:k]) {
			continue
		}
		// A directory-only pattern that matched the final segment needs the
		// path itself to be a directory; parent segments always are.
		if p.dirOnly && k == len(segs) && !isDir {
			continue
		}
		return true
	}
	return false
}

func matchSegs(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(segs); i++ {
			if matchSegs(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegs(pat[1:], segs[1:])
}

// Stack evaluates paths against every .gitignore in a tree, from the root
// down, so deeper files override shallower ones as git does.
type Stack struct {
	entries []stackEntry
}

type stackEntry struct {
	dir string // slash path relative to the root, "" for the root itself
	m   *Matcher
}

// Add registers the .gitignore found in dir ("" or "." for the root).
func (s *Stack) Add(dir string, m *Matcher) {
	dir = strings.Trim(dir, "/")
	if dir == "." {
		dir = ""
	}
	s.entries = append(s.entries, stackEntry{dir: dir, m: m})
	slices.SortStableFunc(s.entries, func(a, b stackEntry) int {
		return strings.Compare(a.dir, b.dir)
	})
}

// Ignored reports whether git would ignore rel, a slash path relative to
// the root, given every registered .gitignore that applies to it.
func (s *Stack) Ignored(rel string, isDir bool) bool {
	if s == nil {
		return false
	}
	rel = strings.Trim(rel, "/")
	res := NoMatch
	for _, e := range s.entries {
		sub := rel
		if e.dir != "" {
			if !strings.HasPrefix(rel, e.dir+"/") {
				continue
			}
			sub = rel[len(e.dir)+1:]
		}
		if r := e.m.Match(sub, isDir); r != NoMatch {
			res = r
		}
	}
	return res == Ignored
}

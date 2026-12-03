package repo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Language is a programming language detected in the repository.
type Language struct {
	Name string `json:"name"`
	// Evidence is the manifest that proved the language ("go.mod") or a
	// description of the file count when no manifest exists.
	Evidence string `json:"evidence"`
	// Files counts source files with this language's extensions.
	Files int `json:"files"`
}

// PackageManager is a dependency manager detected from a manifest file.
type PackageManager struct {
	Name     string `json:"name"`
	Manifest string `json:"manifest"`
	// Lockfile is the lockfile found next to the manifest, or "".
	Lockfile string `json:"lockfile,omitempty"`
}

// Profile is what the repository is made of.
type Profile struct {
	// Languages is ordered by evidence strength: manifest-backed first
	// (shallowest manifest wins), then by source-file count.
	Languages []Language `json:"languages"`
	// PackageManagers lists one entry per manifest, shallowest first, so a
	// monorepo with several package.json files reports all of them.
	PackageManagers []PackageManager `json:"package_managers"`
	// Manifests are the paths of every dependency manifest found.
	Manifests []string `json:"manifests"`
}

// HasLanguage reports whether name was detected (case-insensitive).
func (p Profile) HasLanguage(name string) bool {
	return slices.ContainsFunc(p.Languages, func(l Language) bool { return strings.EqualFold(l.Name, name) })
}

// HasPackageManager reports whether name was detected (case-insensitive).
func (p Profile) HasPackageManager(name string) bool {
	return slices.ContainsFunc(p.PackageManagers, func(m PackageManager) bool { return strings.EqualFold(m.Name, name) })
}

// Summary renders a short human-readable line such as
// "Go (go.mod) · go modules" or "unknown project type".
func (p Profile) Summary() string {
	if len(p.Languages) == 0 {
		return "unknown project type"
	}
	langs := make([]string, 0, len(p.Languages))
	for _, l := range p.Languages {
		langs = append(langs, fmt.Sprintf("%s (%s)", l.Name, l.Evidence))
	}
	s := strings.Join(langs, ", ")
	var pms []string
	seen := map[string]bool{}
	for _, m := range p.PackageManagers {
		if !seen[m.Name] {
			seen[m.Name] = true
			pms = append(pms, m.Name)
		}
	}
	if len(pms) > 0 {
		s += " · " + strings.Join(pms, ", ")
	}
	return s
}

// manifestRule maps a manifest file to a language and package manager.
type manifestRule struct {
	base      string   // exact base name, or
	ext       string   // lower-cased extension
	language  string   // "" when the file only identifies a package manager
	pm        string   // "" when the file only identifies a language
	lockfiles []string // candidate lockfiles in the same directory
}

var manifestRules = []manifestRule{
	{base: "go.mod", language: "Go", pm: "go modules", lockfiles: []string{"go.sum"}},
	{base: "package.json", language: "JavaScript", pm: "npm"}, // refined by nodePackageManager
	{base: "tsconfig.json", language: "TypeScript"},
	{base: "deno.json", language: "TypeScript", pm: "deno", lockfiles: []string{"deno.lock"}},
	{base: "deno.jsonc", language: "TypeScript", pm: "deno", lockfiles: []string{"deno.lock"}},
	{base: "pyproject.toml", language: "Python", pm: "pip"}, // refined by pythonPackageManager
	{base: "requirements.txt", language: "Python", pm: "pip"},
	{base: "setup.py", language: "Python", pm: "setuptools"},
	{base: "setup.cfg", language: "Python", pm: "setuptools"},
	{base: "Pipfile", language: "Python", pm: "pipenv", lockfiles: []string{"Pipfile.lock"}},
	{base: "Cargo.toml", language: "Rust", pm: "cargo", lockfiles: []string{"Cargo.lock"}},
	{base: "pom.xml", language: "Java", pm: "maven"},
	{base: "build.gradle", language: "Java", pm: "gradle"},
	{base: "build.gradle.kts", language: "Kotlin", pm: "gradle"},
	{base: "Gemfile", language: "Ruby", pm: "bundler", lockfiles: []string{"Gemfile.lock"}},
	{base: "composer.json", language: "PHP", pm: "composer", lockfiles: []string{"composer.lock"}},
	{ext: ".csproj", language: "C#", pm: "nuget"},
	{ext: ".fsproj", language: "F#", pm: "nuget"},
	{base: "mix.exs", language: "Elixir", pm: "mix", lockfiles: []string{"mix.lock"}},
	{base: "pubspec.yaml", language: "Dart", pm: "pub", lockfiles: []string{"pubspec.lock"}},
	{base: "Package.swift", language: "Swift", pm: "swiftpm", lockfiles: []string{"Package.resolved"}},
}

// extLanguages maps source extensions to languages for the fallback tally.
var extLanguages = map[string]string{
	".go":    "Go",
	".py":    "Python",
	".pyi":   "Python",
	".js":    "JavaScript",
	".mjs":   "JavaScript",
	".cjs":   "JavaScript",
	".jsx":   "JavaScript",
	".ts":    "TypeScript",
	".mts":   "TypeScript",
	".cts":   "TypeScript",
	".tsx":   "TypeScript",
	".rs":    "Rust",
	".java":  "Java",
	".kt":    "Kotlin",
	".kts":   "Kotlin",
	".rb":    "Ruby",
	".php":   "PHP",
	".cs":    "C#",
	".fs":    "F#",
	".swift": "Swift",
	".c":     "C",
	".h":     "C",
	".cc":    "C++",
	".cpp":   "C++",
	".cxx":   "C++",
	".hpp":   "C++",
	".hh":    "C++",
	".scala": "Scala",
	".ex":    "Elixir",
	".exs":   "Elixir",
	".erl":   "Erlang",
	".hs":    "Haskell",
	".dart":  "Dart",
	".lua":   "Lua",
	".zig":   "Zig",
	".clj":   "Clojure",
	".r":     "R",
	".sh":    "Shell",
	".bash":  "Shell",
	".ps1":   "PowerShell",
	".tf":    "Terraform",
}

// extOnlyThreshold is how many source files a language needs before it is
// reported without a manifest. A single stray script should not count.
const extOnlyThreshold = 3

// Detect derives the profile from the index. It is a pure function: the
// same index always yields the same profile.
func Detect(ix *Index) Profile {
	var p Profile
	counts := map[string]int{}
	type hit struct {
		rule manifestRule
		file File
	}
	var hits []hit

	for _, f := range ix.Files() {
		if lang, ok := extLanguages[f.Ext()]; ok {
			counts[lang]++
		}
		for _, r := range manifestRules {
			if (r.base != "" && f.Base() == r.base) || (r.ext != "" && f.Ext() == r.ext) {
				hits = append(hits, hit{rule: r, file: f})
			}
		}
	}

	// Shallowest manifests are the strongest evidence, so they go first.
	slices.SortStableFunc(hits, func(a, b hit) int {
		if c := cmp.Compare(a.file.Depth(), b.file.Depth()); c != 0 {
			return c
		}
		return strings.Compare(a.file.Path, b.file.Path)
	})

	langIndex := map[string]int{}
	addLanguage := func(name, evidence string) {
		if name == "" {
			return
		}
		if _, ok := langIndex[name]; ok {
			return
		}
		langIndex[name] = len(p.Languages)
		p.Languages = append(p.Languages, Language{Name: name, Evidence: evidence})
	}

	for _, h := range hits {
		p.Manifests = append(p.Manifests, h.file.Path)
		addLanguage(h.rule.language, h.file.Path)
		if h.rule.pm == "" {
			continue
		}
		var pm PackageManager
		switch h.rule.base {
		case "package.json":
			pm = nodePackageManager(ix, h.file)
		case "pyproject.toml":
			pm = pythonPackageManager(ix, h.file)
		default:
			pm = PackageManager{Name: h.rule.pm, Manifest: h.file.Path}
			pm.Lockfile = firstSibling(ix, h.file, h.rule.lockfiles)
		}
		p.PackageManagers = append(p.PackageManagers, pm)
	}

	// Languages seen only through source files, strongest first.
	type tally struct {
		name string
		n    int
	}
	tallies := make([]tally, 0, len(counts))
	for name, n := range counts {
		tallies = append(tallies, tally{name, n})
	}
	slices.SortFunc(tallies, func(a, b tally) int {
		if c := cmp.Compare(b.n, a.n); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	for _, t := range tallies {
		if _, ok := langIndex[t.name]; ok {
			continue
		}
		if t.n >= extOnlyThreshold || len(p.Languages) == 0 {
			addLanguage(t.name, fmt.Sprintf("%d source file%s", t.n, plural(t.n)))
		}
	}
	for i := range p.Languages {
		p.Languages[i].Files = counts[p.Languages[i].Name]
	}
	return p
}

// nodeLockfiles maps lockfiles to the package manager that writes them, in
// the order they are searched.
var nodeLockfiles = []struct{ pm, lock string }{
	{"pnpm", "pnpm-lock.yaml"},
	{"yarn", "yarn.lock"},
	{"bun", "bun.lock"},
	{"bun", "bun.lockb"},
	{"npm", "package-lock.json"},
	{"npm", "npm-shrinkwrap.json"},
}

// nodePackageManager identifies npm, pnpm, yarn or bun for a package.json,
// preferring the "packageManager" field over lockfile presence.
func nodePackageManager(ix *Index, f File) PackageManager {
	pm := PackageManager{Name: "npm", Manifest: f.Path}
	declared := ""
	if b, err := ix.Read(f.Path); err == nil {
		var pj struct {
			PackageManager string `json:"packageManager"`
		}
		if json.Unmarshal(b, &pj) == nil && pj.PackageManager != "" {
			declared, _, _ = strings.Cut(pj.PackageManager, "@")
			declared = strings.ToLower(strings.TrimSpace(declared))
		}
	}
	if declared != "" {
		pm.Name = declared
		for _, l := range nodeLockfiles {
			if l.pm == declared && ix.Has(Sibling(f, l.lock)) {
				pm.Lockfile = Sibling(f, l.lock)
				break
			}
		}
		return pm
	}
	for _, l := range nodeLockfiles {
		if ix.Has(Sibling(f, l.lock)) {
			pm.Name = l.pm
			pm.Lockfile = Sibling(f, l.lock)
			break
		}
	}
	return pm
}

// pythonPackageManager identifies the tool behind a pyproject.toml. TOML is
// not parsed; the table headers are distinctive enough.
func pythonPackageManager(ix *Index, f File) PackageManager {
	pm := PackageManager{Name: "pip", Manifest: f.Path}
	content := ""
	if b, err := ix.Read(f.Path); err == nil {
		content = string(b)
	}
	switch {
	case strings.Contains(content, "[tool.poetry]"):
		pm.Name = "poetry"
		pm.Lockfile = firstSibling(ix, f, []string{"poetry.lock"})
	case strings.Contains(content, "[tool.pdm]"):
		pm.Name = "pdm"
		pm.Lockfile = firstSibling(ix, f, []string{"pdm.lock"})
	case strings.Contains(content, "[tool.uv]") || ix.Has(Sibling(f, "uv.lock")):
		pm.Name = "uv"
		pm.Lockfile = firstSibling(ix, f, []string{"uv.lock"})
	case strings.Contains(content, "[tool.hatch"):
		pm.Name = "hatch"
	}
	return pm
}

// Sibling returns the slash path of name in the same directory as f.
func Sibling(f File, name string) string {
	if d := f.Dir(); d != "." {
		return d + "/" + name
	}
	return name
}

// firstSibling returns the first candidate that exists next to f, or "".
func firstSibling(ix *Index, f File, candidates []string) string {
	for _, c := range candidates {
		if p := Sibling(f, c); ix.Has(p) {
			return p
		}
	}
	return ""
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

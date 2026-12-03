package check

import (
	"github.com/sssamridhi/repodoctor/internal/gitignore"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// NewContext builds the shared context for a scan: it detects the profile
// and loads every .gitignore in the tree once, so checks can ask whether a
// path would be committed without re-reading ignore files.
func NewContext(ix *repo.Index) *Context {
	return &Context{
		Root:    ix.Root(),
		Index:   ix,
		Profile: repo.Detect(ix),
		Ignores: LoadIgnores(ix),
	}
}

// LoadIgnores collects every .gitignore in the index into a Stack.
// Unreadable or oversized ignore files are skipped: a scan should degrade,
// not fail, because of one odd file.
func LoadIgnores(ix *repo.Index) *gitignore.Stack {
	stack := &gitignore.Stack{}
	for _, f := range ix.Base(".gitignore") {
		b, err := ix.Read(f.Path)
		if err != nil {
			continue
		}
		stack.Add(f.Dir(), gitignore.ParseString(string(b)))
	}
	return stack
}

// Ignored reports whether git would ignore the file at rel according to
// the repository's .gitignore files. It is false when no ignore rules were
// loaded.
func (rc *Context) Ignored(rel string) bool {
	return rc.Ignores != nil && rc.Ignores.Ignored(rel, false)
}

// Tracked reports whether git tracks rel. It is false when git
// information is unavailable.
func (rc *Context) Tracked(rel string) bool {
	return rc.Git.IsTracked(rel)
}

// HasGit reports whether git information is available.
func (rc *Context) HasGit() bool { return rc.Git != nil }

// Committable reports whether rel is, or could become, part of the
// repository: it is tracked, or no .gitignore rule excludes it. Content
// checks use it to skip local-only files such as an ignored .env.
func (rc *Context) Committable(rel string) bool {
	return rc.Tracked(rel) || !rc.Ignored(rel)
}

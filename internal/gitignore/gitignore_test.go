package gitignore

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		patterns string
		path     string
		isDir    bool
		want     Result
	}{
		{".env", ".env", false, Ignored},
		{".env", "sub/.env", false, Ignored},
		{"/.env", ".env", false, Ignored},
		{"/.env", "sub/.env", false, NoMatch},
		{".env.*", ".env.local", false, Ignored},
		{".env.*", ".env", false, NoMatch},
		{".env*", ".env.production", false, Ignored},
		{"*.env", "dev.env", false, Ignored},
		{".env*\n!.env.example", ".env.example", false, Included},
		{".env*\n!.env.example", ".env", false, Ignored},
		{"!.env\n.env", ".env", false, Ignored}, // last match wins
		{"build/", "build", true, Ignored},
		{"build/", "build", false, NoMatch},
		{"build/", "build/app.js", false, Ignored},
		{"build/", "src/build/app.js", false, Ignored},
		{"node_modules", "a/node_modules/b/c.js", false, Ignored},
		{"**/logs", "a/b/logs/x.log", false, Ignored},
		{"logs/**", "logs/a/b", false, Ignored},
		{"a/**/b", "a/b", false, Ignored},
		{"a/**/b", "a/x/y/b", false, Ignored},
		{"a/**/b", "a/b/c", false, Ignored},
		{"a/**/b", "x/a/b", false, NoMatch}, // anchored by the slash
		{"# comment\n\n   \n", "x", false, NoMatch},
		{`\#literal`, "#literal", false, Ignored},
		{"*.log", "a/b/c.log", false, Ignored},
		{"doc/*.txt", "doc/a.txt", false, Ignored},
		{"doc/*.txt", "doc/sub/a.txt", false, NoMatch},
		{"/", "x", false, NoMatch},
		{"trailing   ", "trailing", false, Ignored},
		{"[abc].txt", "b.txt", false, Ignored},
		{"?.txt", "ab.txt", false, NoMatch},
		{"", "anything", false, NoMatch},
	}
	for _, tc := range cases {
		m := ParseString(tc.patterns)
		if got := m.Match(tc.path, tc.isDir); got != tc.want {
			t.Errorf("patterns %q, path %q (dir=%v): got %v, want %v", tc.patterns, tc.path, tc.isDir, got, tc.want)
		}
	}
}

func TestNilMatcher(t *testing.T) {
	var m *Matcher
	if m.Match("x", false) != NoMatch || m.Len() != 0 {
		t.Error("nil matcher should match nothing")
	}
	if got := ParseString("a\n\n#c\nb/").Len(); got != 2 {
		t.Errorf("Len = %d, want 2", got)
	}
}

func TestStack(t *testing.T) {
	s := &Stack{}
	s.Add("app", ParseString("!.env")) // added out of order on purpose
	s.Add(".", ParseString(".env\n*.tmp"))
	s.Add("lib/", ParseString("!*.tmp"))

	cases := []struct {
		path string
		want bool
	}{
		{".env", true},
		{"other/.env", true},
		{"app/.env", false},     // re-included by app/.gitignore
		{"x.tmp", true},         // root pattern
		{"lib/x.tmp", false},    // lib/.gitignore re-includes
		{"library/x.tmp", true}, // "lib" is not a prefix of "library"
		{"app/sub/.env", false},
		{"README.md", false},
	}
	for _, tc := range cases {
		if got := s.Ignored(tc.path, false); got != tc.want {
			t.Errorf("Ignored(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
	var nilStack *Stack
	if nilStack.Ignored(".env", false) {
		t.Error("nil stack should ignore nothing")
	}
}

func BenchmarkMatch(b *testing.B) {
	m := ParseString(`# typical project
.env
.env.*
!.env.example
node_modules/
dist/
build/
coverage/
*.log
*.tmp
.DS_Store
.idea/
.vscode/
__pycache__/
*.py[cod]
.pytest_cache/
.venv/
target/
**/generated/
!important.log
`)
	b.ReportAllocs()
	for b.Loop() {
		m.Match("src/app/config/.env.local", false)
	}
}

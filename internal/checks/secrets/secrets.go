// Package secrets looks for credentials committed to the repository: tokens
// with well-known formats (AWS, GitHub, Slack, Stripe, Google, private keys)
// and high-entropy values assigned to names such as password or api_key.
//
// Files that .gitignore excludes are skipped, because they are never
// committed. A line containing "repodoctor:ignore" is skipped too, for test
// fixtures and documentation examples.
package secrets

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/content"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
)

// IgnoreMarker suppresses findings on the line that contains it.
const IgnoreMarker = "repodoctor:ignore"

// Rules emitted by this check.
var (
	RuleToken = check.Rule{
		ID: "secrets.token", Severity: diag.Error,
		Summary: "Credential with a well-known format",
	}
	RulePrivateKey = check.Rule{
		ID: "secrets.private-key", Severity: diag.Error,
		Summary: "Private key block",
	}
	RuleGeneric = check.Rule{
		ID: "secrets.generic", Severity: diag.Warn,
		Summary: "High-entropy value assigned to a secret-looking name",
	}
)

// pattern is a known token format. keyword is a literal that every match
// contains, used to skip the regular expression on most lines.
type pattern struct {
	name    string
	keyword string
	re      *regexp.Regexp
}

var patterns = []pattern{
	{"AWS access key ID", "IA", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"GitHub token", "gh", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,255}\b`)},
	{"GitHub fine-grained token", "github_pat_", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{60,255}\b`)},
	{"Slack token", "xox", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}\b`)},
	{"Slack webhook URL", "hooks.slack.com", regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Za-z0-9_]+/B[A-Za-z0-9_]+/[A-Za-z0-9_]+`)},
	{"Stripe live secret key", "_live_", regexp.MustCompile(`\b[rs]k_live_[0-9A-Za-z]{20,}\b`)},
	{"Google API key", "AIza", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`)},
	{"npm access token", "npm_", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"OpenAI API key", "sk-", regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_\-]{20,}T3BlbkFJ[A-Za-z0-9_\-]{20,}\b`)},
	{"Anthropic API key", "sk-ant-", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{80,}\b`)},
}

var privateKey = regexp.MustCompile(`-----BEGIN ((?:RSA|EC|DSA|OPENSSH|ENCRYPTED|PGP) )?PRIVATE KEY( BLOCK)?-----`)

// generic matches name = "value" and name: value for secret-looking names.
var generic = regexp.MustCompile(`(?i)\b([a-z0-9_.\-]*(?:password|passwd|secret|api[_\-]?key|access[_\-]?key|auth[_\-]?token|client[_\-]?secret|private[_\-]?key|token))["']?\s*(?::=|=|:)\s*["']?([^\s"'` + "`" + `,;]{12,})`)

// placeholders mark values that are obviously not real.
var placeholders = []string{
	"example", "changeme", "change_me", "placeholder", "dummy", "sample", "xxxx", "****",
	"your", "redacted", "<", "${", "{{", "%s", "process.env", "os.environ", "getenv", "env(",
	"settings.", "config.", "secrets.", "vault:", "ssm:", "none", "null", "undefined", "true", "false",
}

// skipFile lists files whose contents are hashes or generated data that
// would only produce noise.
func skipFile(f repo.File) bool {
	switch f.Base() {
	case "go.sum", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock",
		"poetry.lock", "Pipfile.lock", "composer.lock", "Gemfile.lock", "uv.lock", "pdm.lock", "bun.lock":
		return true
	}
	switch f.Ext() {
	case ".svg", ".map", ".pdf", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".woff", ".woff2", ".ttf":
		return true
	}
	return strings.HasSuffix(f.Path, ".min.js") || strings.HasSuffix(f.Path, ".min.css")
}

// Check implements check.Check.
type Check struct{}

// New returns the secrets check.
func New() check.Check { return Check{} }

// ID implements check.Check.
func (Check) ID() string { return "secrets" }

// Description implements check.Check.
func (Check) Description() string {
	return "Finds credentials in files that would be committed"
}

// Rules implements check.Check.
func (Check) Rules() []check.Rule { return []check.Rule{RuleToken, RulePrivateKey, RuleGeneric} }

// Run implements check.Check.
func (Check) Run(ctx context.Context, rc *check.Context) ([]diag.Diagnostic, error) {
	files := rc.Index.Match(func(f repo.File) bool {
		return !skipFile(f) && rc.Committable(f.Path)
	})
	return content.Scan(ctx, rc.Index, files, content.Options{}, ScanFile)
}

// ScanFile returns the secret findings in one file's contents.
func ScanFile(f repo.File, data []byte) []diag.Diagnostic {
	var out []diag.Diagnostic
	content.Lines(data, func(n int, line []byte) bool {
		if bytes.Contains(line, []byte(IgnoreMarker)) {
			return true
		}
		found := false
		for _, p := range patterns {
			if !bytes.Contains(line, []byte(p.keyword)) {
				continue
			}
			if m := p.re.Find(line); m != nil {
				out = append(out, RuleToken.Diag(diag.Diagnostic{
					Title:          fmt.Sprintf("%s (%s)", p.name, Mask(string(m))),
					Description:    fmt.Sprintf("A value matching the %s format appears in %s. Anyone with read access to the repository, or to any clone or fork of it, can use it.", p.name, path.Base(f.Path)),
					File:           f.Path,
					Line:           n,
					Recommendation: "Revoke and rotate the credential now, then load it from the environment or a secret manager. Removing it from the file does not remove it from git history.",
				}))
				found = true
			}
		}
		if bytes.Contains(line, []byte("PRIVATE KEY")) && privateKey.Match(line) {
			out = append(out, RulePrivateKey.Diag(diag.Diagnostic{
				Title:          "Private key in " + path.Base(f.Path),
				Description:    "The file contains a PEM private key block. Whoever holds the key can impersonate the server, user or signer it belongs to.",
				File:           f.Path,
				Line:           n,
				Recommendation: "Revoke the key pair, generate a new one, and keep private keys out of the repository.",
			}))
			found = true
		}
		if found || !bytes.ContainsAny(line, "=:") || !hasSecretWord(line) {
			return true
		}
		for _, m := range generic.FindAllSubmatch(line, -1) {
			name, value := string(m[1]), string(m[2])
			if !LooksSecret(value) {
				continue
			}
			out = append(out, RuleGeneric.Diag(diag.Diagnostic{
				Title:          fmt.Sprintf("Possible secret in %s (%s)", name, Mask(value)),
				Description:    fmt.Sprintf("%s is assigned a random-looking value. If this is a real credential, it is readable by anyone with access to the repository.", name),
				File:           f.Path,
				Line:           n,
				Recommendation: "Load the value from the environment or a secret manager. If it is a test fixture, append a `repodoctor:ignore` comment to the line.",
			}))
		}
		return true
	})
	return out
}

// LooksSecret reports whether a value is random enough, and not an obvious
// placeholder, to be worth flagging.
func LooksSecret(v string) bool {
	l := strings.ToLower(v)
	for _, p := range placeholders {
		if strings.Contains(l, p) {
			return false
		}
	}
	// Paths, URLs without credentials and identifiers made of words are
	// common false positives.
	// Function calls and expressions are code, not credentials.
	if strings.ContainsAny(v, "()[]") {
		return false
	}
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "./") || strings.Contains(v, "://") && !strings.Contains(v, "@") {
		return false
	}
	return Entropy(v) >= 3.5
}

// Entropy returns the Shannon entropy of s in bits per character.
func Entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	h := 0.0
	for _, c := range counts {
		p := float64(c) / float64(n)
		h -= p * math.Log2(p)
	}
	return h
}

// Mask shows only the first four characters of a secret, so reports can be
// shared without spreading the credential further.
func Mask(s string) string {
	r := []rune(s)
	if len(r) <= 4 {
		return "****"
	}
	return string(r[:4]) + "****"
}

// secretWords are the substrings every generic match must contain. Checking
// them with a cheap case-insensitive scan first keeps the regular
// expression off the vast majority of lines.
var secretWords = []string{"pass", "secret", "key", "token"}

func hasSecretWord(line []byte) bool {
	for _, w := range secretWords {
		if containsFold(line, w) {
			return true
		}
	}
	return false
}

// containsFold reports whether s contains the lower-case ASCII word w,
// ignoring ASCII case, without allocating.
func containsFold(s []byte, w string) bool {
	n := len(w)
outer:
	for i := 0; i+n <= len(s); i++ {
		for j := 0; j < n; j++ {
			c := s[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != w[j] {
				continue outer
			}
		}
		return true
	}
	return false
}

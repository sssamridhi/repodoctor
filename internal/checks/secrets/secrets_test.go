package secrets_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/secrets"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

// Fake credentials are assembled at runtime so that this file never
// contains a literal token: the repository's own self-scan stays clean and
// hosting providers' push protection is not triggered.
var (
	awsKey     = "AKIA" + "Z7QW3RTY" + "UIOP4ASD"
	ghToken    = "ghp" + "_" + strings.Repeat("a1B2c3D4e5", 4)
	slackTok   = "xox" + "b-" + "1234567890-abcdefghij"
	stripeKey  = "sk" + "_live_" + "4eC39HqLyjWDarjtT1zdp7dc"
	googleKey  = "AI" + "za" + "SyD-9tSrke72PouQMnMX-a7eZSW0jkFMBWY"
	pemHeader  = "-----BEGIN " + "RSA PRIVATE KEY-----"
	randomPass = "q7" + "Lr2#vX9!mK4zT"
)

func run(t *testing.T, files map[string]string) []diag.Diagnostic {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ds, err := secrets.New().Run(context.Background(), check.NewContext(ix))
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func locs(ds []diag.Diagnostic) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.ID+"@"+d.Location())
	}
	return strings.Join(out, " ")
}

func TestRegistryAcceptsCheck(t *testing.T) {
	if _, err := check.NewRegistry(secrets.New()); err != nil {
		t.Fatal(err)
	}
}

func TestKnownTokens(t *testing.T) {
	cases := map[string]string{
		"aws":    "aws_access_key_id = " + awsKey,
		"github": "TOKEN=" + ghToken,
		"slack":  `slack: "` + slackTok + `"`,
		"stripe": "const key = '" + stripeKey + "'",
		"google": "url = 'https://maps.example/api?key=" + googleKey + "'",
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			ds := run(t, map[string]string{"config.txt": "first line\n" + line + "\n"})
			if len(ds) != 1 || ds[0].ID != "secrets.token" || ds[0].Line != 2 || ds[0].Severity != diag.Error {
				t.Fatalf("diagnostics = %+v", ds)
			}
			if strings.Contains(ds[0].Title, line[len(line)-8:]) {
				t.Errorf("title leaks the secret: %q", ds[0].Title)
			}
		})
	}
}

func TestPrivateKey(t *testing.T) {
	ds := run(t, map[string]string{"deploy/id_rsa": pemHeader + "\nMIIEow...\n-----END RSA PRIVATE KEY-----\n"})
	if got := locs(ds); got != "secrets.private-key@deploy/id_rsa:1" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestGenericAssignments(t *testing.T) {
	ds := run(t, map[string]string{
		"settings.py": strings.Join([]string{
			`DB_PASSWORD = "` + randomPass + `"`,
			`api_key: "changeme-please-1234"`,
			`password = os.environ["DB_PASSWORD"]`,
			`token = "aaaaaaaaaaaaaaaaaaaa"`,
			`secret_path = "/var/run/secrets/token"`,
			`privateKey = loadKey(filepath.Join(dir, "key.pem"))`,
			`client_secret = "` + randomPass + `" # repodoctor:ignore`,
			`name = "just a normal string value"`,
		}, "\n"),
	})
	if got := locs(ds); got != "secrets.generic@settings.py:1" {
		t.Errorf("diagnostics = %q", got)
	}
	if !strings.Contains(ds[0].Title, "DB_PASSWORD") || ds[0].Severity != diag.Warn {
		t.Errorf("diagnostic = %+v", ds[0])
	}
}

func TestIgnoredAndSkippedFiles(t *testing.T) {
	ds := run(t, map[string]string{
		".gitignore":        ".env\n",
		".env":              "GITHUB_TOKEN=" + ghToken + "\n",
		"go.sum":            "example.com/x v1.0.0 h1:" + awsKey + "\n",
		"dist/app.min.js":   "var k='" + stripeKey + "'",
		"assets/logo.png":   "\x89PNG\x00" + awsKey,
		"notes/binary.data": "abc\x00" + awsKey,
	})
	if len(ds) != 0 {
		t.Errorf("expected no findings, got %q", locs(ds))
	}
}

func TestNotIgnoredEnvFileIsScanned(t *testing.T) {
	ds := run(t, map[string]string{".env": "GITHUB_TOKEN=" + ghToken + "\n"})
	if got := locs(ds); got != "secrets.token@.env:1" {
		t.Errorf("diagnostics = %q", got)
	}
}

func TestHelpers(t *testing.T) {
	if got := secrets.Mask("abcdefgh"); got != "abcd****" {
		t.Errorf("Mask = %q", got)
	}
	if got := secrets.Mask("abc"); got != "****" {
		t.Errorf("Mask(short) = %q", got)
	}
	if e := secrets.Entropy("aaaa"); e != 0 {
		t.Errorf("Entropy(aaaa) = %v", e)
	}
	if e := secrets.Entropy("abcd"); e != 2 {
		t.Errorf("Entropy(abcd) = %v", e)
	}
	if secrets.Entropy("") != 0 {
		t.Error("Entropy of empty string should be 0")
	}
	if !secrets.LooksSecret(randomPass) || secrets.LooksSecret("your-api-key-here") || secrets.LooksSecret("getSecret(name)") {
		t.Error("LooksSecret misclassified")
	}
}

func BenchmarkScanFile(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		sb.WriteString("\tresult, err := client.Do(ctx, request) // ordinary code line with: colons = and equals\n")
	}
	data := []byte(sb.String())
	f := repo.File{Path: "big.go"}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		secrets.ScanFile(f, data)
	}
}

package deps

import (
	"fmt"
	"strings"
	"testing"
)

func show(pkgs []Package) string {
	var out []string
	for _, p := range pkgs {
		out = append(out, fmt.Sprintf("%s:%s@%s:%d", p.Ecosystem, p.Name, p.Version, p.Line))
	}
	return strings.Join(out, " ")
}

func TestGoMod(t *testing.T) {
	data := `module example.com/app

go 1.24

require github.com/spf13/cobra v1.10.2

require (
	// a comment line
	github.com/spf13/pflag v1.0.10 // indirect
	golang.org/x/sys v0.49.0
)

replace example.com/old => ../old
`
	pkgs, err := Parse("svc/go.mod", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := "Go:github.com/spf13/cobra@1.10.2:5 Go:github.com/spf13/pflag@1.0.10:9 Go:golang.org/x/sys@0.49.0:10"
	if got := show(pkgs); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if pkgs[0].File != "svc/go.mod" {
		t.Errorf("File = %q", pkgs[0].File)
	}
}

func TestPackageLockV3(t *testing.T) {
	data := `{
  "name": "app",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "app", "version": "1.0.0"},
    "node_modules/lodash": {"version": "4.17.15"},
    "node_modules/a/node_modules/@scope/b": {"version": "2.0.0"},
    "node_modules/alias": {"name": "real-pkg", "version": "3.1.0"},
    "node_modules/local": {"resolved": "packages/local", "link": true},
    "packages/local": {"version": "0.0.1"}
  }
}`
	pkgs, err := Parse("package-lock.json", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := "npm:@scope/b@2.0.0:7 npm:lodash@4.17.15:6 npm:real-pkg@3.1.0:8"
	if got := show(pkgs); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestPackageLockV1(t *testing.T) {
	data := `{
  "lockfileVersion": 1,
  "dependencies": {
    "minimist": {
      "version": "0.0.8",
      "dependencies": {
        "lodash": {"version": "4.17.4"}
      }
    },
    "mine": {"version": "file:../mine"},
    "lodash": {"version": "4.17.4"}
  }
}`
	pkgs, err := Parse("package-lock.json", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := show(pkgs); got != "npm:lodash@4.17.4:7 npm:minimist@0.0.8:4" {
		t.Errorf("got %s (duplicates merged, file: deps skipped)", got)
	}
	if _, err := Parse("package-lock.json", []byte("{")); err == nil {
		t.Error("invalid JSON accepted")
	}
}

func TestRequirements(t *testing.T) {
	data := `# pinned
Django==4.2.1
requests[security] == 2.31.0  # trailing comment
Flask_Cors==3.0.9 ; python_version >= "3.8"
numpy>=1.20
-r other.txt
--hash=sha256:abc
pkg===1.0
`
	pkgs, err := Parse("requirements.txt", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := "PyPI:django@4.2.1:2 PyPI:flask-cors@3.0.9:4 PyPI:pkg@1.0:8 PyPI:requests@2.31.0:3"
	if got := show(pkgs); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestCargoLock(t *testing.T) {
	data := `version = 3

[[package]]
name = "app"
version = "0.1.0"

[[package]]
name = "serde"
version = "1.0.100"
source = "registry+https://github.com/rust-lang/crates.io-index"
checksum = "abc"

[[package]]
name = "gitdep"
version = "0.2.0"
source = "git+https://example.com/x"

[metadata]
name = "not-a-package"
`
	pkgs, err := Parse("Cargo.lock", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := show(pkgs); got != "crates.io:serde@1.0.100:8" {
		t.Errorf("got %s", got)
	}
}

func TestSupported(t *testing.T) {
	for _, f := range []string{"go.mod", "web/package-lock.json", "requirements.txt", "a/b/Cargo.lock"} {
		if !Supported(f) {
			t.Errorf("Supported(%q) = false", f)
		}
	}
	for _, f := range []string{"go.sum", "yarn.lock", "requirements-dev.in", "Cargo.toml"} {
		if Supported(f) {
			t.Errorf("Supported(%q) = true", f)
		}
	}
	if _, err := Parse("yarn.lock", nil); err == nil {
		t.Error("Parse accepted an unsupported file")
	}
}

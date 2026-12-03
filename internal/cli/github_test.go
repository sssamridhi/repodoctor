package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

// fakeGitHub serves one repository, "acme/widget", whose tarball holds
// files.
func fakeGitHub(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "acme-widget-abc123/" + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, body)
	}
	tw.Close()
	gz.Close()
	archive := buf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/widget":
			io.WriteString(w, `{"full_name":"acme/widget","html_url":"https://github.com/acme/widget",
				"default_branch":"main","stargazers_count":7,"open_issues_count":1,
				"pushed_at":"2099-01-01T00:00:00Z","license":{"spdx_id":"MIT"}}`)
		case "/repos/acme/widget/branches/main":
			io.WriteString(w, `{"protected":false}`)
		case "/repos/acme/widget/tarball/main", "/repos/acme/widget/tarball/v2":
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_API_URL", "")
	return srv.URL
}

func TestGitHubJSON(t *testing.T) {
	api := fakeGitHub(t, map[string]string{
		"go.mod":    "module example.com/widget\n",
		"main.go":   "package main\n\nfunc main() {}\n",
		"README.md": "# Widget\n",
	})
	code, out, stderr := run(t, "github", "acme/widget", "--api-url", api, "--format", "json", "--fail-on", "never")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	var rep diag.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if rep.Path != "https://github.com/acme/widget@main" {
		t.Errorf("path = %q", rep.Path)
	}
	if rep.Remote == nil || rep.Remote.FullName != "acme/widget" || rep.Remote.Ref != "main" {
		t.Errorf("remote = %+v", rep.Remote)
	}
	if rep.Git != nil {
		t.Error("remote scans must not report local git info")
	}
	ids := map[string]bool{}
	for _, d := range rep.Diagnostics {
		ids[d.ID] = true
	}
	for _, want := range []string{"remote.repository", "remote.description-missing", "remote.branch-unprotected", "project.language"} {
		if !ids[want] {
			t.Errorf("missing %s in %v", want, ids)
		}
	}
	for id := range ids {
		if strings.HasPrefix(id, "git.") {
			t.Errorf("git check ran on a tarball: %s", id)
		}
	}
	if strings.Contains(stderr, "Downloading") {
		t.Error("progress must not be printed for JSON output")
	}
}

func TestGitHubTableAndRef(t *testing.T) {
	api := fakeGitHub(t, map[string]string{"README.md": "# Widget\n"})
	code, out, stderr := run(t, "github", "https://github.com/acme/widget", "--api-url", api, "--ref", "v2", "--fail-on", "never")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	if !strings.Contains(out, "acme/widget@v2") || !strings.Contains(stderr, "Downloading acme/widget@v2") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", out, stderr)
	}
}

func TestGitHubErrors(t *testing.T) {
	api := fakeGitHub(t, nil)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"github", "not-a-repo"}, "not a GitHub repository"},
		{[]string{"github", "acme/missing", "--api-url", api}, "not found"},
		{[]string{"github", "acme/widget", "--api-url", api, "--ref", "nope"}, "download acme/widget@nope"},
		{[]string{"github"}, "accepts 1 arg"},
	}
	for _, tt := range tests {
		code, _, stderr := run(t, tt.args...)
		if code != 2 || !strings.Contains(stderr, tt.want) {
			t.Errorf("%v: exit %d, stderr %q; want 2 and %q", tt.args, code, stderr, tt.want)
		}
	}
}

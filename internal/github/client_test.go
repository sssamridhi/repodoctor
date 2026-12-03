package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseRepo(t *testing.T) {
	good := map[string][2]string{
		"spf13/cobra":                           {"spf13", "cobra"},
		" spf13/cobra ":                         {"spf13", "cobra"},
		"github.com/spf13/cobra":                {"spf13", "cobra"},
		"https://github.com/spf13/cobra":        {"spf13", "cobra"},
		"https://github.com/spf13/cobra/":       {"spf13", "cobra"},
		"https://github.com/spf13/cobra.git":    {"spf13", "cobra"},
		"https://www.github.com/spf13/cobra":    {"spf13", "cobra"},
		"https://github.com/spf13/cobra/tree/x": {"spf13", "cobra"},
		"git@github.com:spf13/cobra.git":        {"spf13", "cobra"},
		"my-org/my.repo_name":                   {"my-org", "my.repo_name"},
	}
	for in, want := range good {
		owner, name, err := ParseRepo(in)
		if err != nil || owner != want[0] || name != want[1] {
			t.Errorf("ParseRepo(%q) = %q, %q, %v; want %q, %q", in, owner, name, err, want[0], want[1])
		}
	}
	for _, in := range []string{"", "cobra", "spf13/", "/cobra", "spf13/..", "a b/c", "owner/na me", "owner/repo?x=1"} {
		if _, _, err := ParseRepo(in); err == nil {
			t.Errorf("ParseRepo(%q) succeeded, want error", in)
		}
	}
}

// newServer starts a test API server and a client pointed at it.
func newServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL + "/", HTTP: srv.Client(), Backoff: time.Millisecond}
}

const repoJSON = `{
  "full_name": "acme/widget",
  "html_url": "https://github.com/acme/widget",
  "description": "  Widgets for everyone ",
  "default_branch": "main",
  "archived": false,
  "fork": true,
  "private": false,
  "stargazers_count": 42,
  "open_issues_count": 3,
  "topics": ["go", "cli"],
  "pushed_at": "2026-01-02T03:04:05Z",
  "license": {"spdx_id": "MIT"}
}`

func TestRepository(t *testing.T) {
	var sawAuth, sawUA, sawVersion atomic.Bool
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Authorization") == "Bearer tkn")
		sawUA.Store(r.Header.Get("User-Agent") == "repodoctor-test")
		sawVersion.Store(r.Header.Get("X-GitHub-Api-Version") != "")
		switch r.URL.Path {
		case "/repos/acme/widget":
			io.WriteString(w, repoJSON)
		case "/repos/acme/widget/branches/main":
			io.WriteString(w, `{"name":"main","protected":true}`)
		default:
			http.NotFound(w, r)
		}
	})
	c.Token = "tkn"
	c.UserAgent = "repodoctor-test"

	m, err := c.Repository(context.Background(), "acme", "widget")
	if err != nil {
		t.Fatal(err)
	}
	if m.Service != "github" || m.FullName != "acme/widget" || m.URL != "https://github.com/acme/widget" ||
		m.Description != "Widgets for everyone" || m.DefaultBranch != "main" || !m.Fork ||
		m.Stars != 42 || m.OpenIssues != 3 || m.License != "MIT" || len(m.Topics) != 2 ||
		!m.PushedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("unexpected metadata: %+v", m)
	}
	if m.Protected == nil || !*m.Protected {
		t.Errorf("Protected = %v, want true", m.Protected)
	}
	if !sawAuth.Load() || !sawUA.Load() || !sawVersion.Load() {
		t.Error("request headers missing")
	}
}

func TestRepositoryProtectionUnknown(t *testing.T) {
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/widget" {
			io.WriteString(w, `{"full_name":"acme/widget","default_branch":"main","license":null}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"message":"Resource not accessible"}`)
	})
	m, err := c.Repository(context.Background(), "acme", "widget")
	if err != nil {
		t.Fatal(err)
	}
	if m.Protected != nil {
		t.Errorf("Protected = %v, want nil when the branch lookup fails", *m.Protected)
	}
	if m.License != "" {
		t.Errorf("License = %q, want empty", m.License)
	}
}

func TestErrors(t *testing.T) {
	reset := time.Now().Add(time.Hour).Unix()
	tests := []struct {
		name   string
		handle http.HandlerFunc
		check  func(error) bool
	}{
		{"not found", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}, func(err error) bool {
			return errors.Is(err, ErrNotFound) && strings.Contains(err.Error(), "GITHUB_TOKEN")
		}},
		{"unauthorized", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}, func(err error) bool { return errors.Is(err, ErrUnauthorized) }},
		{"rate limited", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset))
			w.WriteHeader(http.StatusForbidden)
		}, func(err error) bool {
			var rl *RateLimitError
			return errors.As(err, &rl) && rl.Reset.Unix() == reset && strings.Contains(err.Error(), "GITHUB_TOKEN")
		}},
		{"other", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"message":"Validation Failed"}`)
		}, func(err error) bool {
			var ae *APIError
			return errors.As(err, &ae) && ae.Status == 422 && strings.Contains(err.Error(), "Validation Failed")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newServer(t, tt.handle)
			_, err := c.Repository(context.Background(), "acme", "widget")
			if err == nil || !tt.check(err) {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestRetries(t *testing.T) {
	var calls atomic.Int32
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/widget" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		io.WriteString(w, repoJSON)
	})
	if _, err := c.Repository(context.Background(), "acme", "widget"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("calls = %d, want 3", got)
	}
}

func TestRetriesExhausted(t *testing.T) {
	var calls atomic.Int32
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	c.MaxRetries = 2
	_, err := c.Repository(context.Background(), "acme", "widget")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || !strings.Contains(err.Error(), "after 3 attempts") {
		t.Errorf("unexpected error: %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("calls = %d, want 3", got)
	}
}

func TestNoRetryOnClientError(t *testing.T) {
	var calls atomic.Int32
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	if _, err := c.Repository(context.Background(), "acme", "widget"); err == nil {
		t.Fatal("expected an error")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
}

func TestCancelDuringBackoff(t *testing.T) {
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	c.Backoff = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Repository(ctx, "acme", "widget")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
}

func TestTarball(t *testing.T) {
	archive := tarball(t, map[string]string{"acme-widget-abc/README.md": "# hi\n"})
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/widget/tarball/v1.0" {
			http.NotFound(w, r)
			return
		}
		w.Write(archive)
	})
	body, err := c.Tarball(context.Background(), "acme", "widget", "v1.0")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil || string(got) != string(archive) {
		t.Errorf("tarball body mismatch (err %v)", err)
	}

	if _, err := c.Tarball(context.Background(), "acme", "widget", "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing ref: err = %v, want ErrNotFound", err)
	}
}

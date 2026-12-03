// Package github is a small client for the parts of the GitHub REST API that
// RepoDoctor needs: repository metadata, branch protection and source
// tarballs. It uses only net/http, retries transient failures, and turns
// rate limiting and missing repositories into clear errors.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sssamridhi/repodoctor/internal/hosting"
)

// DefaultBaseURL is the public GitHub API.
const DefaultBaseURL = "https://api.github.com"

// Client talks to the GitHub REST API.
type Client struct {
	// BaseURL is the API root, e.g. https://api.github.com or a GitHub
	// Enterprise https://ghe.example.com/api/v3.
	BaseURL string
	// Token is sent as a bearer token when set. Without it, requests are
	// unauthenticated (60 per hour, public repositories only).
	Token string
	// HTTP is the underlying client; nil means a client with a 60 s timeout.
	HTTP *http.Client
	// MaxRetries is how many times a request is retried after a transient
	// failure (5xx, 429, network error). Zero means 3.
	MaxRetries int
	// Backoff is the first retry delay, doubled each time. Zero means 1 s.
	Backoff time.Duration
	// UserAgent identifies the client; GitHub requires one.
	UserAgent string
}

// Errors callers may want to distinguish.
var (
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("authentication failed")
)

// RateLimitError reports an exhausted API rate limit.
type RateLimitError struct {
	Reset time.Time
}

func (e *RateLimitError) Error() string {
	msg := "GitHub API rate limit exceeded"
	if !e.Reset.IsZero() {
		msg += fmt.Sprintf("; it resets at %s", e.Reset.Local().Format(time.Kitchen))
	}
	return msg + ". Set GITHUB_TOKEN to raise the limit"
}

// APIError is any other unsuccessful response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("GitHub API: %d %s", e.Status, e.Message)
	}
	return fmt.Sprintf("GitHub API: %d %s", e.Status, http.StatusText(e.Status))
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ParseRepo accepts "owner/repo", "github.com/owner/repo" and full HTTPS
// or git URLs, and returns the owner and repository name.
func ParseRepo(s string) (owner, name string, err error) {
	t := strings.TrimSpace(s)
	t = strings.TrimSuffix(strings.TrimSuffix(t, "/"), ".git")
	for _, prefix := range []string{"https://", "http://", "git@github.com:", "github.com/", "www.github.com/"} {
		if strings.HasPrefix(t, prefix) {
			t = strings.TrimPrefix(t, prefix)
			t = strings.TrimPrefix(t, "github.com/")
			t = strings.TrimPrefix(t, "www.github.com/")
			break
		}
	}
	parts := strings.Split(t, "/")
	if len(parts) < 2 || !namePattern.MatchString(parts[0]) || !namePattern.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." {
		return "", "", fmt.Errorf("%q is not a GitHub repository; use owner/name", s)
	}
	return parts[0], parts[1], nil
}

func (c *Client) base() string {
	if c.BaseURL == "" {
		return DefaultBaseURL
	}
	return strings.TrimSuffix(c.BaseURL, "/")
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// do sends a GET request with retries and returns a successful response.
// The caller must close its body.
func (c *Client) do(ctx context.Context, path string, accept string) (*http.Response, error) {
	retries := c.MaxRetries
	if retries == 0 {
		retries = 3
	}
	backoff := c.Backoff
	if backoff == 0 {
		backoff = time.Second
	}
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
			backoff *= 2
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		ua := c.UserAgent
		if ua == "" {
			ua = "repodoctor"
		}
		req.Header.Set("User-Agent", ua)
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			continue
		}
		if resp.StatusCode < 300 {
			return resp, nil
		}
		err = responseError(resp)
		resp.Body.Close()
		var rl *RateLimitError
		if errors.As(err, &rl) {
			return nil, err
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = err
			if d := retryAfter(resp); d > 0 && d > backoff {
				backoff = d
			}
			continue
		}
		return nil, err
	}
	return nil, fmt.Errorf("after %d attempts: %w", retries+1, lastErr)
}

func responseError(resp *http.Response) error {
	var body struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) &&
		resp.Header.Get("X-RateLimit-Remaining") == "0":
		e := &RateLimitError{}
		if s, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			e.Reset = time.Unix(s, 0)
		}
		return e
	}
	return &APIError{Status: resp.StatusCode, Message: body.Message}
}

func retryAfter(resp *http.Response) time.Duration {
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	return 0
}

func (c *Client) getJSON(ctx context.Context, path string, v any) error {
	resp, err := c.do(ctx, path, "application/vnd.github+json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

type repoResponse struct {
	FullName      string    `json:"full_name"`
	HTMLURL       string    `json:"html_url"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	Archived      bool      `json:"archived"`
	Fork          bool      `json:"fork"`
	Private       bool      `json:"private"`
	Stars         int       `json:"stargazers_count"`
	OpenIssues    int       `json:"open_issues_count"`
	Topics        []string  `json:"topics"`
	PushedAt      time.Time `json:"pushed_at"`
	License       *struct {
		SPDXID string `json:"spdx_id"`
	} `json:"license"`
}

// Repository fetches repository metadata and, best effort, whether the
// default branch is protected.
func (c *Client) Repository(ctx context.Context, owner, name string) (*hosting.Metadata, error) {
	var r repoResponse
	path := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
	if err := c.getJSON(ctx, path, &r); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("repository %s/%s not found (private repositories need GITHUB_TOKEN): %w", owner, name, err)
		}
		return nil, err
	}
	m := &hosting.Metadata{
		Service:       "github",
		FullName:      r.FullName,
		URL:           r.HTMLURL,
		Description:   strings.TrimSpace(r.Description),
		DefaultBranch: r.DefaultBranch,
		Archived:      r.Archived,
		Fork:          r.Fork,
		Private:       r.Private,
		Stars:         r.Stars,
		OpenIssues:    r.OpenIssues,
		Topics:        r.Topics,
		PushedAt:      r.PushedAt,
	}
	if r.License != nil {
		m.License = r.License.SPDXID
	}
	var b struct {
		Protected bool `json:"protected"`
	}
	if r.DefaultBranch != "" {
		if err := c.getJSON(ctx, path+"/branches/"+url.PathEscape(r.DefaultBranch), &b); err == nil {
			m.Protected = &b.Protected
		}
	}
	return m, nil
}

// Tarball streams a gzipped tarball of the repository at ref. The caller
// must close it.
func (c *Client) Tarball(ctx context.Context, owner, name, ref string) (io.ReadCloser, error) {
	path := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/tarball/" + url.PathEscape(ref)
	resp, err := c.do(ctx, path, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Package osv is a small client for the OSV.dev vulnerability database:
// batch queries by package version, then vulnerability details by ID.
package osv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

// DefaultBaseURL is the public OSV.dev API.
const DefaultBaseURL = "https://api.osv.dev"

// maxBatch is the most queries OSV.dev accepts in one batch request.
const maxBatch = 1000

// Client queries OSV.dev. The zero value is ready to use.
type Client struct {
	// BaseURL defaults to DefaultBaseURL.
	BaseURL string
	// HTTP defaults to a client with a 30 s timeout.
	HTTP *http.Client
	// UserAgent identifies the client.
	UserAgent string
	// Concurrency bounds parallel detail requests; zero means 8.
	Concurrency int
}

// Query asks for the vulnerabilities affecting one package version.
type Query struct {
	Ecosystem string
	Name      string
	Version   string
}

// Vuln is the part of an OSV record RepoDoctor uses.
type Vuln struct {
	ID               string     `json:"id"`
	Summary          string     `json:"summary"`
	Details          string     `json:"details"`
	Aliases          []string   `json:"aliases"`
	Affected         []Affected `json:"affected"`
	DatabaseSpecific struct {
		Severity string `json:"severity"`
	} `json:"database_specific"`
}

// Affected describes affected versions of one package.
type Affected struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Ranges []struct {
		Type   string              `json:"type"`
		Events []map[string]string `json:"events"`
	} `json:"ranges"`
}

func (c *Client) base() string {
	if c.BaseURL == "" {
		return DefaultBaseURL
	}
	return strings.TrimSuffix(c.BaseURL, "/")
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// do sends a request, retrying once on a server error or network failure,
// and decodes the JSON response into v.
func (c *Client) do(ctx context.Context, method, path string, body []byte, v any) error {
	var lastErr error
	for attempt := range 2 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		ua := c.UserAgent
		if ua == "" {
			ua = "repodoctor"
		}
		req.Header.Set("User-Agent", ua)
		resp, err := c.client().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("OSV.dev: %s", resp.Status)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("OSV.dev %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
		}
		if err := json.Unmarshal(data, v); err != nil {
			return fmt.Errorf("OSV.dev: invalid response: %w", err)
		}
		return nil
	}
	return lastErr
}

type batchRequest struct {
	Queries []batchQuery `json:"queries"`
}

type batchQuery struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Version   string `json:"version"`
	PageToken string `json:"page_token,omitempty"`
}

type batchResponse struct {
	Results []struct {
		Vulns []struct {
			ID string `json:"id"`
		} `json:"vulns"`
		NextPageToken string `json:"next_page_token"`
	} `json:"results"`
}

// QueryBatch returns the IDs of the vulnerabilities affecting each query,
// in query order. It splits large inputs into batches and follows
// pagination.
func (c *Client) QueryBatch(ctx context.Context, qs []Query) ([][]string, error) {
	out := make([][]string, len(qs))
	type pending struct {
		index int
		token string
	}
	todo := make([]pending, len(qs))
	for i := range qs {
		todo[i] = pending{index: i}
	}
	for round := 0; len(todo) > 0; round++ {
		if round > 20 {
			return nil, errors.New("OSV.dev: too many result pages")
		}
		var next []pending
		for start := 0; start < len(todo); start += maxBatch {
			chunk := todo[start:min(start+maxBatch, len(todo))]
			req := batchRequest{Queries: make([]batchQuery, len(chunk))}
			for i, p := range chunk {
				q := qs[p.index]
				req.Queries[i].Package.Name = q.Name
				req.Queries[i].Package.Ecosystem = q.Ecosystem
				req.Queries[i].Version = q.Version
				req.Queries[i].PageToken = p.token
			}
			body, err := json.Marshal(req)
			if err != nil {
				return nil, err
			}
			var resp batchResponse
			if err := c.do(ctx, http.MethodPost, "/v1/querybatch", body, &resp); err != nil {
				return nil, err
			}
			if len(resp.Results) != len(chunk) {
				return nil, fmt.Errorf("OSV.dev: %d results for %d queries", len(resp.Results), len(chunk))
			}
			for i, r := range resp.Results {
				idx := chunk[i].index
				for _, v := range r.Vulns {
					out[idx] = append(out[idx], v.ID)
				}
				if r.NextPageToken != "" {
					next = append(next, pending{index: idx, token: r.NextPageToken})
				}
			}
		}
		todo = next
	}
	return out, nil
}

// Vuln fetches one vulnerability record.
func (c *Client) Vuln(ctx context.Context, id string) (*Vuln, error) {
	var v Vuln
	if err := c.do(ctx, http.MethodGet, "/v1/vulns/"+url.PathEscape(id), nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// Vulns fetches several records concurrently and returns them by ID.
func (c *Client) Vulns(ctx context.Context, ids []string) (map[string]*Vuln, error) {
	limit := c.Concurrency
	if limit <= 0 {
		limit = 8
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		out      = make(map[string]*Vuln, len(ids))
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, limit)
	)
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			v, err := c.Vuln(ctx, id)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				return
			}
			out[id] = v
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil && len(out) < len(ids) {
		return nil, err
	}
	return out, nil
}

// Alias returns the first CVE alias, or "".
func (v *Vuln) Alias() string {
	for _, a := range v.Aliases {
		if strings.HasPrefix(a, "CVE-") {
			return a
		}
	}
	return ""
}

// Title is the summary, or the first line of the details.
func (v *Vuln) Title() string {
	if s := strings.TrimSpace(v.Summary); s != "" {
		return s
	}
	first, _, _ := strings.Cut(strings.TrimSpace(v.Details), "\n")
	if len(first) > 120 {
		first = first[:117] + "..."
	}
	return first
}

// FixedIn returns the lowest version that fixes v for the package and is
// newer than current, or "" if no fix is known.
func (v *Vuln) FixedIn(ecosystem, name, current string) string {
	best := ""
	for _, a := range v.Affected {
		if !strings.EqualFold(a.Package.Ecosystem, ecosystem) || !samePackage(ecosystem, a.Package.Name, name) {
			continue
		}
		for _, r := range a.Ranges {
			if r.Type == "GIT" {
				continue
			}
			for _, e := range r.Events {
				fixed := e["fixed"]
				if fixed == "" || CompareVersions(fixed, current) <= 0 {
					continue
				}
				if best == "" || CompareVersions(fixed, best) < 0 {
					best = fixed
				}
			}
		}
	}
	return best
}

func samePackage(ecosystem, a, b string) bool {
	if ecosystem == "PyPI" {
		return strings.EqualFold(strings.ReplaceAll(a, "_", "-"), strings.ReplaceAll(b, "_", "-"))
	}
	return a == b
}

// CompareVersions orders versions by their dot-, dash- or plus-separated
// parts, numerically where both parts are numbers. It is not a full
// SemVer or PEP 440 implementation, but it orders the release versions
// that appear in fixed events correctly. A leading "v" is ignored.
func CompareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		if i >= len(pa) {
			return releaseAfterPrerelease(pb[i:], -1)
		}
		if i >= len(pb) {
			return releaseAfterPrerelease(pa[i:], 1)
		}
		if c := comparePart(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	return 0
}

// releaseAfterPrerelease decides a comparison where one version has extra
// parts: "1.0.0" > "1.0.0-rc1" but "1.0.0.1" > "1.0.0".
func releaseAfterPrerelease(extra []string, sign int) int {
	if isNumber(extra[0]) {
		return sign
	}
	return -sign
}

func versionParts(v string) []string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	return strings.FieldsFunc(v, func(r rune) bool {
		return r == '.' || r == '-' || r == '+' || r == '_'
	})
}

func comparePart(a, b string) int {
	an, bn := isNumber(a), isNumber(b)
	switch {
	case an && bn:
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) != len(b) {
			if len(a) < len(b) {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	case an:
		return 1 // a number sorts after a pre-release tag
	case bn:
		return -1
	}
	return strings.Compare(a, b)
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

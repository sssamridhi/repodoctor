package osv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"v1.2.3", "1.2.3", 0},
		{"1.2.10", "1.2.9", 1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0", "10.0.0", -1},
		{"1.0.0", "1.0.0-rc1", 1},
		{"1.0.0-rc1", "1.0.0", -1},
		{"1.0.0.1", "1.0.0", 1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"0.0.8", "0.0.10", -1},
		{"4.17.21", "4.17.15", 1},
		{"007", "7", 0},
	}
	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func vulnJSON(id, pkg, eco string, fixed ...string) string {
	events := []map[string]string{{"introduced": "0"}}
	for _, f := range fixed {
		events = append(events, map[string]string{"fixed": f})
	}
	v := map[string]any{
		"id":                id,
		"summary":           "Prototype pollution in " + pkg,
		"aliases":           []string{"GHSA-xxxx", "CVE-2020-8203"},
		"affected":          []any{map[string]any{"package": map[string]string{"name": pkg, "ecosystem": eco}, "ranges": []any{map[string]any{"type": "SEMVER", "events": events}}}},
		"database_specific": map[string]string{"severity": "HIGH"},
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestVulnHelpers(t *testing.T) {
	var v Vuln
	if err := json.Unmarshal([]byte(vulnJSON("GHSA-1", "lodash", "npm", "4.17.19", "4.17.21")), &v); err != nil {
		t.Fatal(err)
	}
	if v.Alias() != "CVE-2020-8203" || v.Title() != "Prototype pollution in lodash" || v.DatabaseSpecific.Severity != "HIGH" {
		t.Errorf("vuln = %+v", v)
	}
	if got := v.FixedIn("npm", "lodash", "4.17.15"); got != "4.17.19" {
		t.Errorf("FixedIn = %q, want the lowest fix above the current version", got)
	}
	if got := v.FixedIn("npm", "lodash", "4.17.20"); got != "4.17.21" {
		t.Errorf("FixedIn = %q", got)
	}
	if got := v.FixedIn("npm", "other", "1.0.0"); got != "" {
		t.Errorf("FixedIn for another package = %q", got)
	}
	details := Vuln{Details: "First line\nSecond line"}
	if details.Title() != "First line" {
		t.Errorf("Title from details = %q", details.Title())
	}
}

func TestQueryBatchAndVulns(t *testing.T) {
	var batches, details atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/querybatch":
			batches.Add(1)
			var req batchRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			type res struct {
				Vulns []map[string]string `json:"vulns"`
				Next  string              `json:"next_page_token,omitempty"`
			}
			var out []res
			for _, q := range req.Queries {
				switch {
				case q.Package.Name == "lodash" && q.PageToken == "":
					out = append(out, res{Vulns: []map[string]string{{"id": "GHSA-1"}}, Next: "page2"})
				case q.Package.Name == "lodash" && q.PageToken == "page2":
					out = append(out, res{Vulns: []map[string]string{{"id": "GHSA-2"}}})
				default:
					out = append(out, res{})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"results": out})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/vulns/"):
			n := details.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway) // retried once
				return
			}
			id := strings.TrimPrefix(r.URL.Path, "/v1/vulns/")
			io.WriteString(w, vulnJSON(id, "lodash", "npm", "4.17.21"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	ids, err := c.QueryBatch(context.Background(), []Query{
		{Ecosystem: "npm", Name: "left-pad", Version: "1.0.0"},
		{Ecosystem: "npm", Name: "lodash", Version: "4.17.15"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || len(ids[0]) != 0 || strings.Join(ids[1], ",") != "GHSA-1,GHSA-2" {
		t.Errorf("ids = %v (pagination should be followed)", ids)
	}
	if batches.Load() != 2 {
		t.Errorf("batches = %d", batches.Load())
	}

	vulns, err := c.Vulns(context.Background(), []string{"GHSA-1", "GHSA-2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vulns) != 2 || vulns["GHSA-2"].ID != "GHSA-2" {
		t.Errorf("vulns = %v", vulns)
	}
}

func TestBatchSplitting(t *testing.T) {
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req batchRequest
		json.NewDecoder(r.Body).Decode(&req)
		sizes = append(sizes, len(req.Queries))
		results := make([]map[string]any, len(req.Queries))
		for i := range results {
			results[i] = map[string]any{}
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer srv.Close()
	qs := make([]Query, 2500)
	for i := range qs {
		qs[i] = Query{Ecosystem: "npm", Name: fmt.Sprint("p", i), Version: "1.0.0"}
	}
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.QueryBatch(context.Background(), qs); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sizes) != "[1000 1000 500]" {
		t.Errorf("batch sizes = %v", sizes)
	}
}

func TestErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/querybatch":
			http.Error(w, `{"message":"bad ecosystem"}`, http.StatusBadRequest)
		case "/v1/vulns/MISMATCH":
			io.WriteString(w, "not json")
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.QueryBatch(context.Background(), []Query{{Ecosystem: "x", Name: "y", Version: "1"}}); err == nil || !strings.Contains(err.Error(), "bad ecosystem") {
		t.Errorf("400: %v", err)
	}
	if _, err := c.Vuln(context.Background(), "MISMATCH"); err == nil || !strings.Contains(err.Error(), "invalid response") {
		t.Errorf("bad JSON: %v", err)
	}
	if _, err := c.Vulns(context.Background(), []string{"A", "B", "C"}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500 after retry: %v", err)
	}
}

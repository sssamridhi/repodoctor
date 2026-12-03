package vulns_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/vulns"
	"github.com/sssamridhi/repodoctor/internal/diag"
	"github.com/sssamridhi/repodoctor/internal/osv"
	"github.com/sssamridhi/repodoctor/internal/repo"
	"github.com/sssamridhi/repodoctor/internal/testutil"
)

// fakeOSV knows two vulnerable package versions.
func fakeOSV(t *testing.T) (*osv.Client, *atomic.Int32) {
	t.Helper()
	var queries atomic.Int32
	vulnsFor := map[string][]string{
		// OSV-2020-dup republishes GHSA-p6mc (same CVE) and must not count.
		"npm/lodash@4.17.15": {"GHSA-p6mc", "OSV-2020-dup", "GHSA-jf85"},
		"PyPI/django@4.2.1":  {"PYSEC-2023-1"},
	}
	records := map[string]string{
		"GHSA-p6mc":    record("GHSA-p6mc", "Prototype pollution", "npm", "lodash", "4.17.19", "CVE-2020-8203", "HIGH"),
		"GHSA-jf85":    record("GHSA-jf85", "Command injection", "npm", "lodash", "4.17.21", "CVE-2021-23337", "HIGH"),
		"OSV-2020-dup": record("OSV-2020-dup", "Prototype pollution (republished)", "npm", "lodash", "4.17.19", "CVE-2020-8203", ""),
		"PYSEC-2023-1": record("PYSEC-2023-1", "SQL injection", "PyPI", "django", "", "", ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/querybatch" {
			var req struct {
				Queries []struct {
					Package struct{ Name, Ecosystem string }
					Version string
				}
			}
			json.NewDecoder(r.Body).Decode(&req)
			var results []map[string]any
			for _, q := range req.Queries {
				queries.Add(1)
				var vs []map[string]string
				for _, id := range vulnsFor[q.Package.Ecosystem+"/"+q.Package.Name+"@"+q.Version] {
					vs = append(vs, map[string]string{"id": id})
				}
				results = append(results, map[string]any{"vulns": vs})
			}
			json.NewEncoder(w).Encode(map[string]any{"results": results})
			return
		}
		rec, ok := records[strings.TrimPrefix(r.URL.Path, "/v1/vulns/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, rec)
	}))
	t.Cleanup(srv.Close)
	return &osv.Client{BaseURL: srv.URL, HTTP: srv.Client()}, &queries
}

func record(id, summary, eco, name, fixed, cve, severity string) string {
	events := []map[string]string{{"introduced": "0"}}
	if fixed != "" {
		events = append(events, map[string]string{"fixed": fixed})
	}
	b, _ := json.Marshal(map[string]any{
		"id": id, "summary": summary, "aliases": []string{cve},
		"affected": []any{map[string]any{
			"package": map[string]string{"name": name, "ecosystem": eco},
			"ranges":  []any{map[string]any{"type": "ECOSYSTEM", "events": events}},
		}},
		"database_specific": map[string]string{"severity": severity},
	})
	return string(b)
}

func run(t *testing.T, c check.Check, online bool, files map[string]string) []diag.Diagnostic {
	t.Helper()
	root := testutil.WriteTree(t, files)
	ix, err := repo.Build(context.Background(), root, repo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rc := check.NewContext(ix)
	rc.Online = online
	ds, err := c.Run(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	diag.Sort(ds)
	return ds
}

const lock = `{
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "app"},
    "node_modules/lodash": {"version": "4.17.15"},
    "node_modules/left-pad": {"version": "1.3.0"}
  }
}`

func TestFindsVulnerabilities(t *testing.T) {
	client, queries := fakeOSV(t)
	ds := run(t, vulns.Check{Client: client}, true, map[string]string{
		"web/package-lock.json":   lock,
		"api/requirements.txt":    "Django==4.2.1\nflask==3.0.0\n",
		"other/package-lock.json": `{"lockfileVersion": 3, "packages": {"node_modules/lodash": {"version": "4.17.15"}}}`,
		"broken/Cargo.lock":       "",
		"bad/package-lock.json":   "{",
	})
	byID := map[string][]diag.Diagnostic{}
	for _, d := range ds {
		byID[d.ID] = append(byID[d.ID], d)
	}

	if n := queries.Load(); n != 4 {
		t.Errorf("queried %d package versions, want 4 (duplicates collapsed)", n)
	}
	found := byID["vulns.vulnerable"]
	if len(found) != 3 {
		t.Fatalf("vulnerable findings = %+v", found)
	}
	var lodash, django diag.Diagnostic
	for _, d := range found {
		switch {
		case d.File == "web/package-lock.json":
			lodash = d
		case d.File == "api/requirements.txt":
			django = d
		}
	}
	if lodash.Title != "lodash 4.17.15 has 2 known vulnerabilities" || lodash.Line != 5 ||
		!strings.Contains(lodash.Description, "GHSA-jf85 (CVE-2021-23337) [high]: Command injection") ||
		lodash.Recommendation != "Upgrade lodash to 4.17.21 or later." {
		t.Errorf("lodash = %+v", lodash)
	}
	if django.Title != "django 4.2.1 has a known vulnerability (PYSEC-2023-1)" || django.Line != 1 ||
		!strings.Contains(django.Recommendation, "No fixed release is known") {
		t.Errorf("django = %+v", django)
	}
	if s := byID["vulns.summary"]; len(s) != 1 || s[0].Title != "5 dependencies checked, 3 vulnerable" {
		t.Errorf("summary = %+v", s)
	}
	if u := byID["vulns.unparsable"]; len(u) != 1 || u[0].File != "bad/package-lock.json" {
		t.Errorf("unparsable = %+v", u)
	}
}

func TestClean(t *testing.T) {
	client, _ := fakeOSV(t)
	ds := run(t, vulns.Check{Client: client}, true, map[string]string{"go.mod": "module x\n\nrequire example.com/y v1.0.0\n"})
	if len(ds) != 1 || ds[0].Title != "1 dependency checked, none with known vulnerabilities" {
		t.Errorf("ds = %+v", ds)
	}
}

func TestOfflineDoesNothing(t *testing.T) {
	client, queries := fakeOSV(t)
	if ds := run(t, vulns.Check{Client: client}, false, map[string]string{"web/package-lock.json": lock}); len(ds) != 0 {
		t.Errorf("offline findings: %+v", ds)
	}
	if queries.Load() != 0 {
		t.Error("offline scan contacted OSV.dev")
	}
}

func TestIgnoredLockfilesSkipped(t *testing.T) {
	client, queries := fakeOSV(t)
	ds := run(t, vulns.Check{Client: client}, true, map[string]string{
		".gitignore":                 "vendor/\n",
		"vendor/x/package-lock.json": lock,
	})
	if len(ds) != 0 || queries.Load() != 0 {
		t.Errorf("ignored lockfile was checked: %+v", ds)
	}
}

func TestOSVFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	defer srv.Close()
	root := testutil.WriteTree(t, map[string]string{"package-lock.json": lock})
	ix, _ := repo.Build(context.Background(), root, repo.Options{})
	rc := check.NewContext(ix)
	rc.Online = true
	_, err := vulns.Check{Client: &osv.Client{BaseURL: srv.URL}}.Run(context.Background(), rc)
	if err == nil || !strings.Contains(err.Error(), "query OSV.dev") {
		t.Errorf("err = %v", err)
	}
}

func TestEnvURL(t *testing.T) {
	client, queries := fakeOSV(t)
	t.Setenv(vulns.EnvURL, client.BaseURL)
	run(t, vulns.New(), true, map[string]string{"package-lock.json": lock})
	if queries.Load() == 0 {
		t.Errorf("%s was not used", vulns.EnvURL)
	}
}

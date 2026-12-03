package remote

import (
	"context"
	"testing"
	"time"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/config"
	"github.com/sssamridhi/repodoctor/internal/hosting"
)

var now = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func run(t *testing.T, m *hosting.Metadata) map[string]string {
	t.Helper()
	rc := &check.Context{Remote: m, Config: config.Default()}
	ds, err := Check{Now: func() time.Time { return now }}.Run(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, r := range (Check{}).Rules() {
		declared[r.ID] = true
	}
	got := map[string]string{}
	for _, d := range ds {
		if !declared[d.ID] {
			t.Errorf("undeclared rule %s", d.ID)
		}
		got[d.ID] = d.Title
	}
	return got
}

func healthy() *hosting.Metadata {
	yes := true
	return &hosting.Metadata{
		Service: "github", FullName: "acme/widget", DefaultBranch: "main", Ref: "main",
		Description: "Widgets", License: "MIT", Stars: 1, Protected: &yes,
		PushedAt: now.Add(-24 * time.Hour), Topics: []string{"go"},
	}
}

func TestLocalScan(t *testing.T) {
	ds, err := New().Run(context.Background(), &check.Context{})
	if err != nil || len(ds) != 0 {
		t.Errorf("local scan: %v, %v", ds, err)
	}
}

func TestHealthy(t *testing.T) {
	got := run(t, healthy())
	if len(got) != 1 || got[RuleRepository.ID] != "acme/widget at main" {
		t.Errorf("got %v", got)
	}
}

func TestFindings(t *testing.T) {
	no := false
	tests := []struct {
		name   string
		mutate func(*hosting.Metadata)
		want   string
	}{
		{"archived", func(m *hosting.Metadata) { m.Archived = true }, RuleArchived.ID},
		{"no description", func(m *hosting.Metadata) { m.Description = "" }, RuleDescriptionMissing.ID},
		{"unprotected", func(m *hosting.Metadata) { m.Protected = &no }, RuleUnprotected.ID},
		{"noassertion", func(m *hosting.Metadata) { m.License = "NOASSERTION" }, RuleLicenseUnrecognized.ID},
		{"inactive", func(m *hosting.Metadata) { m.PushedAt = now.AddDate(-2, 0, 0) }, RuleInactive.ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := healthy()
			tt.mutate(m)
			got := run(t, m)
			if _, ok := got[tt.want]; !ok || len(got) != 2 {
				t.Errorf("got %v, want %s", got, tt.want)
			}
		})
	}
}

func TestArchivedSuppressesActivityAndProtection(t *testing.T) {
	no := false
	m := healthy()
	m.Archived = true
	m.Protected = &no
	m.PushedAt = now.AddDate(-3, 0, 0)
	got := run(t, m)
	if _, ok := got[RuleUnprotected.ID]; ok {
		t.Error("archived repositories should not be told to protect branches")
	}
	if _, ok := got[RuleInactive.ID]; ok {
		t.Error("archived repositories are inactive by definition")
	}
}

func TestUnknownProtectionAndLicense(t *testing.T) {
	m := healthy()
	m.Protected = nil
	m.License = ""
	m.PushedAt = time.Time{}
	if got := run(t, m); len(got) != 1 {
		t.Errorf("unknown values should not produce findings: %v", got)
	}
}

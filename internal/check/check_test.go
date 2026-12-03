package check

import (
	"context"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/diag"
)

type fake struct {
	id    string
	desc  string
	rules []Rule
}

func (f fake) ID() string          { return f.id }
func (f fake) Description() string { return f.desc }
func (f fake) Rules() []Rule       { return f.rules }
func (f fake) Run(context.Context, *Context) ([]diag.Diagnostic, error) {
	return nil, nil
}

func good(id string) fake {
	return fake{id: id, desc: "does " + id, rules: []Rule{{ID: id + ".x", Severity: diag.Info, Summary: "x"}}}
}

func TestNewRegistryValidates(t *testing.T) {
	if _, err := NewRegistry(good("a"), good("b")); err != nil {
		t.Fatalf("valid registry: %v", err)
	}
	bad := []struct {
		name   string
		checks []Check
		want   string
	}{
		{"uppercase id", []Check{fake{id: "A", desc: "d", rules: []Rule{{ID: "A.x", Summary: "s"}}}}, "id must match"},
		{"empty id", []Check{fake{id: "", desc: "d"}}, "id must match"},
		{"duplicate id", []Check{good("a"), good("a")}, "registered twice"},
		{"empty description", []Check{fake{id: "a", rules: []Rule{{ID: "a.x", Summary: "s"}}}}, "empty description"},
		{"no rules", []Check{fake{id: "a", desc: "d"}}, "declares no rules"},
		{"rule wrong prefix", []Check{fake{id: "a", desc: "d", rules: []Rule{{ID: "b.x", Summary: "s"}}}}, "must be named a.<rule>"},
		{"rule bad chars", []Check{fake{id: "a", desc: "d", rules: []Rule{{ID: "a.Bad_Rule", Summary: "s"}}}}, "must be named"},
		{"rule empty summary", []Check{fake{id: "a", desc: "d", rules: []Rule{{ID: "a.x"}}}}, "empty summary"},
		{"rule invalid severity", []Check{fake{id: "a", desc: "d", rules: []Rule{{ID: "a.x", Summary: "s", Severity: 9}}}}, "invalid severity"},
		{"duplicate rule", []Check{fake{id: "a", desc: "d", rules: []Rule{{ID: "a.x", Summary: "s"}, {ID: "a.x", Summary: "s"}}}}, "declared by both"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRegistry(tc.checks...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func ids(cs []Check) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID())
	}
	return strings.Join(out, ",")
}

func TestSelect(t *testing.T) {
	reg, err := NewRegistry(good("a"), good("b"), good("c"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		only, skip []string
		want       string
		wantErr    string
	}{
		{nil, nil, "a,b,c", ""},
		{[]string{"b,c"}, nil, "b,c", ""},
		{[]string{"c", "a"}, nil, "a,c", ""}, // registration order is kept
		{nil, []string{"a"}, "b,c", ""},
		{[]string{" B "}, nil, "b", ""},
		{[]string{"zzz"}, nil, "", `unknown check "zzz"`},
		{nil, []string{"zzz"}, "", `unknown check "zzz"`},
		{[]string{"a"}, []string{"a"}, "", "no checks selected"},
	}
	for _, tc := range cases {
		got, err := reg.Select(tc.only, tc.skip)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Select(%v, %v) err = %v, want %q", tc.only, tc.skip, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("Select(%v, %v): %v", tc.only, tc.skip, err)
			continue
		}
		if ids(got) != tc.want {
			t.Errorf("Select(%v, %v) = %q, want %q", tc.only, tc.skip, ids(got), tc.want)
		}
	}
	if c, ok := reg.Get("b"); !ok || c.ID() != "b" {
		t.Error("Get(b) failed")
	}
	if _, ok := reg.Get("nope"); ok {
		t.Error("Get(nope) should fail")
	}
	all := reg.All()
	all[0] = good("mutated")
	if reg.All()[0].ID() != "a" {
		t.Error("All() must return a copy")
	}
}

func TestRuleDiag(t *testing.T) {
	r := Rule{ID: "a.x", Severity: diag.Warn, Summary: "s"}
	d := r.Diag(diag.Diagnostic{ID: "wrong", Severity: diag.Error, Title: "t", File: "f", Line: 2})
	if d.ID != "a.x" || d.Severity != diag.Warn || d.Title != "t" || d.File != "f" || d.Line != 2 {
		t.Errorf("Diag = %+v", d)
	}
}

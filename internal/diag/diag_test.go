package diag

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseSeverity(t *testing.T) {
	cases := []struct {
		in   string
		want Severity
		ok   bool
	}{
		{"info", Info, true},
		{"WARN", Warn, true},
		{"Error", Error, true},
		{" warn ", Warn, true},
		{"fatal", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, err := ParseSeverity(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("ParseSeverity(%q): err=%v, want ok=%v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && got != tc.want {
			t.Errorf("ParseSeverity(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSeverityString(t *testing.T) {
	if got := Warn.String(); got != "WARN" {
		t.Errorf("Warn.String() = %q", got)
	}
	if got := Severity(7).String(); got != "Severity(7)" {
		t.Errorf("Severity(7).String() = %q", got)
	}
	if _, err := Severity(7).MarshalText(); err == nil {
		t.Error("MarshalText of an invalid severity should fail")
	}
}

func TestSeverityJSON(t *testing.T) {
	b, err := json.Marshal(Diagnostic{ID: "x.y", Severity: Warn})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"severity":"WARN"`) {
		t.Errorf("severity should marshal as its name, got %s", b)
	}

	var d Diagnostic
	if err := json.Unmarshal([]byte(`{"id":"x.y","severity":"error"}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.Severity != Error {
		t.Errorf("unmarshalled severity = %v, want Error", d.Severity)
	}
	if err := json.Unmarshal([]byte(`{"severity":"bogus"}`), &d); err == nil {
		t.Error("unmarshalling an unknown severity should fail")
	}
}

func TestLocation(t *testing.T) {
	cases := []struct {
		d    Diagnostic
		want string
	}{
		{Diagnostic{}, ""},
		{Diagnostic{File: "Dockerfile"}, "Dockerfile"},
		{Diagnostic{File: "Dockerfile", Line: 3}, "Dockerfile:3"},
		{Diagnostic{Line: 3}, ""},
	}
	for _, tc := range cases {
		if got := tc.d.Location(); got != tc.want {
			t.Errorf("Location(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestSort(t *testing.T) {
	ds := []Diagnostic{
		{ID: "b.x", File: "b.txt"},
		{ID: "a.y", File: "a.txt", Line: 3},
		{ID: "a.x", File: "a.txt", Line: 3, Title: "second"},
		{ID: "a.x", File: "a.txt", Line: 3, Title: "first"},
		{ID: "a.z", File: "a.txt"},
		{ID: "root.x"},
	}
	Sort(ds)
	var got []string
	for _, d := range ds {
		got = append(got, d.ID+"@"+d.Location()+"/"+d.Title)
	}
	want := []string{
		"root.x@/",
		"a.z@a.txt/",
		"a.x@a.txt:3/first",
		"a.x@a.txt:3/second",
		"a.y@a.txt:3/",
		"b.x@b.txt/",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Sort order:\n got %v\nwant %v", got, want)
	}
}

func TestScoreAndGrade(t *testing.T) {
	cases := []struct {
		warns, errs int
		score       int
		grade       string
	}{
		{0, 0, 100, "A"},
		{1, 0, 97, "A"},
		{0, 1, 90, "A"},
		{5, 0, 85, "B"},
		{0, 3, 70, "C"},
		{10, 2, 50, "D"},
		{0, 7, 30, "F"},
		{100, 100, 0, "F"},
	}
	for _, tc := range cases {
		if got := Score(tc.warns, tc.errs); got != tc.score {
			t.Errorf("Score(%d, %d) = %d, want %d", tc.warns, tc.errs, got, tc.score)
		}
		if got := Grade(tc.score); got != tc.grade {
			t.Errorf("Grade(%d) = %q, want %q", tc.score, got, tc.grade)
		}
	}
}

func TestSummarize(t *testing.T) {
	s := Summarize([]Diagnostic{
		{Severity: Info}, {Severity: Info}, {Severity: Warn}, {Severity: Error},
	})
	want := Summary{Info: 2, Warn: 1, Error: 1, Score: 87, Grade: "B"}
	if s != want {
		t.Errorf("Summarize = %+v, want %+v", s, want)
	}
	if s := Summarize(nil); s.Score != 100 || s.Grade != "A" {
		t.Errorf("empty Summarize = %+v", s)
	}
}

func TestCountAtLeast(t *testing.T) {
	r := &Report{Diagnostics: []Diagnostic{
		{Severity: Info}, {Severity: Warn}, {Severity: Warn}, {Severity: Error},
	}}
	if got := r.CountAtLeast(Info); got != 4 {
		t.Errorf("CountAtLeast(Info) = %d", got)
	}
	if got := r.CountAtLeast(Warn); got != 3 {
		t.Errorf("CountAtLeast(Warn) = %d", got)
	}
	if got := r.CountAtLeast(Error); got != 1 {
		t.Errorf("CountAtLeast(Error) = %d", got)
	}
}

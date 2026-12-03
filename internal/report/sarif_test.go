package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
)

// sarifDoc mirrors the parts of SARIF the tests inspect.
type sarifDoc struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name  string `json:"name"`
				Rules []struct {
					ID                   string `json:"id"`
					Name                 string `json:"name"`
					DefaultConfiguration struct {
						Level string `json:"level"`
					} `json:"defaultConfiguration"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Invocations []struct {
			ExecutionSuccessful bool `json:"executionSuccessful"`
		} `json:"invocations"`
		Results []struct {
			RuleID    string `json:"ruleId"`
			RuleIndex int    `json:"ruleIndex"`
			Level     string `json:"level"`
			Message   struct {
				Text string `json:"text"`
			} `json:"message"`
			Locations []struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI       string `json:"uri"`
						URIBaseID string `json:"uriBaseId"`
					} `json:"artifactLocation"`
					Region *struct {
						StartLine int `json:"startLine"`
					} `json:"region"`
				} `json:"physicalLocation"`
			} `json:"locations"`
			PartialFingerprints map[string]string `json:"partialFingerprints"`
		} `json:"results"`
	} `json:"runs"`
}

func writeSARIF(t *testing.T, r *diag.Report, rules []check.Rule) sarifDoc {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteSARIF(&buf, r, rules); err != nil {
		t.Fatal(err)
	}
	var doc sarifDoc
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	return doc
}

func TestWriteSARIF(t *testing.T) {
	r := sample()
	r.Diagnostics = append(r.Diagnostics,
		diag.Diagnostic{ID: "docs.readme-missing", Severity: diag.Warn, Title: "No README"},
		diag.Diagnostic{ID: "x.unknown", Severity: diag.Warn, Title: "From a plugin", File: "dir with space/a#b.txt"},
	)
	rules := []check.Rule{
		{ID: "project.language", Severity: diag.Info, Summary: "Language detected"},
		{ID: "docker.unpinned-base-image", Severity: diag.Warn, Summary: "Base image not pinned"},
		{ID: "env.file-not-ignored", Severity: diag.Error, Summary: ".env not ignored"},
		{ID: "docs.readme-missing", Severity: diag.Warn, Summary: "No README"},
	}
	doc := writeSARIF(t, r, rules)

	if doc.Version != "2.1.0" || !strings.Contains(doc.Schema, "sarif-2.1.0") || len(doc.Runs) != 1 {
		t.Fatalf("header: %+v", doc)
	}
	run := doc.Runs[0]
	if run.Tool.Driver.Name != "RepoDoctor" {
		t.Errorf("driver name %q", run.Tool.Driver.Name)
	}
	// Declared rules keep their order; the undeclared rule is appended.
	if len(run.Tool.Driver.Rules) != 5 || run.Tool.Driver.Rules[4].ID != "x.unknown" {
		t.Fatalf("rules = %+v", run.Tool.Driver.Rules)
	}
	if rl := run.Tool.Driver.Rules[1]; rl.Name != "DockerUnpinnedBaseImage" || rl.DefaultConfiguration.Level != "warning" {
		t.Errorf("rule = %+v", rl)
	}
	if !run.Invocations[0].ExecutionSuccessful {
		t.Error("executionSuccessful should be true without check errors")
	}

	// INFO findings are left out.
	if len(run.Results) != 4 {
		t.Fatalf("results = %d, want 4 (WARN and ERROR only)", len(run.Results))
	}
	byRule := map[string]int{}
	for i, res := range run.Results {
		byRule[res.RuleID] = i
		if run.Tool.Driver.Rules[res.RuleIndex].ID != res.RuleID {
			t.Errorf("%s: ruleIndex %d points at %s", res.RuleID, res.RuleIndex, run.Tool.Driver.Rules[res.RuleIndex].ID)
		}
		if len(res.Locations) != 1 || res.PartialFingerprints["repodoctor/v1"] == "" {
			t.Errorf("%s: locations/fingerprint missing", res.RuleID)
		}
	}

	docker := run.Results[byRule["docker.unpinned-base-image"]]
	loc := docker.Locations[0].PhysicalLocation
	if docker.Level != "warning" || loc.ArtifactLocation.URI != "Dockerfile" || loc.ArtifactLocation.URIBaseID != "%SRCROOT%" ||
		loc.Region == nil || loc.Region.StartLine != 1 {
		t.Errorf("docker result = %+v", docker)
	}
	if !strings.Contains(docker.Message.Text, "Base image golang has no tag.") || !strings.Contains(docker.Message.Text, "Fix: Pin it") {
		t.Errorf("message = %q", docker.Message.Text)
	}
	if env := run.Results[byRule["env.file-not-ignored"]]; env.Level != "error" || env.Locations[0].PhysicalLocation.Region != nil {
		t.Errorf("env result = %+v", env)
	}
	if readme := run.Results[byRule["docs.readme-missing"]]; readme.Locations[0].PhysicalLocation.ArtifactLocation.URI != RepositoryURI {
		t.Errorf("repository-level location = %+v", readme.Locations)
	}
	if u := run.Results[byRule["x.unknown"]].Locations[0].PhysicalLocation.ArtifactLocation.URI; u != "dir%20with%20space/a%23b.txt" {
		t.Errorf("escaped URI = %q", u)
	}
}

func TestWriteSARIFCheckErrorsAndEmpty(t *testing.T) {
	r := sample()
	r.Diagnostics = nil
	r.CheckErrors = []diag.CheckError{{Check: "docker", Error: "boom"}}
	var buf bytes.Buffer
	if err := WriteSARIF(&buf, r, nil); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `"results": []`) || !strings.Contains(out, `"rules": []`) {
		t.Errorf("empty arrays must be present, not null:\n%s", out)
	}
	doc := writeSARIF(t, r, nil)
	if doc.Runs[0].Invocations[0].ExecutionSuccessful {
		t.Error("executionSuccessful should be false with check errors")
	}
	if !strings.Contains(out, "check docker failed: boom") {
		t.Error("check error notification missing")
	}
}

func TestFingerprintIgnoresLine(t *testing.T) {
	a := diag.Diagnostic{ID: "secrets.token", File: "k.go", Line: 3, Title: "AWS key"}
	b := a
	b.Line = 40
	c := a
	c.File = "other.go"
	if Fingerprint(a) != Fingerprint(b) {
		t.Error("fingerprint depends on the line")
	}
	if Fingerprint(a) == Fingerprint(c) {
		t.Error("fingerprint ignores the file")
	}
}

func TestRuleName(t *testing.T) {
	for in, want := range map[string]string{
		"docker.root-user":       "DockerRootUser",
		"ci.pull-request-target": "CiPullRequestTarget",
		"x":                      "X",
		"a_b.c9":                 "ABC9",
	} {
		if got := ruleName(in); got != want {
			t.Errorf("ruleName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSARIFLevel(t *testing.T) {
	if SARIFLevel(diag.Info) != "note" || SARIFLevel(diag.Warn) != "warning" || SARIFLevel(diag.Error) != "error" {
		t.Error("level mapping")
	}
}

func TestWriteMarkdown(t *testing.T) {
	r := sample()
	r.Diagnostics = append(r.Diagnostics, diag.Diagnostic{ID: "x.pipe", Severity: diag.Warn, Title: "a | b <script>", File: "x|y.go", Line: 2})
	r.Summary = diag.Summarize(r.Diagnostics)
	r.CheckErrors = []diag.CheckError{{Check: "docker", Error: "boom"}}
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, r); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		MarkdownMarker,
		"RepoDoctor: " + itoa(r.Summary.Score) + "/100",
		"**1** error · **2** warnings · 1 info · 12 files scanned",
		"| ❌ | .env is not ignored by git | `.env` | `env.file-not-ignored` |",
		"Base image golang has no tag<br><sub>Pin it && rebuild.</sub>",
		`a \| b &lt;script&gt;`,
		"`x\\|y.go:2`",
		"<details><summary>1 passing check and facts</summary>",
		"- Go project detected (`go.mod`)",
		"Check `docker` failed: boom",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// Errors are listed before warnings.
	if strings.Index(out, "env.file-not-ignored") > strings.Index(out, "docker.unpinned-base-image") {
		t.Error("errors should come first")
	}
	if strings.Contains(out, "<script>") {
		t.Error("HTML was not escaped")
	}
}

func TestWriteMarkdownClean(t *testing.T) {
	r := sample()
	r.Diagnostics = r.Diagnostics[:1]
	r.Summary = diag.Summarize(r.Diagnostics)
	var buf bytes.Buffer
	if err := WriteMarkdown(&buf, r); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "No problems found.") || !strings.Contains(out, "🟢") || strings.Contains(out, "| |") {
		t.Errorf("clean report:\n%s", out)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

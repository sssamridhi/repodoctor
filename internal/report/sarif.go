package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"strings"

	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/diag"
)

// SARIF 2.1.0 constants.
const (
	sarifSchema  = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifVersion = "2.1.0"
	// InformationURI is the tool's home page in SARIF output.
	InformationURI = "https://github.com/sssamridhi/repodoctor"
	// RepositoryURI stands in for a file in repository-level findings
	// (such as a missing README): code scanning requires every result to
	// have a location. OpenSSF Scorecard uses the same convention.
	RepositoryURI = "no file associated with this alert"
)

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool        sarifTool         `json:"tool"`
	Invocations []sarifInvocation `json:"invocations"`
	Results     []sarifResult     `json:"results"`
	Properties  map[string]any    `json:"properties,omitempty"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID                   string            `json:"id"`
	Name                 string            `json:"name"`
	ShortDescription     sarifText         `json:"shortDescription"`
	HelpURI              string            `json:"helpUri"`
	DefaultConfiguration sarifRuleConfig   `json:"defaultConfiguration"`
	Properties           sarifRuleMetadata `json:"properties"`
}

type sarifRuleConfig struct {
	Level string `json:"level"`
}

type sarifRuleMetadata struct {
	Tags []string `json:"tags"`
}

type sarifInvocation struct {
	ExecutionSuccessful bool                `json:"executionSuccessful"`
	Notifications       []sarifNotification `json:"toolExecutionNotifications,omitempty"`
}

type sarifNotification struct {
	Level   string    `json:"level"`
	Message sarifText `json:"message"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysical `json:"physicalLocation"`
}

type sarifPhysical struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}

type sarifArtifact struct {
	URI       string `json:"uri"`
	URIBaseID string `json:"uriBaseId,omitempty"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// SARIFLevel maps a severity to a SARIF result level.
func SARIFLevel(s diag.Severity) string {
	switch s {
	case diag.Error:
		return "error"
	case diag.Warn:
		return "warning"
	default:
		return "note"
	}
}

// WriteSARIF renders the report as a SARIF 2.1.0 log for GitHub code
// scanning and other SARIF consumers.
//
// rules should be every rule RepoDoctor can emit, so rule indexes stay
// stable across scans. Only WARN and ERROR findings become results: INFO
// findings are facts and passing checks, which code scanning would show as
// alerts to dismiss. File locations are relative to %SRCROOT%, the scanned
// directory.
func WriteSARIF(w io.Writer, r *diag.Report, rules []check.Rule) error {
	index := make(map[string]int, len(rules))
	driver := sarifDriver{Name: "RepoDoctor", Version: r.Tool.Version, InformationURI: InformationURI, Rules: []sarifRule{}}
	addRule := func(id string, sev diag.Severity, summary string) int {
		if i, ok := index[id]; ok {
			return i
		}
		checkID, _, _ := strings.Cut(id, ".")
		if summary == "" {
			summary = id
		}
		driver.Rules = append(driver.Rules, sarifRule{
			ID:                   id,
			Name:                 ruleName(id),
			ShortDescription:     sarifText{Text: summary},
			HelpURI:              InformationURI + "#" + checkID,
			DefaultConfiguration: sarifRuleConfig{Level: SARIFLevel(sev)},
			Properties:           sarifRuleMetadata{Tags: []string{"repodoctor", checkID}},
		})
		index[id] = len(driver.Rules) - 1
		return index[id]
	}
	for _, rule := range rules {
		addRule(rule.ID, rule.Severity, rule.Summary)
	}

	results := []sarifResult{}
	for _, d := range r.Diagnostics {
		if d.Severity < diag.Warn {
			continue
		}
		loc := sarifPhysical{ArtifactLocation: sarifArtifact{URI: RepositoryURI}}
		if d.File != "" {
			loc.ArtifactLocation = sarifArtifact{URI: fileURI(d.File), URIBaseID: "%SRCROOT%"}
			if d.Line > 0 {
				loc.Region = &sarifRegion{StartLine: d.Line}
			}
		}
		results = append(results, sarifResult{
			RuleID:              d.ID,
			RuleIndex:           addRule(d.ID, d.Severity, ""),
			Level:               SARIFLevel(d.Severity),
			Message:             sarifText{Text: resultMessage(d)},
			Locations:           []sarifLocation{{PhysicalLocation: loc}},
			PartialFingerprints: map[string]string{"repodoctor/v1": Fingerprint(d)},
		})
	}

	inv := sarifInvocation{ExecutionSuccessful: len(r.CheckErrors) == 0}
	for _, ce := range r.CheckErrors {
		inv.Notifications = append(inv.Notifications, sarifNotification{
			Level:   "error",
			Message: sarifText{Text: "check " + ce.Check + " failed: " + ce.Error},
		})
	}

	log := sarifLog{
		Schema:  sarifSchema,
		Version: sarifVersion,
		Runs: []sarifRun{{
			Tool:        sarifTool{Driver: driver},
			Invocations: []sarifInvocation{inv},
			Results:     results,
			Properties: map[string]any{
				"score": r.Summary.Score,
				"grade": r.Summary.Grade,
			},
		}},
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(log)
}

// Fingerprint identifies a finding across scans independently of its line
// number: a hash of rule, file and title.
func Fingerprint(d diag.Diagnostic) string {
	sum := sha256.Sum256([]byte(d.ID + "\x00" + d.File + "\x00" + d.Title))
	return hex.EncodeToString(sum[:16])
}

// ruleName turns "docker.root-user" into "DockerRootUser", the PascalCase
// form SARIF viewers expect in rule names.
func ruleName(id string) string {
	var b strings.Builder
	upper := true
	for _, r := range id {
		if r == '.' || r == '-' || r == '_' {
			upper = true
			continue
		}
		if upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(r)
	}
	return b.String()
}

// fileURI percent-encodes a slash-separated relative path as a URI
// reference.
func fileURI(p string) string {
	return (&url.URL{Path: p}).EscapedPath()
}

func resultMessage(d diag.Diagnostic) string {
	parts := []string{strings.TrimSuffix(d.Title, ".") + "."}
	if d.Description != "" {
		parts = append(parts, d.Description)
	}
	if d.Recommendation != "" {
		parts = append(parts, "Fix: "+d.Recommendation)
	}
	return strings.Join(parts, " ")
}

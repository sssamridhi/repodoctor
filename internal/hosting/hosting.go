// Package hosting describes a repository as its hosting service (GitHub,
// for now) sees it. It is a plain data type so that checks can use remote
// metadata without depending on any API client.
package hosting

import "time"

// Metadata is what the hosting service reports about a repository.
type Metadata struct {
	Service       string   `json:"service"`   // "github"
	FullName      string   `json:"full_name"` // "owner/name"
	URL           string   `json:"url"`       // web URL
	Description   string   `json:"description,omitempty"`
	DefaultBranch string   `json:"default_branch"`
	Ref           string   `json:"ref"` // ref that was scanned
	Archived      bool     `json:"archived"`
	Fork          bool     `json:"fork"`
	Private       bool     `json:"private"`
	Stars         int      `json:"stars"`
	OpenIssues    int      `json:"open_issues"`
	Topics        []string `json:"topics,omitempty"`
	// License is the SPDX identifier the service detected: "" when it found
	// no license file, "NOASSERTION" when it found one it could not identify.
	License  string    `json:"license,omitempty"`
	PushedAt time.Time `json:"pushed_at,omitzero"`
	// Protected reports whether the default branch has protection rules.
	// Nil when unknown.
	Protected *bool `json:"protected,omitempty"`
}

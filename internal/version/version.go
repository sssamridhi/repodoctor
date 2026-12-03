// Package version exposes build information. Version, Commit and Date are
// set with -ldflags at release time; when they are empty the VCS data the
// Go toolchain embeds in the binary is used instead.
package version

import (
	"runtime"
	"runtime/debug"
	"strings"
)

// Build metadata, overridable with
//
//	-ldflags "-X github.com/sssamridhi/repodoctor/internal/version.Version=0.1.0"
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// String renders the version with commit, date and Go toolchain, for
// example "0.1.0 (1a2b3c4d5e6f, 2026-09-27T10:00:00Z, go1.27.1 windows/amd64)".
func String() string {
	commit, date := Commit, Date
	modified := false
	if commit == "" || date == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if commit == "" {
						commit = s.Value
					}
				case "vcs.time":
					if date == "" {
						date = s.Value
					}
				case "vcs.modified":
					modified = s.Value == "true"
				}
			}
		}
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if commit != "" && modified {
		commit += "-dirty"
	}
	var parts []string
	if commit != "" {
		parts = append(parts, commit)
	}
	if date != "" {
		parts = append(parts, date)
	}
	parts = append(parts, runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	return Version + " (" + strings.Join(parts, ", ") + ")"
}

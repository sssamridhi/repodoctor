// Package checks lists the checks that ship with RepoDoctor. Adding a check
// means appending it here; nothing else needs to change.
package checks

import (
	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/docker"
	"github.com/sssamridhi/repodoctor/internal/checks/env"
	"github.com/sssamridhi/repodoctor/internal/checks/project"
)

// Default returns every built-in check in report order.
func Default() []check.Check {
	return []check.Check{
		project.New(),
		docker.New(),
		env.New(),
	}
}
